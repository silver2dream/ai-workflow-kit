package confined

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// tree is a folder an agent wrote, beside a folder of this computer it was
// not given, with a file in each.
func tree(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root, outside = filepath.Join(base, "tree"), filepath.Join(base, "home")
	for path, text := range map[string]string{
		filepath.Join(root, "a.txt"):         "in the tree",
		filepath.Join(root, "sub", "b.txt"):  "deeper in the tree",
		filepath.Join(outside, "secret.txt"): "a secret of this computer",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, outside
}

// link makes a symbolic link, or skips the test where this computer lets
// this user make none (Windows without developer mode).
func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("this computer makes no symbolic link here: %v", err)
	}
}

func TestReadFile(t *testing.T) {
	root, _ := tree(t)
	for _, name := range []string{"a.txt", filepath.Join(root, "a.txt")} {
		data, err := ReadFile(root, name)
		if err != nil || string(data) != "in the tree" {
			t.Fatalf("ReadFile(%q) = %q, %v", name, data, err)
		}
	}
	// A path of git's, with its slashes, is a path from the folder.
	if data, err := ReadFile(root, "sub/b.txt"); err != nil || string(data) != "deeper in the tree" {
		t.Fatalf("a path with slashes = %q, %v", data, err)
	}
	if _, err := ReadFile(root, "none.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a file that is not there: %v", err)
	}
	if _, err := ReadFile(filepath.Join(root, "none"), "a.txt"); err == nil {
		t.Fatal("a folder that is not there was read")
	}
}

// A path that leaves the folder by its own spelling is refused before
// anything is opened.
func TestReadFile_APathOutOfTheFolder(t *testing.T) {
	root, outside := tree(t)
	for _, name := range []string{
		filepath.Join("..", "home", "secret.txt"),
		"../home/secret.txt",
		filepath.Join("sub", "..", "..", "home", "secret.txt"),
		filepath.Join(outside, "secret.txt"),
		filepath.Dir(root),
	} {
		data, err := ReadFile(root, name)
		if !errors.Is(err, ErrOutside) || data != nil {
			t.Errorf("ReadFile(%q) = %q, %v: want ErrOutside", name, data, err)
		}
	}
	// A path of its own that is not under the folder is refused by its
	// spelling, before anything of the folder is opened.
	if _, err := ReadFile(filepath.Join(root, "none"), filepath.Join(outside, "secret.txt")); !errors.Is(err, ErrOutside) || !strings.Contains(err.Error(), "is not under") {
		t.Errorf("a path out of a folder that is not there: %v", err)
	}
	// A path that goes up and comes back stays in the folder.
	if data, err := ReadFile(root, filepath.Join("sub", "..", "a.txt")); err != nil || string(data) != "in the tree" {
		t.Fatalf("up and back = %q, %v", data, err)
	}
}

// A link an agent left in the folder, to a file or a folder of this
// computer, relative or absolute, is not followed out: at the file, and at
// any folder on the way to it.
func TestReadFile_ALinkOutOfTheFolder(t *testing.T) {
	root, outside := tree(t)
	link(t, filepath.Join(outside, "secret.txt"), filepath.Join(root, "absolute.txt"))
	link(t, filepath.Join("..", "home", "secret.txt"), filepath.Join(root, "relative.txt"))
	link(t, outside, filepath.Join(root, "folder"))
	link(t, filepath.Join("..", "..", "home"), filepath.Join(root, "sub", "up"))
	link(t, "relative.txt", filepath.Join(root, "twice.txt"))
	for _, name := range []string{
		"absolute.txt", "relative.txt", "twice.txt",
		filepath.Join("folder", "secret.txt"),
		filepath.Join("sub", "up", "secret.txt"),
		filepath.Join(root, "folder", "secret.txt"),
	} {
		data, err := ReadFile(root, name)
		if !errors.Is(err, ErrOutside) || data != nil {
			t.Errorf("ReadFile(%q) = %q, %v: want ErrOutside", name, data, err)
		}
	}
	// A link that stays in the folder is the project's own, and is read.
	link(t, filepath.Join("sub", "b.txt"), filepath.Join(root, "inside.txt"))
	link(t, "sub", filepath.Join(root, "also"))
	for _, name := range []string{"inside.txt", filepath.Join("also", "b.txt")} {
		if data, err := ReadFile(root, name); err != nil || string(data) != "deeper in the tree" {
			t.Errorf("a link in the folder, %s = %q, %v", name, data, err)
		}
	}
}

// A junction of Windows is a link to a folder that any user can make.
func TestReadFile_AJunctionOutOfTheFolder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are Windows'")
	}
	root, outside := tree(t)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "junction"), outside).CombinedOutput(); err != nil {
		t.Skipf("no junction could be made: %v: %s", err, out)
	}
	if data, err := os.ReadFile(filepath.Join(root, "junction", "secret.txt")); err != nil || len(data) == 0 {
		t.Fatalf("the junction does not lead out, so the test tests nothing: %v", err)
	}
	if data, err := ReadFile(root, filepath.Join("junction", "secret.txt")); !errors.Is(err, ErrOutside) || data != nil {
		t.Fatalf("through a junction = %q, %v: want ErrOutside", data, err)
	}
}

