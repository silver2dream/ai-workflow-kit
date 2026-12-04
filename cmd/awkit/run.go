package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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

AWKIT_ENGINE says what runs the workflow:
  (unset), engine  awkit's engine
  shadow           the engine, and each of its decisions is compared with the
                   one the Principal's workflow would make; awkit status says
                   how they compared
  principal        the Principal's workflow, in a Claude Code session; the
                   next version removes it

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

	// Paths
	configPath := config.Path(".")
	lockFile := filepath.Join(".ai", "state", "kickoff.lock")
	logDir := layout.Logs("")

	output := kickoff.NewOutputFormatter(os.Stdout)

	fmt.Println("")
	fmt.Println("AWK Run")
	fmt.Println("")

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

	if err := startRun(".", *issue); err != nil {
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

	// Initialize Principal session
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

	// Ensure the workflow's state-machine labels exist before the Principal
	// starts. The worker and reviewer add/remove these as issues move through the
	// pipeline; if they're missing, every `gh issue edit` logs a noisy
	// '<label> not found'. Best-effort — a permission failure is just a warning.
	ensureWorkflowLabels(configPath, output)

	// The engine runs the workflow, in the run's lock and session, unless
	// AWKIT_ENGINE=principal asks for the Principal's workflow.
	mode, unknown := engineMode()
	if unknown != "" {
		output.Warning(fmt.Sprintf("AWKIT_ENGINE=%s is not a way to run the workflow (engine, shadow or principal): the engine runs it.", unknown))
	}
	if mode != modePrincipal {
		return runEngine(mode, *issue, logger, output, endPrincipalSession)
	}
	output.Warning("AWKIT_ENGINE=principal: the Principal's workflow runs this time, in a Claude Code session. The next version removes it; without AWKIT_ENGINE the engine runs the workflow.")
	noteDeprecated(".", "AWKIT_ENGINE=principal")

	// Build Claude CLI command
	// Use stream-json format for real-time streaming output
	// Use principal-workflow Skill for deterministic workflow execution
	//
	// The Principal runs fully autonomously: `awkit run` has no human to
	// answer permission prompts. It therefore MUST run with a non-interactive
	// permission mode, or the first tool call requiring approval hangs forever.
	// Default to `auto` (Claude Code v2.1.83+): a background classifier
	// auto-approves routine actions and blocks genuinely dangerous ones, so we
	// get autonomy with a safety net. Override via AWKIT_PRINCIPAL_PERMISSION_MODE
	// (e.g. `bypassPermissions` — equivalent to the Worker's
	// --dangerously-skip-permissions — for locked-down or older environments
	// where `auto` is unavailable).
	permissionMode := getEnvString("AWKIT_PRINCIPAL_PERMISSION_MODE", "auto")
	// Its tool calls are checked against the principal's policy, by the
	// settings it is started with (principal_guard.go).
	guardArgs, err := principalGuardArgs(".", config)
	if err != nil {
		output.Error(err.Error())
		endPrincipalSession("failed")
		return 1
	}
	claudeCmd := "claude"
	claudeArgs := append([]string{
		"--print",
		"--output-format", "stream-json",
		"--verbose",
		"--permission-mode", permissionMode,
	}, guardArgs...)
	claudeArgs = append(claudeArgs, "-p", principalPromptFor(*issue))

	fmt.Println("")
	if *issue > 0 {
		output.Info(fmt.Sprintf("Starting workflow for project: %s (ticket #%d only)", config.Project.Name, *issue))
	} else {
		output.Info(fmt.Sprintf("Starting workflow for project: %s", config.Project.Name))
	}
	fmt.Println("")

	// Multi-session loop: restart Principal when pending work remains.
	maxSessions := getEnvInt("AWKIT_MAX_SESSIONS", 50)

	// G8 fix: exponential backoff for session restarts
	const (
		minRestartDelay = 3 * time.Second
		maxRestartDelay = 60 * time.Second
	)
	restartDelay := minRestartDelay

	signalHandler := kickoff.NewSignalHandler(nil, lock)
	signalHandler.SetCleanupCallback(func() {
		endPrincipalSession("interrupted")
	})
	signalHandler.Setup()

	var lastNext analyzeNextVars

	for sessionIndex := 1; sessionIndex <= maxSessions; sessionIndex++ {
		// Write loop_start event
		trace.WriteEvent(trace.ComponentPrincipal, trace.TypeLoopStart, trace.LevelInfo,
			trace.WithData(map[string]any{
				"loop":         sessionIndex,
				"max_sessions": maxSessions,
			}))

		if code, ended := endedByMarker(output); ended {
			endPrincipalSession("stopped")
			return code
		}

		if sessionIndex == 1 {
			output.Info(fmt.Sprintf("Starting Principal session (1/%d)...", maxSessions))
		} else {
			output.Info(fmt.Sprintf("Restarting Principal session (%d/%d)...", sessionIndex, maxSessions))
		}

		exitCode, err := runClaudeSession(runClaudeSessionArgs{
			ClaudeCmd:     claudeCmd,
			ClaudeArgs:    claudeArgs,
			LogDir:        logDir,
			Logger:        logger,
			SignalHandler: signalHandler,
			Output:        output,
		})
		if err != nil {
			fmt.Println("")
			output.Error(fmt.Sprintf("Workflow failed (Claude session error): %v", err))
			endPrincipalSession("failed")
			return 1
		}
		if exitCode != 0 {
			fmt.Println("")
			output.Error("Workflow failed (Claude session exited with error)")
			endPrincipalSession("failed")
			return 1
		}

		if code, ended := endedByMarker(output); ended {
			endPrincipalSession("stopped")
			return code
		}

		next, err := runAnalyzeNext(context.Background(), analyzeNextArgs{
			Timeout:            30 * time.Second,
			PrincipalSessionID: principalSessionID,
			Issue:              *issue,
		})
		if err != nil {
			// Write loop_decision event for error case
			trace.WriteDecisionEvent(trace.ComponentPrincipal, trace.TypeLoopDecision, trace.Decision{
				Rule:       "analyze_next failed",
				Conditions: map[string]any{"error": err.Error()},
				Result:     "PAUSE",
			})
			fmt.Println("")
			output.Warning(fmt.Sprintf("Workflow paused (failed to determine next action: %v)", err))
			output.Info("Run `awkit status` for offline details.")
			endPrincipalSession("paused")
			return 1
		}
		lastNext = next

		// Write loop_decision event
		trace.WriteDecisionEvent(trace.ComponentPrincipal, trace.TypeLoopDecision, trace.Decision{
			Rule: "next_action determines loop continuation",
			Conditions: map[string]any{
				"next_action":  next.NextAction,
				"issue_number": next.IssueNumber,
				"pr_number":    next.PRNumber,
				"exit_reason":  next.ExitReason,
				"loop":         sessionIndex,
			},
			Result: func() string {
				switch next.NextAction {
				case "all_complete":
					return "STOP_COMPLETE"
				case "none":
					return "STOP_NONE"
				default:
					return "CONTINUE"
				}
			}(),
		})

		switch next.NextAction {
		case "all_complete":
			fmt.Println("")
			output.Success("Workflow completed")
			endPrincipalSession("completed")
			return 0
		case "none":
			reason := strings.TrimSpace(next.ExitReason)
			if reason == "" {
				reason = "none"
			}
			code := reportEnding(output, reason, formatAnalyzeNextContext(next))
			endPrincipalSession("stopped")
			return code
		default:
			output.Info(fmt.Sprintf("Pending: %s%s (restarting in %s)", next.NextAction, formatAnalyzeNextContext(next), restartDelay))
			time.Sleep(restartDelay)
			// G8 fix: exponential backoff - double delay for next restart, capped at max
			restartDelay = min(restartDelay*2, maxRestartDelay)
		}
	}

	fmt.Println("")
	output.Warning(fmt.Sprintf("Workflow paused (max sessions reached: %d)%s", maxSessions, formatAnalyzeNextContext(lastNext)))
	output.Info("Run `awkit status` for offline details.")
	endPrincipalSession("paused")
	return 1
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d.Minutes())
	seconds := int(d.Seconds()) % 60
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

