package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/connect"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/landing"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

func usageConnect() {
	fmt.Fprint(os.Stderr, `Put the project on GitHub: an origin, and its branches there

Usage:
  awkit connect --create <owner>/<name>   Make a private repository on GitHub
                                          with this computer's gh, and take it
                                          as origin
  awkit connect --remote <url>            Take a repository you have as origin
  awkit connect                           Use the origin the project has

Then the release and the integration branches the configuration names are
pushed to origin, each one origin does not have yet (an integration branch
that is nowhere is made from the release branch first). A branch origin has
is not pushed: one that is not as it is here is left as it is, and said.
Nothing is pushed by force, and no other branch is pushed.

It can be run again: a repository it made is not made again, and a branch
pushed is not pushed again. A repository that is on GitHub already is not
taken by --create: name it with --remote if it is this project's.

Where it is goes to `+layout.StateDir+`/connect/`+connect.RecordFile+` as it goes; the workbench
runs it and follows that.

Options:
  --create <owner>/<name>  The repository to make (private, always)
  --remote <url>           The address of a repository you have
  --state-root <dir>       The project (default: the root of the git repository)
  --help                   Show this help
`)
}

// What connecting asks of git and gh. Replaced in tests.
var connectRun landing.Runner = landing.Exec

func cmdConnect(args []string) int {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageConnect
	create := fs.String("create", "", "")
	remote := fs.String("remote", "", "")
	stateRoot := fs.String("state-root", "", "")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		errorf("awkit connect takes no %s: name the repository with --create or --remote\n\n", fs.Arg(0))
		usageConnect()
		return 2
	}
	if *create != "" && *remote != "" {
		errorf("--create and --remote: make a repository or take one you have, not both\n")
		return 2
	}
	root := *stateRoot
	if root == "" {
		var err error
		if root, err = resolveGitRoot(); err != nil {
			errorf("failed to resolve git root: %v\n", err)
			return 1
		}
	}

	// One at a time: a second one would push what the first is pushing.
	if last, err := connect.ReadRecord(root); err == nil && last.State == connect.Working && last.PID != os.Getpid() && kickoff.ProcessAlive(last.PID) {
		errorf("another awkit connect is at work on this project (pid %d): wait for it\n", last.PID)
		return 1
	}

	// Pushed from a process of its own, git has no terminal to ask for a
	// login on: it says so instead of waiting for one. A credential helper
	// (gh's, or the one git came with) still answers.
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	record := connect.Connect(ctx, connect.Options{
		Root: root, Create: strings.TrimSpace(*create), Remote: strings.TrimSpace(*remote), Run: connectRun,
		Save: func(record *connect.Record) { _ = connect.WriteRecord(root, record) },
		Say:  func(line string) { fmt.Println(line) },
	})
	if record.State == connect.Failed {
		errorf("%s\n", record.Error)
		return 1
	}
	fmt.Println("")
	where := record.URL
	if record.Repo != "" {
		where = "https://github.com/" + record.Repo
	}
	success("origin is %s, and the branches are there\n", where)
	if len(record.Differ) > 0 {
		warn("origin has %s otherwise than here, and it was left as it is: bring the two together with git (git pull) before a run\n", strings.Join(record.Differ, ", "))
	}
	return 0
}
