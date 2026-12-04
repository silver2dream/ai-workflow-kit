package landing

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Whether a project has checks is read from its checkout, which an agent's
// code wrote: a workflows folder, or a workflow, that is a link out of the
// checkout is not read as the project's.
func TestExpectsChecks_ALinkOutOfTheCheckout(t *testing.T) {
	const workflow = "on: pull_request\njobs: {}\n"
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "ci.yml"), []byte(workflow), 0o644)

	own := t.TempDir()
	os.MkdirAll(filepath.Join(own, ".github", "workflows"), 0o755)
	os.WriteFile(filepath.Join(own, ".github", "workflows", "ci.yml"), []byte(workflow), 0o644)
	if !ExpectsChecks(own, "develop") {
		t.Fatal("a workflow of the checkout's own is not read")
	}

	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".github"), 0o755)
	linked := filepath.Join(dir, ".github", "workflows")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", linked, home).CombinedOutput(); err != nil {
			t.Skipf("no junction could be made: %v: %s", err, out)
		}
	} else if err := os.Symlink(home, linked); err != nil {
		t.Skipf("no link could be made: %v", err)
	}
	if ExpectsChecks(dir, "develop") {
		t.Fatal("a workflows folder that is a link out of the checkout was read")
	}

	file := t.TempDir()
	os.MkdirAll(filepath.Join(file, ".github", "workflows"), 0o755)
	if err := os.Symlink(filepath.Join(home, "ci.yml"), filepath.Join(file, ".github", "workflows", "ci.yml")); err == nil && ExpectsChecks(file, "develop") {
		t.Fatal("a workflow that is a link out of the checkout was read")
	}
}