// extractTextFromStreamJSON extracts text content from Claude CLI stream-json output
// Stream JSON format has different event types:
// - {"type":"system","subtype":"init",...} - initialization
// - {"type":"assistant","message":{...}} - assistant response with content
// - {"type":"result","subtype":"success",...} - final result
// ansiEscape matches ANSI/VT escape sequences (SGR colors, cursor moves, ...).
// When claude runs inside a PTY it detects a TTY and injects these into the
// stream-json output; they must be removed before a line can be parsed as JSON
// or the whole event is dropped/garbled.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// sanitizeStreamLine strips ANSI escapes and stray carriage returns/NULs that
// a PTY may interleave with the JSON stream.
func sanitizeStreamLine(line string) string {
	line = ansiEscape.ReplaceAllString(line, "")
	line = strings.ReplaceAll(line, "\r", "")
	line = strings.ReplaceAll(line, "\x00", "")
	return strings.TrimSpace(line)
}

// summarizeCommand collapses a shell command to a single length-bounded line for
// [EXEC] display. Without it a multi-line command — e.g. a reviewer heredoc that
// inlines an entire review body — dumps hundreds of lines to the console.
func summarizeCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if i := strings.IndexAny(cmd, "\r\n"); i >= 0 {
		cmd = strings.TrimSpace(cmd[:i]) + " …"
	}
	const maxRunes = 200
	if r := []rune(cmd); len(r) > maxRunes {
		cmd = strings.TrimSpace(string(r[:maxRunes])) + " …"
	}
	return cmd
}

