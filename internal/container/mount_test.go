package container

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMountDepth(t *testing.T) {
	cases := map[string]int{
		"/": 0, "/a": 1, "/a/b/": 2, "/a//b/./c": 3, "/a/b/../c": 2,
	}
	if runtime.GOOS == "windows" {
		cases[`C:\`] = 0
		cases[`C:\Users\me\p`] = 3
		cases[`D:\projects\ai-workflow-kit\.worktrees\issue-50`] = 4
		cases[`C:/Users/me/p/`] = 3
	}
	for path, want := range cases {
		if got := MountDepth(path); got != want {
			t.Errorf("MountDepth(%q) = %d, want %d", path, got, want)
		}
	}
}

// 16 folders down mounts, 17 does not; a project mounts when its worktrees,
// two further down, do.
func TestCheckMountDepth(t *testing.T) {
	deep := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = "d"
		}
		return string(filepath.Separator) + filepath.Join(parts...)
	}
	if err := CheckMountDepth("the worktree", deep(16)); err != nil {
		t.Fatal(err)
	}
	err := CheckMountDepth("the worktree", deep(17))
	if err == nil || !strings.Contains(err.Error(), "the worktree") || !strings.Contains(err.Error(), "17 folders") || !strings.Contains(err.Error(), "move the project") {
		t.Fatalf("17 down: %v", err)
	}
	if err := CheckProjectDepth(deep(14)); err != nil {
		t.Fatal(err)
	}
	if err := CheckProjectDepth(deep(15)); err == nil || !strings.Contains(err.Error(), "at most 14") {
		t.Fatalf("a project 15 down: %v", err)
	}
}
