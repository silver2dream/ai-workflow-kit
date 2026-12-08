package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/session"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
	"github.com/silver2dream/ai-workflow-kit/internal/workflow"
)

func usageRun() {
	fmt.Fprint(os.Stderr, `Start the workflow: work through the open tickets

A ticket is an open issue with the task label. The run takes them in the order
of their numbers, each one once the issues it depends on are done: an implementer
writes the change, the review checks it, and what passes is merged. It stops
when no ticket is left, or when something needs a person.

Usage:
  awkit run [options]

Options:
  --issue N     Work on ticket N only, then stop. No other issue is touched,
                not even one that N waits for
  --dry-run     Only perform pre-flight checks without starting the workflow
  --background  Run the workflow in background mode (output to log file)

Examples:
  awkit run
  awkit run --issue 42
  awkit run --dry-run
  awkit run --background

"awkit stop" asks a run that is going to stop; "awkit status" shows where it
is. A run that stopped is gone on from with "awkit run": the STOP marker it
left ends that run and does not stand in the way of this one.

"awkit kickoff" is the former name of this command and still works.
`)
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageRun

	issue := fs.Int("issue", 0, "")
	dryRun := fs.Bool("dry-run", false, "")
	background := fs.Bool("background", false, "")
	// --force cleared the STOP marker of the last run. A run does that by
	// itself now; the flag is still taken, for the scripts that pass it.
	_ = fs.Bool("force", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageRun()
		return 0
	}
	if *issue < 0 {
		errorf("--issue takes an issue number, got %d\n", *issue)
		return 2
	}
	// AWKIT_ENGINE chose what ran the workflow while there was more than
	// the engine. A run that was asked for the Principal's does not start.
	removed, note := engineAsked()
	if removed {
		errorf("%s\n", note)
		return 2
	}

	// Paths
	configPath := config.Path(".")
	lockFile := filepath.Join(".ai", "state", "kickoff.lock")
	logDir := layout.Logs("")

	output := kickoff.NewOutputFormatter(os.Stdout)

	fmt.Println("")
	fmt.Println("AWK Run")
	fmt.Println("")
	if note != "" {
		output.Warning(note)
	}

	// Pre-flight checks
	preflight := kickoff.NewPreflightChecker(configPath, lockFile)
	results, err := preflight.RunAll()

	for _, r := range results {
		if r.Passed {
			if r.Warning {
				output.Warning(fmt.Sprintf("%s: %s", r.Name, r.Message))
			} else {
				output.Success(fmt.Sprintf("%s: %s", r.Name, r.Message))
			}
		} else {
			output.Error(fmt.Sprintf("%s: %s", r.Name, r.Message))
		}
	}

	if err != nil {
		fmt.Println("")
		output.Error(fmt.Sprintf("Pre-flight check failed: %v", err))
		output.Info("A run stops at the first check that fails. awkit doctor runs them all and says everything that is missing.")
		return 1
	}

	// A run for one ticket: that issue must be a ticket the run can work on.
	if *issue > 0 {
		title, err := checkRunTicket(context.Background(), configPath, *issue)
		if err != nil {
			output.Error(fmt.Sprintf("Ticket: %v", err))
			fmt.Println("")
			output.Error("Pre-flight check failed: the run was asked for one ticket and cannot work on it")
			return 1
		}
		output.Success(fmt.Sprintf("Ticket: #%d %s (the run is limited to it)", *issue, title))
	}

	if *dryRun {
		fmt.Println("")
		output.Success("Dry run complete. All pre-flight checks passed.")
		return 0
	}

	if err := startRun("."); err != nil {
		output.Error(fmt.Sprintf("The run could not start: %v", err))
		return 1
	}

	principalSessionID := ""
	var endSessionOnce sync.Once
	sessionMgr := session.NewManager(".")
	endPrincipalSession := func(reason string) {
		if principalSessionID == "" {
			return
		}
		endSessionOnce.Do(func() {
			// Write session_end event
			trace.WriteEvent(trace.ComponentPrincipal, trace.TypeSessionEnd, trace.LevelInfo,
				trace.WithData(map[string]string{"reason": reason}))
			trace.CloseGlobalWriter()

			if err := sessionMgr.EndPrincipal(principalSessionID, reason); err != nil {
				// Log error but continue - session end is best-effort
				fmt.Fprintf(os.Stderr, "Warning: failed to end principal session: %v\n", err)
			}
		})
	}

	// The run's session (named the Principal's: see internal/session).
	sessionID, err := sessionMgr.InitPrincipal()
	if err != nil {
		output.Warning(fmt.Sprintf("Failed to initialize session: %v", err))
	}
	if sessionID != "" {
		principalSessionID = sessionID
		defer endPrincipalSession("aborted")
		output.Success(fmt.Sprintf("Session: %s", sessionID))

		// Initialize event stream for this session
		if err := trace.InitGlobalWriter(".", sessionID); err != nil {
			output.Warning(fmt.Sprintf("Failed to initialize event stream: %v", err))
		}
	}

	// Lock manager
	lock := kickoff.NewLockManager(lockFile)

	if err := lock.Acquire(); err != nil {
		output.Error(fmt.Sprintf("Failed to acquire lock: %v", err))
		return 1
	}
	defer lock.Release()

	// Logger
	var logger *kickoff.RotatingLogger
	if *background {
		var err error
		logger, err = kickoff.NewRotatingLogger(logDir)
		if err != nil {
			output.Error(fmt.Sprintf("Failed to create logger: %v", err))
			return 1
		}
		defer logger.Close()
		output.Info(fmt.Sprintf("Background mode: logging to %s", logger.FilePath()))
	}

	// Get config
	config := preflight.Config()
	if config == nil {
		output.Error("Configuration not loaded")
		return 1
	}

	// Write session_start event (after config is loaded)
	trace.WriteEvent(trace.ComponentPrincipal, trace.TypeSessionStart, trace.LevelInfo,
		trace.WithData(map[string]string{
			"project": config.Project.Name,
			"session": principalSessionID,
		}))

	// Ensure the workflow's state-machine labels exist before the engine
	// starts. It adds and removes them as tickets move through the
	// pipeline; if they're missing, every `gh issue edit` logs a noisy
	// '<label> not found'. Best-effort — a permission failure is just a warning.
	ensureWorkflowLabels(configPath, output)

	// The engine runs the workflow, in the run's lock and session.
	return runEngine(*issue, logger, output, endPrincipalSession)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ensureWorkflowLabels creates the state-machine labels up front so the worker
// and reviewer don't spam '<label> not found' as they move issues through the
// pipeline. Best-effort: config/permission problems are a warning, not a blocker.
func ensureWorkflowLabels(configPath string, output *kickoff.OutputFormatter) {
	cfg, err := analyzer.LoadConfig(configPath)
	if err != nil {
		return // config errors are surfaced by preflight already
	}
	ghc := worker.NewGitHubClient(30 * time.Second)
	if err := ghc.EnsureLabels(context.Background(), cfg.GitHub.Repo, workflowLabelSpecs(cfg.GitHub.Labels)); err != nil {
		output.Warning(fmt.Sprintf("Some workflow labels could not be created: %v", err))
	}
}

// workflowLabelSpecs maps the configured label names to create specs with stable
// colors and descriptions.
func workflowLabelSpecs(l analyzer.LabelsConfig) []worker.LabelSpec {
	return []worker.LabelSpec{
		{Name: l.Task, Color: "1d76db", Description: "AWK automated task"},
		{Name: l.InProgress, Color: "fbca04", Description: "The implementer is writing this issue"},
		{Name: l.PRReady, Color: "0e8a16", Description: "PR is ready for review"},
		{Name: l.WorkerFailed, Color: "d93f0b", Description: "The implementer failed as often as it may"},
		{Name: l.NeedsHumanReview, Color: "d876e3", Description: "Needs human review"},
		{Name: l.ReviewFailed, Color: "b60205", Description: "Automated review failed"},
		{Name: l.MergeConflict, Color: "e99695", Description: "PR has merge conflicts"},
		{Name: l.NeedsRebase, Color: "c2e0c6", Description: "Branch needs rebase before merge"},
		{Name: l.Completed, Color: "5319e7", Description: "Task completed"},
	}
}

// startRun brings the project at root to where a run starts from, once its
// checks have passed: no STOP marker of the last run, and the count of the
// run's rounds at zero.
//
// It is one function so that it has a test. Each part was found missing the
// hard way: with the marker of the last run the first round ends this one,
// and with the count of the last run the run stops at a limit it reached
// long ago.
func startRun(root string) error {
	// The marker of the last run ended that run. This one starts without it.
	if err := stopmark.Clear(root); err != nil {
		return fmt.Errorf("the STOP marker of the last run cannot be cleared: %w", err)
	}
	if err := os.MkdirAll(layout.Logs(root), 0755); err != nil {
		return fmt.Errorf("the log directory cannot be created: %w", err)
	}
	file := layout.State(root, "loop_count")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return fmt.Errorf("the state directory cannot be created: %w", err)
	}
	if err := os.WriteFile(file, []byte("0"), 0644); err != nil {
		return fmt.Errorf("loop_count cannot be set to zero: %w", err)
	}
	return nil
}