func extractTextFromStreamJSON(line string) string {
	line = sanitizeStreamLine(line)
	if line == "" {
		return ""
	}

	// Quick check if it's JSON
	if line[0] != '{' {
		return line // Not JSON, return as-is
	}

	// Parse JSON
	var event map[string]any
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return "" // Invalid JSON, skip
	}

	eventType, _ := event["type"].(string)

	switch eventType {
	case "assistant":
		// Only extract Bash tool_use commands, skip text content (Claude's narration)
		// The tailers handle [PRINCIPAL] and [WORKER] log output
		message, ok := event["message"].(map[string]any)
		if !ok {
			return ""
		}
		content, ok := message["content"].([]any)
		if !ok {
			return ""
		}

		var texts []string
		for _, item := range content {
			if contentItem, ok := item.(map[string]any); ok {
				contentType, _ := contentItem["type"].(string)
				// Only extract Bash commands, skip "text" (Claude's narration)
				if contentType == "tool_use" {
					toolName, _ := contentItem["name"].(string)
					if toolName == "Bash" || toolName == "bash" || toolName == "execute_bash" {
						if input, ok := contentItem["input"].(map[string]any); ok {
							if cmd, ok := input["command"].(string); ok {
								texts = append(texts, fmt.Sprintf("[EXEC] %s", summarizeCommand(cmd)))
							}
						}
					}
				}
			}
		}
		return strings.Join(texts, "\n")

	case "user":
		// Skip tool_result extraction - the tailers handle log output
		// The eval-able variables (NEXT_ACTION=...) are for Claude's context, not user display
		return ""

	case "content_block_delta":
		// Skip streaming text deltas - we don't want Claude's narration
		return ""

	case "result":
		// The content itself was already streamed via "assistant" events,
		// but the result event carries the session's token/cost usage.
		return recordSessionUsage(event)

	default:
		// Skip other event types (system, etc.)
		return ""
	}
}

