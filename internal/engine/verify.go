package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
)

// TestRunner runs a lane's tests, the review's and the merge queue's:
// on this computer, or in the lane's verify container (isolation:
// container, design.md §5.8, 3.3b).
type TestRunner func(ctx context.Context, issue int, dir, command, language string, timeout time.Duration) reviewer.TestRun

// hostTests runs a lane's tests on this computer.
func hostTests(ctx context.Context, _ int, dir, command, language string, timeout time.Duration) reviewer.TestRun {
	return reviewer.RunTests(ctx, dir, command, language, timeout)
}

// containerTests runs a lane's tests in its verify container, as
// reviewer.RunTests runs them on this computer: the command made verbose for
// the language, within the time limit of a test command.
func containerTests(box *sandbox.Sandbox) TestRunner {
	return func(ctx context.Context, issue int, dir, command, language string, timeout time.Duration) reviewer.TestRun {
		if timeout == 0 {
			timeout = 5 * time.Minute
		}
		verbose := reviewer.EnhanceTestCommandForVerbose(command, language)
		fmt.Printf("[VERIFY] Executing tests in the verify container: %s\n", verbose)
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		out, err := box.Verify(ctx, issue, dir, verbose)
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("the tests ran out of time after %v, the limit of one build or test command (timeouts.verify_minutes in %s): %w",
				timeout, layout.ConfigFile, context.DeadlineExceeded)
		}
		return reviewer.TestRun{Command: verbose, Output: out, Err: err}
	}
}

// dropCache removes the cache volume of a lane that ended (container mode):
// what its verify container and agents kept of the toolchains is no one's
// now.
func (e *Engine) dropCache(issue int) {
	if e.sandbox == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := e.sandbox.DropCache(ctx, issue); err != nil {
		e.logf("#%d: its cache volume was not removed (the next run's sweep removes it): %v", issue, err)
	}
}

// containerVerify runs a command of the implementer's verification in the
// lane's verify container, in the repo's folder of the worktree.
func containerVerify(box *sandbox.Sandbox) func(ctx context.Context, issue int, worktree, dir, command string) (string, error) {
	return func(ctx context.Context, issue int, worktree, dir, command string) (string, error) {
		if dir != "" && dir != "." {
			command = "cd " + shellQuote(dir) + " && " + command
		}
		return box.Verify(ctx, issue, worktree, command)
	}
}

// shellQuote quotes a word for sh.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
