package jittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The changed files of a worktree go to the model that writes the tests. A
// changed file under a folder that is a link out of the worktree, or one
// that is itself such a link, is not read as the project's source.
func TestReadSourceFiles_ALinkOutOfTheWorktree(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(home, "keys.go"), []byte("package keys // a secret of this computer"), 0o644)
	os.WriteFile(filepath.Join(home, "Tests.csproj"), []byte(`<PackageReference Include="xunit" />`), 0o644)
	os.MkdirAll(filepath.Join(dir, "pkg"), 0o755)
	os.WriteFile(filepath.Join(dir, "pkg", "handler.go"), []byte("package pkg\nfunc Handle() {}"), 0o644)

	linked := filepath.Join(dir, "vendor")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", linked, home).CombinedOutput(); err != nil {
			t.Skipf("no junction could be made: %v: %s", err, out)
		}
	} else if err := os.Symlink(home, linked); err != nil {
		t.Skipf("no link could be made: %v", err)
	}
	diff := "+++ b/pkg/handler.go\n+func Handle() {}\n+++ b/vendor/keys.go\n+package keys\n+++ b/../" + filepath.Base(home) + "/keys.go\n+package keys\n"
	if err := os.Symlink(filepath.Join(home, "keys.go"), filepath.Join(dir, "pkg", "linked.go")); err == nil {
		diff += "+++ b/pkg/linked.go\n+package keys\n"
	}
	sources := ReadSourceFiles(dir, diff)
	if _, ok := sources["pkg/handler.go"]; !ok {
		t.Fatalf("the worktree's own file is not read: %v", sources)
	}
	for name, text := range sources {
		if strings.Contains(text, "a secret of this computer") {
			t.Errorf("%s was read through a link out of the worktree", name)
		}
	}
	if len(sources) != 1 {
		t.Errorf("the sources read: %d, want the worktree's one", len(sources))
	}
	// A test project found through a link is not the worktree's.
	for _, found := range findDotnetTestProjects(dir) {
		if strings.HasPrefix(found, "vendor") {
			t.Errorf("a test project out of the worktree was found: %s", found)
		}
	}
}
