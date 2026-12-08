package worker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stagedRepo is a repository with a commit, and a change staged on it: files
// written, and files deleted.
func stagedRepo(t *testing.T, write map[string]string, remove ...string) string {
	t.Helper()
	dir := commitsRepo(t, map[string]string{"rally/old.go": "package rally\n", "docs/a.md": "a\n"})
	for name, text := range write {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range remove {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("git", "add", "-A")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	return dir
}

// A staged change is held to its ticket's paths: each file it touches,
// deleted ones too, without case.
func TestCheckScope(t *testing.T) {
	ctx := context.Background()
	paths := []string{"rally/**", "docs/A.md"}
	inside := stagedRepo(t, map[string]string{"rally/score.go": "package rally\n", "Rally/sub/x.go": "package sub\n", "docs/a.md": "b\n"})
	if err := CheckScope(ctx, inside, paths); err != nil {
		t.Errorf("a change within its paths: %v", err)
	}

	outside := stagedRepo(t, map[string]string{"rally/score.go": "package rally\n", "go.mod": "module x\n"}, "docs/a.md")
	err := CheckScope(ctx, outside, []string{"rally/**"})
	var scope *ScopeError
	if !errors.As(err, &scope) || strings.Join(scope.Outside, ",") != "docs/a.md,go.mod" {
		t.Fatalf("outside: %+v (%v)", scope, err)
	}
	if !strings.Contains(err.Error(), "docs/a.md, go.mod") || !strings.Contains(err.Error(), "the ticket's paths: rally/**") {
		t.Errorf("said: %v", err)
	}

	// A directory that is no repository: git cannot show the change, and
	// that is no refusal.
	if err := CheckScope(ctx, t.TempDir(), paths); err == nil || errors.As(err, &scope) {
		t.Errorf("no repository: %v", err)
	}
}

// A ticket without paths, or of a submodule, is not held to them.
func TestHoldToScope(t *testing.T) {
	ctx := context.Background()
	outside := stagedRepo(t, map[string]string{"go.mod": "module x\n"})
	var scope *ScopeError
	if err := holdToScope(ctx, outside, "directory", []string{"rally/**"}); !errors.As(err, &scope) {
		t.Errorf("a directory repo: %v", err)
	}
	if err := holdToScope(ctx, outside, "root", []string{"rally/**"}); !errors.As(err, &scope) {
		t.Errorf("the root repo: %v", err)
	}
	if err := holdToScope(ctx, outside, "submodule", []string{"rally/**"}); err != nil {
		t.Errorf("a submodule: %v", err)
	}
	if err := holdToScope(ctx, outside, "root", nil); err != nil {
		t.Errorf("no paths: %v", err)
	}
}
