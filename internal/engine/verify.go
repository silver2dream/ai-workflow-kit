package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
	"github.com/silver2dream/ai-workflow-kit/internal/util"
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

// dropCache removes the volumes of a lane that ended (container mode): what
// its verify container and agents kept of the toolchains, and its worktree's
// volume where it had one, are no one's now.
func (e *Engine) dropCache(issue int) {
	if e.sandbox == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := e.sandbox.DropCache(ctx, issue); err != nil {
		e.logf("#%d: its volumes were not all removed (the next run's sweep removes them): %v", issue, err)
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

// hostVerify runs a command of the implementer's verification, or the
// repo's setup, on this computer as the Worker runs them: bash -c in the
// repo's folder of the worktree, stopped with what it started when ctx
// ends. What it printed, out and err together, is said with its end.
func hostVerify(ctx context.Context, _ int, worktree, dir, command string) (string, error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir = filepath.Join(worktree, filepath.FromSlash(dir))
	// A process that escapes being stopped with the command and holds the
	// output open is not waited for longer than this.
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	started := time.Now()
	err := util.RunWithChildren(cmd)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("timeout after %v, the limit of one build, test or setup command (timeouts.verify_minutes in %s)", time.Since(started).Round(time.Second), layout.ConfigFile)
	}
	return out.String(), err
}

// shellQuote quotes a word for sh.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
