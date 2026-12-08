package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// ---------------------------------------------------------------------------
// WriteFileAtomic
// ---------------------------------------------------------------------------

func TestWriteFileAtomic_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.json")

	if err := WriteFileAtomic(target, []byte(`{"ok":true}`), 0644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(got) != `{"ok":true}` {
		t.Errorf("content = %q, want %q", got, `{"ok":true}`)
	}
}

func TestWriteFileAtomic_OverwritesExistingFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.txt")

	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("new"), 0644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	got, _ := os.ReadFile(target)
	if string(got) != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
}

func TestWriteFileAtomic_CreatesNestedDirs(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a", "b", "c", "file.txt")

	if err := WriteFileAtomic(target, []byte("hello"), 0644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	if _, err := os.Stat(target); err != nil {
		t.Errorf("expected file to exist: %v", err)
	}
}

func TestWriteFileAtomic_NoLeftoverTmpFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "file.txt")

	if err := WriteFileAtomic(target, []byte("data"), 0644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	tmpPath := target + ".tmp"
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Errorf("leftover .tmp file should not exist after successful write")
	}
}

func TestWriteFileAtomic_NoLeftoverBakFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "file.txt")

	// Write twice to exercise the overwrite path (which creates a .bak during the operation)
	if err := WriteFileAtomic(target, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("v2"), 0644); err != nil {
		t.Fatal(err)
	}

	bakPath := target + ".bak"
	if _, err := os.Stat(bakPath); !os.IsNotExist(err) {
		t.Errorf("leftover .bak file should not exist after successful overwrite")
	}
}

// ---------------------------------------------------------------------------
// ReadFailCount / ResetFailCount
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReadConsecutiveFailures / ResetConsecutiveFailures
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// WriteResultAtomic – PR URL preservation
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// WriteResultAtomic – JSON round-trip
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// LoadResult / LoadTrace – malformed JSON
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// PID file operations
// ---------------------------------------------------------------------------

func TestReadPIDFile_MissingFile_ReturnsError(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadPIDFile(dir, 999)
	if err == nil {
		t.Fatal("expected error for missing PID file, got nil")
	}
}

// ---------------------------------------------------------------------------
// IsProcessRunning – invalid PID
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// BackendRegistry – concurrent registration and overwrite
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ClaudeCodeBackend – custom values and negative turns default
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// generateSessionID – format and uniqueness
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// parseBool – table-driven edge cases
// ---------------------------------------------------------------------------

func TestParseBool_TableDriven(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"true", true},
		{"True", true},
		{"TRUE", true},
		{"yes", true},
		{"Yes", true},
		{"YES", true},
		{"1", true},
		{"false", false},
		{"False", false},
		{"FALSE", false},
		{"no", false},
		{"No", false},
		{"NO", false},
		{"0", false},
		{"", false},
		{"  true  ", true}, // trimmed whitespace
		{"  false  ", false},
		{"2", false}, // only "1" is truthy, not other numbers
		{"on", false},
		{"off", false},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.input), func(t *testing.T) {
			got := parseBool(tt.input)
			if got != tt.expected {
				t.Errorf("parseBool(%q) = %v, want %v", tt.input, got, tt.expected)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// extractTicketValue – table-driven
// ---------------------------------------------------------------------------

func TestExtractTicketValue_TableDriven(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		key      string
		expected string
	}{
		{
			name:     "bold format",
			content:  "**Release**: true\n",
			key:      "Release",
			expected: "true",
		},
		{
			name:     "list format with dash",
			content:  "- Repo: backend\n",
			key:      "Repo",
			expected: "backend",
		},
		{
			name:     "list format with asterisk",
			content:  "* Severity: P1\n",
			key:      "Severity",
			expected: "P1",
		},
		{
			name:     "key not present returns empty",
			content:  "- Repo: backend\n",
			key:      "Release",
			expected: "",
		},
		{
			name:     "empty content returns empty",
			content:  "",
			key:      "Release",
			expected: "",
		},
		{
			name:     "trailing whitespace trimmed",
			content:  "- Repo: backend   \n",
			key:      "Repo",
			expected: "backend",
		},
		{
			name:     "mixed case key match is case insensitive for content",
			content:  "**Source**: audit:xyz\n",
			key:      "Source",
			expected: "audit:xyz",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractTicketValue(tt.content, tt.key)
			if got != tt.expected {
				t.Errorf("extractTicketValue(%q, %q) = %q, want %q", tt.content, tt.key, got, tt.expected)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// CleanupManager – LIFO order and double-cleanup idempotency
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ExecutionTrace.GetStartedAtTime – valid and empty
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// IssueResult JSON serialization – omitempty fields
// ---------------------------------------------------------------------------