// recordSessionUsage extracts token/cost usage from a Claude stream-json
// "result" event, emits a session_usage trace event, and returns a one-line
// summary for display. Returns "" when the event carries no usage data.
func recordSessionUsage(event map[string]any) string {
	cost, _ := event["total_cost_usd"].(float64)
	var tokensIn, tokensOut int64
	if usage, ok := event["usage"].(map[string]any); ok {
		if f, ok := usage["input_tokens"].(float64); ok {
			tokensIn = int64(f)
		}
		if f, ok := usage["output_tokens"].(float64); ok {
			tokensOut = int64(f)
		}
	}
	if cost == 0 && tokensIn == 0 && tokensOut == 0 {
		return ""
	}

	trace.WriteEvent(trace.ComponentPrincipal, trace.TypeSessionUsage, trace.LevelInfo,
		trace.WithData(map[string]any{
			"cost_usd":   cost,
			"tokens_in":  tokensIn,
			"tokens_out": tokensOut,
		}))

	return fmt.Sprintf("[COST] session usage: $%.4f (in: %d, out: %d tokens)", cost, tokensIn, tokensOut)
}

type analyzeNextVars struct {
	NextAction  string
	IssueNumber string
	PRNumber    string
	ExitReason  string
	MergeIssue  string // conflict | rebase - indicates Worker needs to fix merge issues
}

type analyzeNextArgs struct {
	Timeout            time.Duration
	PrincipalSessionID string
	Issue              int // the one ticket the run is limited to, or 0
}

func runAnalyzeNext(ctx context.Context, args analyzeNextArgs) (analyzeNextVars, error) {
	ctx, cancel := context.WithTimeout(ctx, args.Timeout)
	defer cancel()

	a, err := analyzerFor(".", args.Issue)
	if err != nil {
		return analyzeNextVars{}, fmt.Errorf("analyze-next failed: %w", err)
	}
	decision, err := a.Decide(ctx)
	if err != nil {
		return analyzeNextVars{}, fmt.Errorf("analyze-next failed: %w", err)
	}

	return analyzeNextVars{
		NextAction:  decision.NextAction,
		IssueNumber: strconv.Itoa(decision.IssueNumber),
		PRNumber:    strconv.Itoa(decision.PRNumber),
		ExitReason:  decision.ExitReason,
		MergeIssue:  decision.MergeIssue,
	}, nil
}

func formatAnalyzeNextContext(v analyzeNextVars) string {
	parts := make([]string, 0, 5)
	if strings.TrimSpace(v.IssueNumber) != "" {
		parts = append(parts, "issue="+v.IssueNumber)
	}
	if strings.TrimSpace(v.PRNumber) != "" {
		parts = append(parts, "pr="+v.PRNumber)
	}
	if strings.TrimSpace(v.MergeIssue) != "" {
		parts = append(parts, "merge="+v.MergeIssue)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, " ") + ")"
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

func getEnvInt(name string, defaultValue int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return defaultValue
	}
	return value
}

func getEnvString(name, defaultValue string) string {
	if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
		return raw
	}
	return defaultValue
}

type runClaudeSessionArgs struct {
	ClaudeCmd     string
	ClaudeArgs    []string
	LogDir        string
	Logger        *kickoff.RotatingLogger
	SignalHandler *kickoff.SignalHandler
	Output        *kickoff.OutputFormatter
}

