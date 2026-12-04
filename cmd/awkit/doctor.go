package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/doctor"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/reset"
)

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageDoctor
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showHelp || *showHelpShort {
		usageDoctor()
		return 0
	}

	cwd, _ := os.Getwd()
	probe := kickoff.NewPreflightChecker(config.Path("."), filepath.Join(layout.StateDir, "kickoff.lock"))
	return printDoctor(os.Stdout, doctor.Setup(probe), doctor.New(cwd).RunAll(context.Background()))
}

// printDoctor writes the doctor's two halves and its verdict, and returns the
// command's exit code: 1 when something has to be fixed before a run.
func printDoctor(w io.Writer, setup, state []doctor.CheckResult) int {
	fmt.Fprintln(w, bold("What a run needs"))
	printChecks(w, setup)

	fmt.Fprintln(w)
	fmt.Fprintln(w, bold("What earlier runs left behind"))
	printChecks(w, state)

	errors, warnings := doctorTotals(append(append([]doctor.CheckResult{}, setup...), state...))
	fmt.Fprintln(w)
	fmt.Fprintln(w, doctorVerdict(errors, warnings))

	for _, r := range state {
		if r.CanClean {
			fmt.Fprintln(w, "What earlier runs left behind is cleared with: awkit reset (awkit reset --dry-run shows what it would clear)")
			break
		}
	}

	if errors > 0 {
		return 1
	}
	return 0
}

// printChecks writes a list of checks, one a line: a mark, what was looked
// at, and what was found.
func printChecks(w io.Writer, results []doctor.CheckResult) {
	if len(results) == 0 {
		fmt.Fprintln(w, "  nothing")
		return
	}
	for _, r := range results {
		mark := green("✓")
		switch r.Status {
		case "warning":
			mark = yellow("!")
		case "error":
			mark = colorRed + "✗" + colorReset
		}
		fmt.Fprintf(w, "  %s %s: %s\n", mark, r.Name, r.Message)
	}
}

func cmdReset(args []string) int {
	fs := flag.NewFlagSet("reset", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "Show what would be reset without making changes")
	all := fs.Bool("all", false, "Reset all state including results")
	state := fs.Bool("state", false, "Reset state files (loop_count, consecutive_failures)")
	attempts := fs.Bool("attempts", false, "Reset attempt tracking files")
	stop := fs.Bool("stop", false, "Remove STOP marker")
	lock := fs.Bool("lock", false, "Remove lock file")
	deprecated := fs.Bool("deprecated", false, "Remove deprecated files")
	results := fs.Bool("results", false, "Reset result files")
	traces := fs.Bool("traces", false, "Reset per-issue trace files (worker liveness records used by check-result)")
	events := fs.Bool("events", false, "Reset event stream files")
	labels := fs.Bool("labels", false, "Reset blocking labels (worker-failed, review-failed) on GitHub issues")
	temp := fs.Bool("temp", false, "Clean ticket temp files ("+layout.TempDir+"/ticket-*.md)")
	sessions := fs.Bool("sessions", false, "Clean old session files (keep last 5)")
	reports := fs.Bool("reports", false, "Clean old workflow reports")
	orphans := fs.Bool("orphans", false, "Clean orphaned .tmp files older than 1 hour")
	fs.Usage = usageReset

	if err := fs.Parse(args); err != nil {
		return 2
	}

	// If no specific flags, default to common reset
	noFlags := !*state && !*attempts && !*stop && !*lock && !*deprecated &&
		!*results && !*traces && !*events && !*labels && !*all &&
		!*temp && !*sessions && !*reports && !*orphans

	cwd, _ := os.Getwd()
	resetter := reset.New(cwd)
	resetter.SetDryRun(*dryRun)

	if *dryRun {
		fmt.Println("Dry run mode - no changes will be made")
		fmt.Println()
	}

	fmt.Println("AWK Reset")
	fmt.Println("=========")
	fmt.Println()

	ctx := context.Background()
	var allResults []reset.Result

	if *all || *state || noFlags {
		allResults = append(allResults, resetter.ResetState()...)
	}
	if *all || *attempts || noFlags {
		allResults = append(allResults, resetter.ResetAttempts()...)
	}
	if *all || *stop || noFlags {
		allResults = append(allResults, resetter.ResetStop())
	}
	if *all || *lock {
		allResults = append(allResults, resetter.ResetLock())
	}
	if *all || *deprecated || noFlags {
		allResults = append(allResults, resetter.ResetDeprecated()...)
	}
	if *all || *results {
		allResults = append(allResults, resetter.Results()...)
	}
	if *all || *traces {
		allResults = append(allResults, resetter.ResetTraces()...)
	}
	if *all || *events {
		allResults = append(allResults, resetter.ResetEvents()...)
	}
	if *all || *temp || noFlags {
		allResults = append(allResults, resetter.CleanTemp()...)
	}
	if *all || *orphans || noFlags {
		allResults = append(allResults, resetter.CleanOrphans()...)
	}
	if *all || *sessions || noFlags {
		allResults = append(allResults, resetter.CleanSessions()...)
	}
	if *all || *reports {
		allResults = append(allResults, resetter.CleanReports()...)
	}
	if *all || *labels {
		allResults = append(allResults, resetter.ResetGitHubLabel(ctx, "review-failed", "pr-ready")...)
		allResults = append(allResults, resetter.ResetGitHubLabel(ctx, "worker-failed", "ai-task")...)
	}

	var success, failed int
	for _, r := range allResults {
		var status string
		if r.Success {
			status = colorGreen + "OK" + colorReset
			success++
		} else {
			status = colorRed + "FAILED" + colorReset
			failed++
		}
		fmt.Printf("[%s] %s: %s\n", status, r.Name, r.Message)
	}

	if len(allResults) == 0 {
		fmt.Println("Nothing to reset.")
	} else {
		fmt.Println()
		if failed > 0 {
			fmt.Printf("%s%d failed%s, ", colorRed, failed, colorReset)
		}
		fmt.Printf("%s%d reset%s\n", colorGreen, success, colorReset)
	}

	if failed > 0 {
		return 1
	}
	return 0
}

