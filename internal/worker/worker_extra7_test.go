package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// WriteFileAtomic (result.go) — additional coverage
// ---------------------------------------------------------------------------

func TestWriteFileAtomic_NewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "file.json")
	data := []byte(`{"key":"value"}`)

	if err := WriteFileAtomic(path, data, 0644); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("content = %q, want %q", got, data)
	}
}

func TestWriteFileAtomic_OverwriteExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.json")

	// Write initial content
	os.WriteFile(path, []byte("old content"), 0644)

	// Overwrite
	newData := []byte("new content")
	if err := WriteFileAtomic(path, newData, 0644); err != nil {
		t.Fatalf("WriteFileAtomic overwrite: %v", err)
	}

	got, _ := os.ReadFile(path)
	if string(got) != "new content" {
		t.Errorf("content = %q, want 'new content'", got)
	}

	// Ensure .bak file is cleaned up
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Error(".bak file should be removed after successful write")
	}
}

func TestWriteFileAtomic_EmptyData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.json")

	if err := WriteFileAtomic(path, []byte{}, 0644); err != nil {
		t.Fatalf("WriteFileAtomic empty: %v", err)
	}

	got, _ := os.ReadFile(path)
	if len(got) != 0 {
		t.Errorf("expected empty file, got %d bytes", len(got))
	}
}

// ---------------------------------------------------------------------------
// WriteResultAtomic (result.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ResetFailCount (result.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// GetStartedAtTime (result.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// BuildCommitMessage (commit.go)
// ---------------------------------------------------------------------------

func TestBuildCommitMessage_EmptyInput(t *testing.T) {
	got := BuildCommitMessage("")
	if got != "[chore] issue" {
		t.Errorf("BuildCommitMessage('') = %q, want '[chore] issue'", got)
	}
}

func TestBuildCommitMessage_WithPrefix(t *testing.T) {
	got := BuildCommitMessage("[feat] add new feature")
	if got != "[feat] add new feature" {
		t.Errorf("BuildCommitMessage('[feat] ...') = %q", got)
	}
}

func TestBuildCommitMessage_WithoutPrefix(t *testing.T) {
	got := BuildCommitMessage("implement the feature")
	if !strings.HasPrefix(got, "[chore]") {
		t.Errorf("BuildCommitMessage without prefix = %q, should start with [chore]", got)
	}
}

func TestBuildCommitMessage_SpecialChars(t *testing.T) {
	got := BuildCommitMessage("[fix] handle UTF-8 characters: émojis 🎉")
	// Special characters should be replaced with spaces or removed
	if strings.Contains(got, "🎉") {
		t.Errorf("BuildCommitMessage should remove emojis, got: %q", got)
	}
}

func TestBuildCommitMessage_OnlySpecialChars(t *testing.T) {
	got := BuildCommitMessage("[feat] !!!@@@###")
	// After normalizing special chars, subject should fall back to "issue"
	if got == "" {
		t.Error("BuildCommitMessage should not return empty string")
	}
}

// ---------------------------------------------------------------------------
// NewTraceRecorder uncovered path (trace.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReadConsecutiveFailures / ResetConsecutiveFailures (result.go)
// ---------------------------------------------------------------------------