// checkRunTicket checks that an issue is a ticket a run can be limited to, and
// returns its title.
func checkRunTicket(ctx context.Context, configPath string, issue int) (string, error) {
	taskLabel := analyzer.DefaultLabels().Task
	if cfg, err := analyzer.LoadConfig(configPath); err == nil && cfg.GitHub.Labels.Task != "" {
		taskLabel = cfg.GitHub.Labels.Task
	}
	info, err := worker.NewGitHubClient(30*time.Second).GetIssue(ctx, issue)
	if err != nil {
		return "", fmt.Errorf("issue #%d could not be read: %w", issue, err)
	}
	if problem := runTicketProblem(info, taskLabel); problem != "" {
		return "", fmt.Errorf("%s", problem)
	}
	return info.Title, nil
}

// runTicketProblem says why a run cannot be limited to an issue, or nothing
// when it can.
func runTicketProblem(info *worker.IssueInfo, taskLabel string) string {
	switch {
	case !info.IsOpen():
		return fmt.Sprintf("issue #%d is closed; reopen it to have it worked on", info.Number)
	case !info.HasLabel(taskLabel):
		return fmt.Sprintf("issue #%d is not a ticket: it does not carry the `%s` label", info.Number, taskLabel)
	}
	return ""
}

// reportEnding prints how a run ended for a reason and returns the command's
// exit code. about names the ticket or pull request the reason is about, when
// it is known.
func reportEnding(output *kickoff.OutputFormatter, reason, about string) int {
	ending := workflow.EndingFor(reason)
	fmt.Println("")
	if ending.Done {
		output.Success(ending.Summary + about)
	} else {
		output.Warning(ending.Summary + about)
	}
	output.Info(ending.Next)
	if ending.Done {
		return 0
	}
	return 1
}
