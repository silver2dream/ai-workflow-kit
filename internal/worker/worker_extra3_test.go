package worker

import (
	"context"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// tailLines (backend_codex.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// writeSummary (backend_codex.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// readFailureReason (backend_codex.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// withOptionalTimeout (commit.go)
// ---------------------------------------------------------------------------

func TestWithOptionalTimeout_ZeroTimeout(t *testing.T) {
	ctx := context.Background()
	newCtx, cancel := withOptionalTimeout(ctx, 0)
	defer cancel()
	// Should return same context without deadline
	_, hasDeadline := newCtx.Deadline()
	if hasDeadline {
		t.Error("withOptionalTimeout(0) should not set a deadline")
	}
}

func TestWithOptionalTimeout_PositiveTimeout(t *testing.T) {
	ctx := context.Background()
	newCtx, cancel := withOptionalTimeout(ctx, 5*time.Second)
	defer cancel()
	// Should have a deadline
	_, hasDeadline := newCtx.Deadline()
	if !hasDeadline {
		t.Error("withOptionalTimeout(5s) should set a deadline")
	}
}

func TestWithOptionalTimeout_NegativeTimeout(t *testing.T) {
	ctx := context.Background()
	newCtx, cancel := withOptionalTimeout(ctx, -1*time.Second)
	defer cancel()
	// Negative timeout treated as 0 (no deadline)
	_, hasDeadline := newCtx.Deadline()
	if hasDeadline {
		t.Error("withOptionalTimeout(-1s) should not set a deadline")
	}
}

// ---------------------------------------------------------------------------
// NewCodexBackend / NewClaudeCodeBackend - constructor tests
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// SaveTicketFile / LoadTicketFile (ticket.go)
// ---------------------------------------------------------------------------

func TestLoadTicketFile_Missing(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadTicketFile(dir, 999)
	if err == nil {
		t.Error("LoadTicketFile for missing file should return error")
	}
}

// ---------------------------------------------------------------------------
// ParseVerificationCommands (ticket.go)
// ---------------------------------------------------------------------------

func TestParseVerificationCommands_Basic(t *testing.T) {
	content := `# Task

## Verification
- backend: ` + "`go test ./...`" + `
- frontend: ` + "`npm test`" + `
`
	cmds := ParseVerificationCommands(content)
	if len(cmds) == 0 {
		t.Error("ParseVerificationCommands should return at least one command")
	}
}

func TestParseVerificationCommands_EmptyContent(t *testing.T) {
	cmds := ParseVerificationCommands("")
	if len(cmds) != 0 {
		t.Errorf("ParseVerificationCommands('') should return empty slice, got %v", cmds)
	}
}

func TestParseVerificationCommands_NoVerificationSection(t *testing.T) {
	content := "# Task\n\n## Scope\n- Do something\n"
	cmds := ParseVerificationCommands(content)
	if len(cmds) != 0 {
		t.Errorf("ParseVerificationCommands with no verification section should return empty, got %v", cmds)
	}
}
