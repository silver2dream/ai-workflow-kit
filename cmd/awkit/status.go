package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/migrate"
	status "github.com/silver2dream/ai-workflow-kit/internal/status"
)

func usageStatus() {
	fmt.Fprint(os.Stderr, `Show where the work is: the run, every ticket, and what to do next

  Run       whether a run is going, the step the engine is on, and how
            the last one ended
  Lanes     the tickets in the engine's hands, and those its last run
            finished: where each is, its pull request, how often it was
            tried again of how often it may be, why it needs you, and the
            latest verdict of a guardrail on it
  Tickets   every open ticket by the stage it is in: needs you, in review,
            in progress, back to its implementer, ready, waiting
  Next      the one thing to do next

Usage:
  awkit status [options]

Options:
  --offline     Do not ask GitHub: the run only, no tickets
  --json        Output JSON

Examples:
  awkit status
  awkit status --json
`)
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageStatus

	offline := fs.Bool("offline", false, "")
	jsonOut := fs.Bool("json", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageStatus()
		return 0
	}

	output := kickoff.NewOutputFormatter(os.Stdout)

	report, err := status.Collect(".", status.Options{})
	if err != nil {
		output.Error(fmt.Sprintf("Failed to collect status: %v", err))
		return 1
	}

	// The configuration says which project this is and by which labels its
	// tickets are read. A directory without one is not set up; a project
	// whose files are where an earlier awkit kept them is told so below.
	cfg, cfgErr := config.LoadFile(config.Path("."))
	if cfgErr != nil {
		cfg = nil
	}
	view := collectStatusView(context.Background(), report, cfg, *offline)

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(struct {
			status.Report
			Tickets *status.Tickets `json:"tickets,omitempty"`
			Engine  engine.View     `json:"engine"`
		}{report, view.Tickets, view.Engine}); err != nil {
			output.Error(fmt.Sprintf("Failed to write JSON: %v", err))
			return 1
		}
		return 0
	}

	fmt.Println("")

	// What follows is read from where awkit keeps a project's files now. In a
	// project that has not been upgraded it would read as "nothing has run".
	if migrate.UsesOldLayout(".") {
		output.Warning("This project keeps files where an earlier awkit put them: what is shown below does not see them. Run 'awkit upgrade'.")
	} else if cfgErr != nil && !os.IsNotExist(cfgErr) {
		output.Warning(fmt.Sprintf("The configuration cannot be used: %v", cfgErr))
	}

	printStatus(os.Stdout, view)
	return 0
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
