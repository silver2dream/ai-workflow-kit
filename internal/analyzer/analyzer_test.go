package analyzer

import (
	"testing"
)

func TestExtractPRNumber(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"https://github.com/owner/repo/pull/123", 123},
		{"PR #456 is ready", 456},
		{"no pr here", 0},
		{"https://github.com/owner/repo/pull/789/files", 789},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ExtractPRNumber(tt.input)
			if got != tt.want {
				t.Errorf("ExtractPRNumber(%q) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestNewAnalyzer(t *testing.T) {
	a := New("", nil)

	if a.StateRoot != "." {
		t.Errorf("StateRoot = %q, want '.'", a.StateRoot)
	}

	if a.GHClient == nil {
		t.Error("GHClient should not be nil")
	}
}

func TestUpdateLoopCount(t *testing.T) {
	tmpDir := t.TempDir()
	a := New(tmpDir, nil)

	// First call should return 1
	count, err := a.updateLoopCount()
	if err != nil {
		t.Fatalf("updateLoopCount() error = %v", err)
	}
	if count != 1 {
		t.Errorf("first call count = %d, want 1", count)
	}

	// Second call should return 2
	count, err = a.updateLoopCount()
	if err != nil {
		t.Fatalf("updateLoopCount() error = %v", err)
	}
	if count != 2 {
		t.Errorf("second call count = %d, want 2", count)
	}
}