func TestRegular(t *testing.T) {
	root, outside := tree(t)
	for name, want := range map[string]bool{
		"a.txt":                       true,
		"sub/b.txt":                   true,
		filepath.Join(root, "a.txt"):  true,
		"none.txt":                    false,
		"sub":                         false,
		filepath.Join("none", "a.go"): false,
	} {
		got, err := Regular(root, name)
		if err != nil || got != want {
			t.Errorf("Regular(%q) = %v, %v, want %v", name, got, err, want)
		}
	}
	if _, err := Regular(root, filepath.Join(outside, "secret.txt")); !errors.Is(err, ErrOutside) {
		t.Fatalf("a path out of the folder: %v", err)
	}
	if _, err := Regular(root, filepath.Join("..", "home", "secret.txt")); !errors.Is(err, ErrOutside) {
		t.Fatalf("a path that goes up out of the folder: %v", err)
	}

	// A junction of Windows is no file of its own either.
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "junction"), outside).CombinedOutput(); err == nil {
			if got, err := Regular(root, "junction"); err != nil || got {
				t.Errorf("Regular of a junction = %v, %v", got, err)
			}
		} else {
			t.Logf("no junction could be made: %v: %s", err, out)
		}
	}

	// A link is no file of its own, wherever it leads; and a file reached
	// through a link out of the folder is not asked about.
	link(t, filepath.Join(outside, "secret.txt"), filepath.Join(root, "out.txt"))
	link(t, "a.txt", filepath.Join(root, "in.txt"))
	link(t, outside, filepath.Join(root, "folder"))
	for _, name := range []string{"out.txt", "in.txt"} {
		if got, err := Regular(root, name); err != nil || got {
			t.Errorf("Regular(%q), a link = %v, %v", name, got, err)
		}
	}
	if got, err := Regular(root, filepath.Join("folder", "secret.txt")); !errors.Is(err, ErrOutside) || got {
		t.Fatalf("through a link out of the folder = %v, %v: want ErrOutside", got, err)
	}
}

// What is there and is no file is not read: a folder, and a pipe, which a
// read would wait on for ever.
func TestOpen_NoFile(t *testing.T) {
	root, _ := tree(t)
	if _, err := ReadFile(root, "sub"); !errors.Is(err, ErrNoFile) {
		t.Fatalf("a folder: %v", err)
	}
	f, err := Open(root, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if runtime.GOOS == "windows" {
		return
	}
	pipe := filepath.Join(root, "pipe")
	if out, err := exec.Command("mkfifo", pipe).CombinedOutput(); err != nil {
		t.Skipf("no pipe could be made: %v: %s", err, out)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadFile(root, "pipe")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNoFile) {
			t.Fatalf("a pipe: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read of a pipe waits")
	}
}

// What this computer writes, makes and removes in the folder stays in it.
func TestWriteMkdirRemove(t *testing.T) {
	root, outside := tree(t)
	if err := MkdirAll(root, filepath.Join(root, "new", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(root, root, 0o755); err != nil {
		t.Fatalf("the folder itself: %v", err)
	}
	if err := WriteFile(root, filepath.Join("new", "deeper", "c.txt"), []byte("written"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "new", "deeper", "c.txt")); err != nil || string(data) != "written" {
		t.Fatalf("what was written = %q, %v", data, err)
	}
	if err := RemoveAll(root, "new"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatalf("the folder was not removed: %v", err)
	}
	if err := RemoveAll(root, "none"); err != nil {
		t.Fatalf("what is not there: %v", err)
	}
	for name, do := range map[string]func(name string) error{
		"write":  func(name string) error { return WriteFile(root, name, []byte("x"), 0o644) },
		"mkdir":  func(name string) error { return MkdirAll(root, name, 0o755) },
		"remove": func(name string) error { return RemoveAll(root, name) },
	} {
		for _, path := range []string{filepath.Join("..", "home", "x"), filepath.Join(outside, "x"), filepath.Join(outside, "secret.txt")} {
			if err := do(path); !errors.Is(err, ErrOutside) {
				t.Errorf("%s %s: %v, want ErrOutside", name, path, err)
			}
		}
	}
	if err := RemoveAll(root, root); !errors.Is(err, ErrOutside) {
		t.Fatalf("removing the folder itself: %v", err)
	}
	secret := filepath.Join(outside, "secret.txt")
	if data, err := os.ReadFile(secret); err != nil || string(data) != "a secret of this computer" {
		t.Fatalf("the file out of the folder = %q, %v", data, err)
	}

	// Through a link an agent left: nothing out of the folder is written,
	// made or removed, and removing the link removes the link.
	link(t, outside, filepath.Join(root, "folder"))
	link(t, secret, filepath.Join(root, "file.txt"))
	if err := WriteFile(root, filepath.Join("folder", "planted.txt"), []byte("x"), 0o644); !errors.Is(err, ErrOutside) {
		t.Errorf("a write through a link to a folder: %v", err)
	}
	if err := WriteFile(root, "file.txt", []byte("overwritten"), 0o644); !errors.Is(err, ErrOutside) {
		t.Errorf("a write through a link to a file: %v", err)
	}
	if err := MkdirAll(root, filepath.Join("folder", "made"), 0o755); !errors.Is(err, ErrOutside) {
		t.Errorf("a folder made through a link: %v", err)
	}
	if err := RemoveAll(root, filepath.Join("folder", "secret.txt")); !errors.Is(err, ErrOutside) {
		t.Errorf("a removal through a link: %v", err)
	}
	if err := RemoveAll(root, "folder"); err != nil {
		t.Errorf("removing a link: %v", err)
	}
	if data, err := os.ReadFile(secret); err != nil || string(data) != "a secret of this computer" {
		t.Fatalf("the file out of the folder = %q, %v", data, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Fatalf("the folder out of the tree holds %d entries", len(entries))
	}
}