func runClaudeSession(args runClaudeSessionArgs) (int, error) {
	executor, err := kickoff.NewPTYExecutor(args.ClaudeCmd, args.ClaudeArgs)
	if err != nil {
		return 1, fmt.Errorf("failed to create executor: %w", err)
	}
	// Run the Principal headless (plain pipes, no PTY). A `claude --print
	// --output-format stream-json` child that detects a TTY switches to
	// interactive mode and blocks forever on tool-permission prompts nobody can
	// answer — the root cause of the silent multi-minute kickoff hang on Windows
	// (ConPTY) and native Unix PTYs. Pipes also emit clean JSON with no ANSI.
	executor.SetStandardMode(true)
	defer executor.Close()

	args.SignalHandler.SetExecutor(executor)

	fanIn := kickoff.NewFanInManager(1000)
	defer fanIn.Stop()

	args.SignalHandler.SetFanInManager(fanIn)
	fanIn.StartPrincipalTailer(args.LogDir)

	if err := executor.Start(); err != nil {
		return 1, fmt.Errorf("failed to start Claude CLI: %w", err)
	}

	if executor.IsFallback() {
		args.Output.Warning("PTY initialization failed, using standard execution")
	}

	var currentMonitor *kickoff.IssueMonitor
	var currentSpinner *kickoff.Spinner

	parser := kickoff.NewOutputParserWithTailerCallbacks(
		func(issueID int) {
			if currentMonitor != nil {
				currentMonitor.Stop("new_issue")
			}
			if currentSpinner != nil {
				currentSpinner.Stop("")
			}

			currentSpinner = kickoff.NewSpinner(issueID, os.Stdout)
			currentMonitor = kickoff.NewIssueMonitor(issueID, currentSpinner)

			currentMonitor.SetCommentCallback(func(commentType, prURL string) {
				if currentSpinner != nil {
					currentSpinner.Pause()
					currentSpinner.ClearLine()
				}

				if prURL != "" {
					args.Output.WorkerMessage(issueID, fmt.Sprintf("%s (PR: %s)", commentType, prURL))
				} else {
					args.Output.WorkerMessage(issueID, commentType)
				}

				if currentSpinner != nil {
					currentSpinner.Resume()
				}
			})

			args.SignalHandler.AddMonitor(currentMonitor)
			currentSpinner.Start()
			currentMonitor.Start()
		},
		func() {
			if currentMonitor != nil {
				currentMonitor.Stop("worker_complete")
				args.SignalHandler.RemoveMonitor(currentMonitor)
			}
			if currentSpinner != nil {
				duration := currentSpinner.Duration()
				currentSpinner.Stop(fmt.Sprintf("✓ [#%d] Worker completed (%s)",
					currentMonitor.IssueID(),
					formatDuration(duration)))
			}
			currentMonitor = nil
			currentSpinner = nil
		},
		func(issueID int) {
			fanIn.StartWorkerTailer(args.LogDir, issueID)
		},
		func() {
			fanIn.StopWorkerTailer()
		},
	)

	outputReader := executor.Output()
	const maxScanTokenSize = 1024 * 1024 // 1MB

	go func() {
		defer fanIn.Stop()

		scanner := bufio.NewScanner(outputReader)
		buf := make([]byte, maxScanTokenSize)
		scanner.Buffer(buf, maxScanTokenSize)

		for scanner.Scan() {
			line := scanner.Text()
			text := extractTextFromStreamJSON(line)
			if text == "" {
				continue
			}
			fanIn.SendClaudeLine(text)
		}
	}()

	var writers []io.Writer
	if args.Logger != nil {
		writers = append(writers, args.Logger)
	}

	for logLine := range fanIn.Channel() {
		if currentSpinner != nil {
			currentSpinner.Pause()
			currentSpinner.ClearLine()
		}

		colorizedLine := args.Output.ColorizeLogLine(logLine.Text)
		fmt.Println(colorizedLine)

		for _, w := range writers {
			fmt.Fprintln(w, logLine.Text)
		}

		if currentSpinner != nil {
			currentSpinner.Resume()
		}

		parser.Parse(logLine.Text)
	}

	exitCode := 0
	if err := executor.Wait(); err != nil {
		if !args.SignalHandler.IsShutdown() {
			args.Output.Error(fmt.Sprintf("Claude CLI exited with error: %v", err))
		}
		exitCode = 1
	}

	if currentMonitor != nil {
		currentMonitor.Stop("process_exit")
	}
	if currentSpinner != nil {
		currentSpinner.Stop("")
	}

	return exitCode, nil
}

// principalPrompt starts every Principal session. A run is unattended, and
// the prompt is the only place the session can learn that: a step that needs
// a human decision has to stop the workflow, because a question would go
// unanswered and the session would simply be restarted.
const principalPrompt = "Run the AWK principal workflow. This run is unattended: nobody can answer questions, so when a step needs a human decision, stop the workflow with `awkit stop-workflow` as the skill describes instead of asking."

