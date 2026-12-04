package worker

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// A change is what an agent wrote, and two things in it reach out of the
// worktree once this computer, or the next person who checks the branch
// out, touches them (design.md §5.8, 3.3e):
//
//   - a symbolic link that names a file outside the worktree: whatever reads
//     "a file of the project" through it reads that file;
//   - a git repository of the agent's own in the worktree, which `git add`
//     records as a submodule: git then runs in it, with its settings, which
//     name commands to run.
//
// Neither is handed in.

const (
	modeLink    = "120000"
	modeGitlink = "160000"
	modeNone    = "000000"
)

// winDrive is the start of a path of Windows with its drive.
var winDrive = regexp.MustCompile(`^[A-Za-z]:`)

// CheckLinks says what of the staged change of the worktree wtDir may not
// be handed in: each symbolic link it adds or changes that leads out of the
// worktree, and each git repository of its own that it adds. No violation
// and no error is a change that has neither.
func CheckLinks(ctx context.Context, wtDir string) ([]string, error) {
	raw, err := gitOutput(ctx, wtDir, "diff", "--cached", "--raw", "-z", "--no-renames", "--no-abbrev")
	if err != nil {
		return nil, err
	}
	var violations []string
	for _, e := range rawEntries(raw) {
		switch {
		case e.newMode == modeLink:
			target, err := gitOutput(ctx, wtDir, "cat-file", "blob", e.newHash)
			if err != nil {
				return nil, fmt.Errorf("the link %s could not be read: %w", e.path, err)
			}
			if LinkLeaves(e.path, target) {
				violations = append(violations, fmt.Sprintf("%s is a link to %s, which is outside the working folder", e.path, shown(target)))
			}
		case e.newMode == modeGitlink && e.oldMode != modeGitlink:
			violations = append(violations, fmt.Sprintf("%s is a git repository of its own (a folder with a .git in it), which would be added as a submodule", e.path))
		}
	}
	return violations, nil
}

// LinksFeedback is what the next attempt is told of the violations.
func LinksFeedback(violations []string) string {
	return "Your change was not handed in:\n\n- " + strings.Join(violations, "\n- ") +
		"\n\nA link may name a file of the project only, by a path from the link's own folder that stays in the working folder; and the working folder holds no git repository of its own (no `git init`, no `git clone` into it). Remove these, and make the change without them."
}

// rawEntry is one changed path of `git diff --raw -z`.
type rawEntry struct {
	oldMode, newMode, newHash, path string
}

// rawEntries reads what `git diff --raw -z --no-renames` printed:
// ":<old mode> <new mode> <old hash> <new hash> <status>", a NUL, the path,
// a NUL.
func rawEntries(raw string) []rawEntry {
	var entries []rawEntry
	fields := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(meta) < 5 || !strings.HasPrefix(fields[i], ":") {
			continue
		}
		entries = append(entries, rawEntry{oldMode: meta[0], newMode: meta[1], newHash: meta[3], path: fields[i+1]})
	}
	return entries
}

// LinkLeaves says whether a symbolic link at the path at of a worktree
// (with slashes) leads out of it by its target: a path of its own (from the
// root, or with a drive), or one from the link's folder that goes above the
// worktree. A target is read as both Windows and the others read it: either
// slash separates.
func LinkLeaves(at, target string) bool {
	target = strings.ReplaceAll(strings.TrimRight(target, "\r\n"), `\`, "/")
	if target == "" || strings.HasPrefix(target, "/") || winDrive.MatchString(target) || strings.ContainsRune(target, 0) {
		return true
	}
	end := path.Clean(path.Join(path.Dir(at), target))
	return end == ".." || strings.HasPrefix(end, "../")
}

// shown is a link's target for a person: one line, and not all of a long
// one.
func shown(target string) string {
	target = strings.Join(strings.Fields(target), " ")
	if len(target) > 120 {
		target = target[:120] + "..."
	}
	return "`" + target + "`"
}
