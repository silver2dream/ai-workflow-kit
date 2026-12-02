package container

import (
	"fmt"
	"path/filepath"
	"strings"
)

// DesktopMountDepth is the deepest folder Docker Desktop on Windows mounts
// into a container: one more folder down and every read of the mount is an
// I/O error in the container (measured with Docker Desktop 29.4.2 and its
// WSL2 backend on 2026-12-02: 16 folders below the drive mount, 17 do not,
// whatever the length of the path; a link from a shallow folder to a deep
// one does not get round it).
const DesktopMountDepth = 16

// MountDepth is how many folders below its drive or root a path is: C:\a\b
// is 2.
func MountDepth(path string) int {
	p := filepath.Clean(path)
	p = strings.TrimPrefix(p, filepath.VolumeName(p))
	return len(strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }))
}

// CheckMountDepth says why Docker Desktop on Windows cannot mount a path,
// or nil when it can. what names the path for a person.
func CheckMountDepth(what, path string) error {
	if depth := MountDepth(path); depth > DesktopMountDepth {
		return fmt.Errorf("%s (%s) is %d folders below its drive, and Docker Desktop on Windows mounts none more than %d down: move the project to a folder fewer levels down", what, path, depth, DesktopMountDepth)
	}
	return nil
}

// CheckProjectDepth says why Docker Desktop on Windows cannot mount the
// folders of a project's dispatches, or nil when it can: a worktree is two
// folders below the project (.worktrees/issue-N) and its .git one.
func CheckProjectDepth(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if depth := MountDepth(abs) + 2; depth > DesktopMountDepth {
		return fmt.Errorf("the project (%s) is %d folders below its drive, so its worktrees are %d, and Docker Desktop on Windows mounts no folder more than %d down: move the project to a folder at most %d below its drive", abs, depth-2, depth, DesktopMountDepth, DesktopMountDepth-2)
	}
	return nil
}
