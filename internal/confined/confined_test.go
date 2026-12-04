package confined

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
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
