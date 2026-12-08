package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/workflow"
)

// engineAsked is what AWKIT_ENGINE asks of `awkit run`. The engine runs the
// workflow, and nothing else does: the variable chose between the engine,
// its shadow and the Principal's workflow while there were the three
// (design.md §14, task 5.5).
//
// removed says the Principal's workflow was asked for. The run does not
// start: a person who named another way to run the workflow is not given the
// engine in its place, which would hand out tickets they did not expect it
// to. For any other value the engine runs, and note is what to tell the
// person, "" when there is nothing to tell.
func engineAsked() (removed bool, note string) {
	asked := strings.TrimSpace(os.Getenv("AWKIT_ENGINE"))
	switch strings.ToLower(asked) {
	case "", "engine":
		return false, ""
	case "principal":
		return true, "AWKIT_ENGINE=principal asks for the Principal's workflow, which awkit no longer has: the engine runs the workflow. Unset AWKIT_ENGINE, and run awkit run again."
	case "shadow":
		return false, "AWKIT_ENGINE=shadow: the comparison with the Principal's workflow went with that workflow. The engine runs this run, as it did under shadow; the variable can be unset."
	default:
		return false, fmt.Sprintf("AWKIT_ENGINE=%s chooses nothing: the engine runs the workflow. The variable can be unset.", asked)
	}
}

// removedCommands are the commands the Principal's workflow ran, which went
// with it (task 5.5), and what does the work of each now.
var removedCommands = map[string]string{
	"analyze-next":     "The engine decides each next step itself: awkit run.",
	"dispatch-worker":  "The engine hands each ticket to its implementer: awkit run, or awkit run --issue N for one ticket.",
	"check-result":     "awkit status says where each ticket is, and awkit events --issue N what became of one.",
	"run-issue":        "awkit run --issue N works on one ticket.",
	"prepare-review":   "The engine reviews each pull request itself: awkit run.",
	"submit-review":    "The engine reviews each pull request itself: awkit run.",
	"jittest":          "The engine's tester writes and runs them where review.jittest is on: awkit run.",
	"stop-workflow":    "awkit stop asks the run that is going to stop.",
	"reconcile":        "The engine puts its tickets in order when a run starts: awkit run. awkit doctor says what earlier runs left behind.",
	"context-snapshot": "awkit status says where the run is.",
}

// removedCommand says that a command is one the Principal's workflow ran, and
// what to use now: a project's files of an earlier awkit may still call it.
func removedCommand(command, now string) string {
	return fmt.Sprintf("awkit %s was a step of the Principal's workflow, which awkit no longer has. %s\n", command, now)
}

// runEngine runs the engine as the project's run, in the run's lock that
// cmdRun holds, and ends it with the run's report and marker, then how it
// ended.
func runEngine(issue int, logger *kickoff.RotatingLogger, output *kickoff.OutputFormatter, endSession func(string)) int {
	root, err := filepath.Abs(".")
	if err != nil {
		output.Error(fmt.Sprintf("The project's folder: %v", err))
		endSession("failed")
		return 1
	}
	var log io.Writer = os.Stdout
	if logger != nil {
		log = logger
	}
	e, err := engine.New(engine.Options{Root: root, Only: issue, Log: log})
	if err != nil {
		output.Error(fmt.Sprintf("The engine could not start: %v", err))
		endSession("failed")
		return 1
	}
	defer e.Close()

	fmt.Println("")
	output.Info("The engine runs the workflow. `awkit stop` stops it when its step is done, `awkit stop --now` at once.")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reason, err := engine.Serve(ctx, e, engine.ServeOptions{})
	if err != nil {
		output.Error(fmt.Sprintf("The engine stopped: %v", err))
	}
	if reason == "" || !workflow.IsValidExitReason(reason) {
		reason = "error_exit"
	}
	if _, err := workflow.StopWorkflow(context.Background(), workflow.StopWorkflowOptions{Reason: reason, StateRoot: root, GHTimeout: 60 * time.Second}); err != nil {
		output.Warning(fmt.Sprintf("The run's report could not be written: %v", err))
	}
	code := reportEnding(output, reason, "")
	switch {
	case reason == engine.EndComplete:
		endSession("completed")
	case err != nil:
		endSession("failed")
	default:
		endSession("stopped")
	}
	return code
}