func usageDoctor() {
	fmt.Fprint(os.Stderr, `Check everything a run needs, and what earlier runs left behind

What a run needs: the tools (gh and its login, claude, the implementer's backend),
a configuration that is valid, the branch pull requests go to, the remote and
write access to it. "awkit run" checks the same and stops at the first that
fails; the doctor says all of them at once, each with what to do about it.

What earlier runs left behind: a lock, a STOP marker, counters, issues whose
labels say they are stuck.

Usage:
  awkit doctor

It ends with 1 when something has to be fixed before a run.
`)
}

func usageReset() {
	fmt.Fprint(os.Stderr, `Reset AWK project state for a fresh start

This command resets state files to allow a fresh start.
Without flags, it resets common state (loop_count, consecutive_failures,
attempts, STOP marker, deprecated files, temp tickets, old sessions, orphan .tmp files).

Usage:
  awkit reset [options]

Options:
  --dry-run     Show what would be reset without making changes
  --all         Reset all state including results, traces, events, lock, and cleanup
  --state       Reset state files (loop_count, consecutive_failures)
  --attempts    Reset attempt tracking files
  --stop        Remove STOP marker
  --lock        Remove lock file (use with caution)
  --deprecated  Remove deprecated files
  --results     Reset result files
  --traces      Reset old trace files (.ai/state/traces/)
  --events      Reset event stream files (.ai/state/events/)
  --labels      Reset blocking labels (worker-failed, review-failed) on GitHub issues
  --temp        Clean ticket temp files (`+layout.TempDir+`/ticket-*.md)
  --sessions    Clean old session files (keep last 5)
  --reports     Clean old workflow reports (.ai/state/workflow-report-*.md)
  --orphans     Clean orphaned .tmp files older than 1 hour

Examples:
  awkit reset              # Reset common state (includes --temp, --sessions, --orphans)
  awkit reset --dry-run    # Preview what would be reset
  awkit reset --all        # Reset everything (including traces, events, sessions, reports)
  awkit reset --traces     # Clean old trace files after upgrade
  awkit reset --sessions   # Clean old session files (keep last 5)
  awkit reset --reports    # Clean old workflow reports
  awkit reset --labels     # Reset stuck labels (worker-failed, review-failed) on GitHub

Note: To fix missing permissions, use 'awkit upgrade' instead.
`)
}
