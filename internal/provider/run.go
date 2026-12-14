package provider

import (
	"bytes"
	"context"
	"os/exec"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/util"
)

// stopWait is how long a program that was stopped has to let go of its
// output, once it and what it started were ended.
const stopWait = 3 * time.Second

// runProgram runs a model's CLI to its end and returns what it printed. When
// ctx ends first, the CLI is ended together with every process it started.
//
// On Windows the claude, codex and agy on the PATH are often a .cmd that
// starts node: ending the .cmd alone left node answering, holding the
// output, and the call went on past its stop. A meeting stopped at once by
// its owner then did not stop.
func runProgram(ctx context.Context, program, dir string, args []string, stdin []byte, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = stopWait
	err := util.RunWithChildren(cmd)
	return stdout.Bytes(), stderr.Bytes(), err
}
