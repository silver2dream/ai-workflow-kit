package ghutil

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// RetryConfig holds retry parameters for gh CLI calls.
type RetryConfig struct {
	MaxAttempts int           // default 3
	BaseDelay   time.Duration // default 2s
	MaxDelay    time.Duration // default 30s
}

// DefaultRetryConfig returns sensible defaults.
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxAttempts: 3,
		BaseDelay:   2 * time.Second,
		MaxDelay:    30 * time.Second,
	}
}

// IsRetryable checks if a gh CLI error is worth retrying.
// It returns false for auth/validation errors and true for transient failures
// such as rate limits, network issues, and server errors.
func IsRetryable(output string, exitCode int) bool {
	// Never retry auth or validation errors
	nonRetryable := []string{
		"authentication", "auth", "login",
		"not found", "404",
		"could not resolve to", // GraphQL's "not found": no such issue, PR or repository
		"422", "validation failed",
		"already exists",
		"your own pull request", // no approval or request for changes from a pull request's author
	}
	lower := strings.ToLower(output)
	for _, s := range nonRetryable {
		if strings.Contains(lower, s) {
			return false
		}
	}

	// Retry on rate limit, network, server errors
	retryable := []string{
		"rate limit", "rate_limit", "403",
		"500", "502", "503", "504",
		"timeout", "timed out",
		"connection refused", "connection reset",
		"no such host", "network",
		"eagain", "temporary failure",
	}
	for _, s := range retryable {
		if strings.Contains(lower, s) {
			return true
		}
	}

	// Also retry generic non-zero exit (could be transient)
	return exitCode != 0
}

// RunWithRetry executes a command with exponential backoff retry.
// A command that succeeds gives what it wrote to standard output: what it
// says on standard error is not its answer (gh 2.106 adds a "hint:" there to
// `gh pr view`, which made the answers read as something else). One that
// fails gives both, its standard error after its output, for the error.
// Non-retryable errors are returned immediately without further attempts.
func RunWithRetry(ctx context.Context, cfg RetryConfig, name string, args ...string) ([]byte, error) {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 1
	}
	// What a gh call would write to GitHub is scanned first, and a call that
	// would put a credential there is not made, nor retried. In a run of the
	// engine the personal data of its texts is masked, and the call is made
	// with what is left (guard.GHSend).
	if isGH(name) {
		// The time a caller gives a gh call is for the call: what reading
		// its texts takes is not taken from it.
		left, timed := time.Duration(0), false
		if deadline, ok := ctx.Deadline(); ok {
			left, timed = time.Until(deadline), true
		}
		send, done, err := guard.GHSend(ctx, args)
		if err != nil {
			return nil, err
		}
		defer done()
		args = send
		if timed {
			renewed, cancel := guard.Renewed(ctx, left)
			defer cancel()
			ctx = renewed
		}
	}

	var lastErr error
	var lastOutput []byte

	for attempt := 1; attempt <= cfg.MaxAttempts; attempt++ {
		cmd := exec.CommandContext(ctx, name, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if err == nil {
			return stdout.Bytes(), nil
		}
		output := append(stdout.Bytes(), stderr.Bytes()...)

		lastErr = err
		lastOutput = output

		// Check if retryable
		exitCode := 1
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}

		if !IsRetryable(string(output), exitCode) {
			return output, err
		}

		if attempt < cfg.MaxAttempts {
			delay := time.Duration(float64(cfg.BaseDelay) * math.Pow(2, float64(attempt-1)))
			if delay > cfg.MaxDelay {
				delay = cfg.MaxDelay
			}
			fmt.Fprintf(os.Stderr, "[ghutil] gh command failed (attempt %d/%d), retrying in %v: %s\n",
				attempt, cfg.MaxAttempts, delay, strings.TrimSpace(string(output)))

			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return lastOutput, ctx.Err()
			}
		}
	}

	return lastOutput, fmt.Errorf("gh command failed after %d attempts: %w", cfg.MaxAttempts, lastErr)
}

// isGH says whether a program is the gh CLI, by name or path. A backslash
// separates on every platform: a name that might be gh is checked.
func isGH(name string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/")))
	return base == "gh" || base == "gh.exe"
}
