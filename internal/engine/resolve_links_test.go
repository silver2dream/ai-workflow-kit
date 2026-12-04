package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// linkedFolder makes name a link to the folder target: a junction on
// Windows, which any user can make, and a symbolic link elsewhere.
func linkedFolder(t *testing.T, target, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Skipf("no junction could be made: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no link could be made: %v", err)
	}
}

// A conflicted file the resolver made a link, or one under a folder it made
// a link, is not read on this computer: what the link names is neither put
// in the next prompt nor looked at for markers.
func TestConflictText_ALinkOutOfTheWorktree(t *testing.T) {
	wt, home := t.TempDir(), t.TempDir()
	const secret = "<<<<<<< a secret of this computer"
	os.WriteFile(filepath.Join(home, "secret.go"), []byte(secret), 0o644)
	os.MkdirAll(filepath.Join(wt, "pkg"), 0o755)
	os.WriteFile(filepath.Join(wt, "pkg", "a.go"), []byte("<<<<<<< ours\nx\n=======\ny\n>>>>>>> theirs\n"), 0o644)
	os.WriteFile(filepath.Join(wt, "clean.go"), []byte("package x\n"), 0o644)

	if got := conflictText(wt, "pkg/a.go"); !strings.HasPrefix(got, "<<<<<<< ours") {
		t.Fatalf("a conflicted file = %q", got)
	}
	if got := conflictText(wt, "gone.go"); got != "(the file is not in the worktree: one side deleted it)" {
		t.Fatalf("a deleted file = %q", got)
	}
	long := strings.Repeat("x", maxConflictChars+10)
	os.WriteFile(filepath.Join(wt, "long.go"), []byte(long), 0o644)
	if got := conflictText(wt, "long.go"); !strings.HasSuffix(got, "(the rest of the file is left out: read it)") || len(got) > maxConflictChars+100 {
		t.Fatalf("a long file: %d characters", len(got))
	}
	if got := conflictText(wt, "../"+filepath.Base(home)+"/secret.go"); strings.Contains(got, "secret of this computer") {
		t.Fatalf("a path out of the worktree was read: %q", got)
	}

	r := &resolution{laneTree: laneTree{wt: wt}}
	if got := r.markersLeft([]string{"pkg/a.go", "clean.go", "gone.go"}); !slices.Equal(got, []string{"pkg/a.go"}) {
		t.Fatalf("markers left = %v", got)
	}

	linkedFolder(t, home, filepath.Join(wt, "vendor"))
	if got := conflictText(wt, "vendor/secret.go"); got != "(it is not read: it is a link out of the worktree, or no file)" {
		t.Fatalf("through a link to a folder = %q", got)
	}
	if got := r.markersLeft([]string{"vendor/secret.go"}); len(got) != 0 {
		t.Fatalf("markers were looked for through a link: %v", got)
	}
	if got := conflictText(wt, "pkg"); got != "(it is not read: it is a link out of the worktree, or no file)" {
		t.Fatalf("a folder = %q", got)
	}
	if err := os.Symlink(filepath.Join(home, "secret.go"), filepath.Join(wt, "linked.go")); err == nil {
		if got := conflictText(wt, "linked.go"); strings.Contains(got, "secret") || !strings.Contains(got, "it is not read") {
			t.Fatalf("a link to a file = %q", got)
		}
	}
}
