package worker

import (
	"testing"
)

func TestIssueInfo_HasLabel(t *testing.T) {
	info := &IssueInfo{
		Labels: []string{"bug", "in-progress", "P0"},
	}

	if !info.HasLabel("bug") {
		t.Error("HasLabel should return true for 'bug'")
	}
	if !info.HasLabel("BUG") { // Case insensitive
		t.Error("HasLabel should be case insensitive")
	}
	if !info.HasLabel("in-progress") {
		t.Error("HasLabel should return true for 'in-progress'")
	}
	if info.HasLabel("feature") {
		t.Error("HasLabel should return false for 'feature'")
	}
}

func TestIssueInfo_IsOpen(t *testing.T) {
	tests := []struct {
		state    string
		expected bool
	}{
		{"OPEN", true},
		{"open", true},
		{"Open", true},
		{"CLOSED", false},
		{"closed", false},
		{"", false},
	}

	for _, tt := range tests {
		info := &IssueInfo{State: tt.state}
		if info.IsOpen() != tt.expected {
			t.Errorf("IsOpen() for state %q = %v, want %v", tt.state, info.IsOpen(), tt.expected)
		}
	}
}
