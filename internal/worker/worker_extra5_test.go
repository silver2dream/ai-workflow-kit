package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// findProtectedChanges (security.go) — additional cases
// ---------------------------------------------------------------------------

func TestFindProtectedChanges_NoViolations(t *testing.T) {
	files := []string{"main.go", "README.md", "internal/pkg/foo.go"}
	violations := findProtectedChanges(files, "")
	if len(violations) != 0 {
		t.Errorf("findProtectedChanges(normal files) = %v, want empty", violations)
	}
}

func TestFindProtectedChanges_CommandsPath(t *testing.T) {
	files := []string{".claude/hooks/run.sh"}
	violations := findProtectedChanges(files, "")
	if len(violations) != 1 {
		t.Errorf("findProtectedChanges(.claude/hooks/) = %d violations, want 1", len(violations))
	}
}

func TestFindProtectedChanges_WithViolation(t *testing.T) {
	files := []string{".claude/skills/setup.sh", "main.go"}
	violations := findProtectedChanges(files, "")
	if len(violations) != 1 {
		t.Errorf("findProtectedChanges(protected file) = %d violations, want 1", len(violations))
	}
	if violations[0] != ".claude/skills/setup.sh" {
		t.Errorf("violation = %q, want .claude/skills/setup.sh", violations[0])
	}
}

// ---------------------------------------------------------------------------
// normalizePath (security.go) — additional cases
// ---------------------------------------------------------------------------

func TestNormalizePath_BackslashToSlash(t *testing.T) {
	result := normalizePath(".ai\\scripts\\setup.sh")
	if strings.Contains(result, "\\") {
		t.Errorf("normalizePath should convert backslash to slash, got: %q", result)
	}
}

// ---------------------------------------------------------------------------
// splitLines (security.go) — additional cases
// ---------------------------------------------------------------------------

func TestSplitLines_SkipsEmpty(t *testing.T) {
	lines := splitLines("line1\n\nline2\n   \nline3\n")
	if len(lines) != 3 {
		t.Errorf("splitLines (with empty) = %d lines, want 3", len(lines))
	}
}

// ---------------------------------------------------------------------------
// BackendRegistry (registry.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// AttemptGuard (attempt.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// result.go — WriteFileAtomic additional test
// ---------------------------------------------------------------------------

func TestWriteFileAtomic_CreatesDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subdir", "nested", "test.txt")

	if err := WriteFileAtomic(path, []byte("nested"), 0644); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("file should exist after atomic write: %v", err)
	}
}

// ---------------------------------------------------------------------------
// NewTraceRecorder (trace.go)
// ---------------------------------------------------------------------------