// principalPromptFor is the prompt of a run, which may be limited to one
// ticket. The limit itself is not the Principal's to keep: `awkit analyze-next`
// applies it. The prompt only says what to expect.
func principalPromptFor(issue int) string {
	if issue <= 0 {
		return principalPrompt
	}
	return principalPrompt + fmt.Sprintf(" This run is limited to issue #%d: `awkit analyze-next` reports work for that ticket only, and the run is over when that ticket is done or needs a person.", issue)
}

// setRunScope passes the limit of a run on to every awkit command the run
// starts, the Principal's included: they read it from the environment. A run
// without --issue has no limit, whatever the shell that started it had set.
func setRunScope(issue int) {
	if issue > 0 {
		_ = os.Setenv(analyzer.ScopeEnv, strconv.Itoa(issue))
		return
	}
	_ = os.Unsetenv(analyzer.ScopeEnv)
}

// startRun brings the project at root to where a run starts from, once its
// checks have passed: what the commands of the run are told through the
// environment (the ticket the run is limited to, how long the Principal's
// shell lets a command run), no STOP marker of the last run, and the counters
// of the loop's limits at zero.
//
// It is one function so that it has a test. Each part was found missing the
// hard way: without the shell timeouts a Worker is killed twelve minutes in,
// with the marker of the last run the first analyze-next ends this one, and
// with the counters of the last run the loop stops at a limit it reached
// long ago.
func startRun(root string, issue int) error {
	setRunScope(issue)
	setPrincipalShellTimeouts()

	// The marker of the last run ended that run. This one starts without it.
	if err := stopmark.Clear(root); err != nil {
		return fmt.Errorf("the STOP marker of the last run cannot be cleared: %w", err)
	}
	if err := os.MkdirAll(layout.Logs(root), 0755); err != nil {
		return fmt.Errorf("the log directory cannot be created: %w", err)
	}
	for _, counter := range []string{"loop_count", "consecutive_failures"} {
		file := layout.State(root, counter)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			return fmt.Errorf("the state directory cannot be created: %w", err)
		}
		if err := os.WriteFile(file, []byte("0"), 0644); err != nil {
			return fmt.Errorf("%s cannot be set to zero: %w", counter, err)
		}
	}
	return nil
}

// principalShellTimeout is how long the Principal's shell tool lets one
// command run: as long as a dispatch waits for its Worker, and a little more
// for what the dispatch does afterwards.
const principalShellTimeout = worker.DefaultWorkerTimeout + 5*time.Minute

// shellTimeoutSettings are the two settings of Claude Code's shell tool: how
// long a command runs when the model names no timeout, and the longest
// timeout the model may name.
var shellTimeoutSettings = []string{"BASH_DEFAULT_TIMEOUT_MS", "BASH_MAX_TIMEOUT_MS"}

// setPrincipalShellTimeouts lets the commands of the session a run starts
// take as long as a Worker may. Claude Code moves a command that outlives
// its timeout (two minutes when nothing is set) to the background and stops
// it ten minutes later. `awkit dispatch-worker` waits for the Worker, so a
// Worker that needed longer than that was killed in the middle of its work
// and came back as crashed, attempt after attempt.
//
// A setting that is already at least this high is the user's and stays.
// Subagents and a Worker with the claude-code backend are started from this
// session and get the same settings.
func setPrincipalShellTimeouts() {
	want := principalShellTimeout.Milliseconds()
	for _, name := range shellTimeoutSettings {
		if current, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64); err == nil && current >= want {
			continue
		}
		_ = os.Setenv(name, strconv.FormatInt(want, 10))
	}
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

// endedByMarker says how the run ended when the STOP marker is there: what
// happened and what to do next, in words, and the code the command ends
// with. The code is 0 when the work is done or a person asked for the stop,
// and 1 when the run stopped short and something has to be looked at; it was
// 0 for every stop, "a ticket needs you" included.
func endedByMarker(output *kickoff.OutputFormatter) (code int, ended bool) {
	reason, present := stopmark.Read(".")
	if !present {
		return 0, false
	}
	return reportEnding(output, reason, ""), true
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
