// Package confined reads and writes the files of a folder an agent may have
// written without leaving the folder.
//
// An agent writes its worktree, and the folder its run's files are in. A
// link it puts there can name any file of this computer; code on this
// computer that reads "a file of the worktree" and follows the link reads
// that file instead, into a prompt, a check or a pull request, and code that
// writes or removes one changes this computer (design.md §5.8, 3.3e). What
// this computer does to a file such a folder holds goes through here: the
// path is opened under the folder as its root (os.Root), and one that leaves
// it, by `..` or through a link at any step, is refused.
package confined

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutside is the error of a path that leaves its folder.
var ErrOutside = errors.New("the path leaves its folder")

// ErrNoFile is the error of a path that is there and is no file: a folder,
// a pipe (which a read would wait on for ever), a device.
var ErrNoFile = errors.New("it is no file")

// Open opens the file name names under root for reading: name is a path
// from root, or one under it. A path that leaves root, through a link too,
// is an ErrOutside, and what is no file an ErrNoFile.
func Open(root, name string) (*os.File, error) {
	rel, err := under(root, name)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// Asked before it is opened: opening a pipe waits for its other end.
	info, err := r.Stat(rel)
	if err != nil {
		return nil, outside(root, name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", name, ErrNoFile)
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, outside(root, name, err)
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s: %w", name, ErrNoFile)
	}
	return f, nil
}

// ReadFile reads the file name names under root, as Open opens it.
func ReadFile(root, name string) ([]byte, error) {
	f, err := Open(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Lstat describes name under root. It follows no link at name itself, and
// none out of root on the way to it; what is not there is an fs.ErrNotExist.
func Lstat(root, name string) (fs.FileInfo, error) {
	rel, err := under(root, name)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	info, err := r.Lstat(rel)
	if err != nil {
		return nil, outside(root, name, err)
	}
	return info, nil
}

// Regular says whether name under root is a file of its own: there, and no
// link, folder or device. It follows no link at name itself, and none out
// of root on the way to it.
func Regular(root, name string) (bool, error) {
	info, err := Lstat(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

// WriteFile writes the file name names under root, which no link on the
// way to it, and none at it, leads out of.
func WriteFile(root, name string, data []byte, perm fs.FileMode) error {
	rel, err := under(root, name)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	return outside(root, name, r.WriteFile(rel, data, perm))
}

// MkdirAll makes the folder name names under root, and those on the way to
// it, where no link leads out of root.
func MkdirAll(root, name string, perm fs.FileMode) error {
	rel, err := under(root, name)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	return outside(root, name, r.MkdirAll(rel, perm))
}

// RemoveAll removes name under root and what it holds. A link is removed
// and not followed: nothing out of root is.
func RemoveAll(root, name string) error {
	rel, err := under(root, name)
	if err != nil {
		return err
	}
	if rel == "." {
		return fmt.Errorf("%w: %s is the folder itself", ErrOutside, name)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	return outside(root, name, r.RemoveAll(rel))
}

// under is name as a path from root: name itself when it is one, the rest
// of it when it is a path under root.
func under(root, name string) (string, error) {
	if !filepath.IsAbs(name) {
		return filepath.FromSlash(name), nil
	}
	rel, err := filepath.Rel(root, name)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s is not under %s", ErrOutside, name, root)
	}
	return rel, nil
}

// outside names the error of a read that os.Root refused for leaving root
// as an ErrOutside; any other error is itself.
func outside(root, name string, err error) error {
	if err != nil && strings.Contains(err.Error(), "path escapes from parent") {
		return fmt.Errorf("%w: %s, under %s, leads out of it (a link?)", ErrOutside, name, root)
	}
	return err
}
