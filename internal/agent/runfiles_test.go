package agent

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/confined"
)

// folderLink makes name a link to the folder target: a junction on Windows,
// which any user can make, and a symbolic link elsewhere.
func folderLink(t *testing.T, target, name string) {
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

// A container writes the run's folder. A try's container that leaves a link
// where the next try's files go, to a folder of this computer, has this
// computer read no answer from it and write nothing into it.
func TestRunFiles_ALinkOutOfTheRunsFolder(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(home, "last-message.txt"), []byte("a secret of this computer"), 0o644)
	os.WriteFile(filepath.Join(home, "answer.json"), []byte("kept"), 0o644)

	first := runFiles{dir: filepath.Join(root, "try-1"), root: root}
	if err := first.make(); err != nil {
		t.Fatal(err)
	}
	if err := first.write("answer.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if data, err := first.read("answer.json"); err != nil || string(data) != "{}" {
		t.Fatalf("a try's own file = %q, %v", data, err)
	}

	folderLink(t, home, filepath.Join(root, "try-2"))
	second := runFiles{dir: filepath.Join(root, "try-2"), root: root}
	if err := second.make(); err != nil && !errors.Is(err, confined.ErrOutside) {
		t.Fatalf("the folder of a try, where a link is: %v", err)
	}
	if data, err := second.read("last-message.txt"); !errors.Is(err, confined.ErrOutside) || data != nil {
		t.Fatalf("an answer read through the link = %q, %v", data, err)
	}
	for _, name := range []string{"answer.json", "hook.js", "planted.txt"} {
		if err := second.write(name, []byte("overwritten")); !errors.Is(err, confined.ErrOutside) {
			t.Fatalf("%s written through the link: %v", name, err)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(home, "answer.json")); string(data) != "kept" {
		t.Fatalf("a file of this computer was written: %q", data)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 2 {
		t.Fatalf("the folder of this computer holds %d files", len(entries))
	}

	// A link where a file goes, in a try's own folder (symbolic links only).
	if err := os.Symlink(filepath.Join(home, "last-message.txt"), filepath.Join(first.dir, "last-message.txt")); err == nil {
		if data, err := first.read("last-message.txt"); !errors.Is(err, confined.ErrOutside) || data != nil {
			t.Fatalf("an answer that is a link = %q, %v", data, err)
		}
	}
	// What is kept of a container's files is opened under their folder too.
	if err := copyFile(root, filepath.Join(root, "try-2", "last-message.txt"), filepath.Join(t.TempDir(), "kept.txt")); !errors.Is(err, confined.ErrOutside) {
		t.Fatalf("a file kept through the link: %v", err)
	}

	// With no folder of the run's named, the try's own folder is the limit.
	alone := runFiles{dir: filepath.Join(t.TempDir(), "try-1")}
	if err := alone.make(); err != nil {
		t.Fatal(err)
	}
	if err := alone.write("answer.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
}
