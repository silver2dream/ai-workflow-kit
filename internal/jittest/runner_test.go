package jittest

import (
	"testing"
)

func TestIsCompileError(t *testing.T) {
	tests := []struct {
		output string
		want   bool
	}{
		{"Build failed: syntax error", true},
		{"cannot find package foo", true},
		{"SyntaxError: unexpected token", true},
		{"TS2304: Cannot find name 'foo'", true},
		{"FAIL: TestFoo", false},
		{"ok  pkg/foo  0.5s", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.output, func(t *testing.T) {
			if got := isCompileError(tt.output); got != tt.want {
				t.Errorf("isCompileError(%q) = %v, want %v", tt.output, got, tt.want)
			}
		})
	}
}
