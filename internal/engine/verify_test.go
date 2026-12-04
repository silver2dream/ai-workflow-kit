package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// On this computer the implementer's setup and checks run as the Worker's
// do: bash -c in the repo's folder of the worktree, what they print kept
// whole, stopped at the time limit with what they started.
func TestHostVerify(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not on the PATH")
	}
	worktree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(worktree, "services", "back end"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "services", "back end", "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := hostVerify(t.Context(), 7, worktree, "services/back end", "ls; echo to-err >&2")
	if err != nil || !strings.Contains(out, "go.mod") || !strings.Contains(out, "to-err") {
		t.Fatalf("in the repo's folder: %q, %v", out, err)
	}
	if out, err := hostVerify(t.Context(), 7, worktree, ".", "ls"); err != nil || !strings.Contains(out, "services") {
		t.Fatalf("at the root: %q, %v", out, err)
	}
	if out, err := hostVerify(t.Context(), 7, worktree, ".", "echo FAIL: TestScore; exit 3"); err == nil || !strings.Contains(out, "FAIL: TestScore") {
		t.Fatalf("a check that fails: %q, %v", out, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = hostVerify(ctx, 7, worktree, ".", "sleep 30")
	if err == nil || !strings.Contains(err.Error(), "timeout after") || !strings.Contains(err.Error(), "timeouts.verify_minutes") {
		t.Fatalf("a check out of time: %v", err)
	}
	// Stopped with what it started: not waited on until the output it holds
	// open is let go (cmd.WaitDelay, 5 seconds).
	if took := time.Since(started); took > 4*time.Second {
		t.Fatalf("a check out of time was waited on for %s", took)
	}
}
