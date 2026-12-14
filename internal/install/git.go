package install

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// SetUpCommitMessage is the message of the commit that puts AWK's files into
// a project's repository.
const SetUpCommitMessage = "[chore] set up AWK"

// GitSetup is what SetUpGit did.
type GitSetup struct {
	// Initialized says the folder was made a git repository.
	Initialized bool `json:"initialized"`
	// Committed are the files of AWK's that went into the commit, and Commit
	// is that commit; both empty when everything was committed already.
	Committed []string `json:"committed,omitempty"`
	Commit    string   `json:"commit,omitempty"`
	// Created is the integration branch, when it was made here.
	Created string `json:"created,omitempty"`
	// Switched is the integration branch, when the working tree was moved to
	// it from the release branch; Stayed says why it was not, when it could
	// not be.
	Switched string `json:"switched,omitempty"`
	Stayed   string `json:"stayed,omitempty"`
}

// ErrGitIdentity is why a commit could not be made: git does not know who
// makes it.
var ErrGitIdentity = errors.New("git does not know who you are: set it once with git config --global user.name \"Your Name\" and git config --global user.email you@example.com")

// SetUpGit makes the folder at dir a repository a run can work from: a git
// repository whose branches are the configuration's, with AWK's files
// (paths, from the folder's root) committed. It can be done again: what is
// done already is left as it is, and nothing else is touched, a person's own
// changes least of all.
//
//   - A folder that is no repository is made one; its first branch is the
//     release branch. A folder inside another repository is refused: a
//     project is the root of its repository.
//   - The commit is made only on the release or the integration branch, or
//     in a repository with no commit yet, and holds AWK's files only (git
//     commit --only); the ones git ignores, and the ones that are not there,
//     are left out.
//   - The integration branch is made when there is none: from origin's, when
//     origin has one, and from the release branch otherwise.
//   - A working tree on the release branch is moved to the integration
//     branch: what the settings page changes reaches the working tree on that
//     branch only, and a meeting reads the working tree. It stays where it is,
//     and Stayed says why, when the integration branch lacks a commit of the
//     release branch (AWK's own, when the branch came from origin's): the
//     files would go from the folder. And so when git refuses the switch,
//     over a change of the person's it would overwrite.
func SetUpGit(dir string, branches Branches, paths []string) (*GitSetup, error) {
	branches = branches.orDefault()
	// A branch's name goes to git as an argument of its own: one git would
	// read as an option (a configuration edited by hand) is refused here.
	for _, b := range []string{branches.Release, branches.Integration} {
		if err := CheckBranch(b); err != nil {
			return nil, err
		}
	}
	done := &GitSetup{}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	git := func(args ...string) (string, error) {
		// The folder is where git runs, not one of its arguments.
		cmd := exec.Command("git", args...)
		cmd.Dir = abs
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		if err := cmd.Run(); err != nil {
			said := strings.TrimSpace(errOut.String())
			if said == "" {
				said = err.Error()
			}
			return strings.TrimSpace(out.String()), fmt.Errorf("git %s: %s", strings.Join(args, " "), said)
		}
		return strings.TrimSpace(out.String()), nil
	}
	ok := func(args ...string) bool {
		_, err := git(args...)
		return err == nil
	}

	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New("git is not installed on this computer")
	}
	top, err := git("rev-parse", "--show-toplevel")
	switch {
	case err != nil:
		if _, err := git("init", "--quiet", "--initial-branch="+branches.Release); err != nil {
			return nil, err
		}
		done.Initialized = true
	case !SamePath(top, abs):
		return nil, fmt.Errorf("%s is inside another git repository (%s): a project is the root of its own repository", abs, filepath.FromSlash(top))
	}

	head, err := git("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil, errors.New("the repository is not on a branch (a detached HEAD): check out the release or the integration branch first")
	}
	hasCommit := ok("rev-parse", "--verify", "--quiet", "HEAD")
	switch {
	case !hasCommit && head != branches.Release && head != branches.Integration:
		// A repository with no commit names its branch only: it is the
		// release branch from the first commit on.
		if _, err := git("symbolic-ref", "HEAD", "refs/heads/"+branches.Release); err != nil {
			return nil, err
		}
	case hasCommit && head != branches.Release && head != branches.Integration:
		return nil, fmt.Errorf("the repository is on %s: AWK's files are committed on %s or %s, so check one of them out first", head, branches.Release, branches.Integration)
	}

	// What is there of AWK's files, and not ignored: git add refuses a path
	// the project's .gitignore names (a tracked one it takes).
	var present []string
	for _, p := range paths {
		if _, err := os.Lstat(filepath.Join(abs, filepath.FromSlash(p))); err == nil {
			present = append(present, p)
		}
	}
	if len(present) > 0 {
		// Exit 0: some are ignored, and named; 1: none is.
		if ignored, err := git(append([]string{"check-ignore", "--"}, present...)...); err == nil {
			skip := map[string]bool{}
			for line := range strings.SplitSeq(strings.ReplaceAll(ignored, "\r\n", "\n"), "\n") {
				skip[filepath.ToSlash(strings.TrimSpace(line))] = true
			}
			kept := present[:0]
			for _, p := range present {
				if !skip[p] {
					kept = append(kept, p)
				}
			}
			present = kept
		}
	}
	if len(present) > 0 {
		args := append([]string{"add", "--"}, present...)
		if _, err := git(args...); err != nil {
			return nil, err
		}
		changed, err := git(append([]string{"diff", "--cached", "--name-only", "--"}, present...)...)
		if err != nil && hasCommit {
			return nil, err
		}
		if !hasCommit {
			changed, err = git(append([]string{"ls-files", "--"}, present...)...)
			if err != nil {
				return nil, err
			}
		}
		if changed != "" {
			args := append([]string{"commit", "--quiet", "--no-verify", "-m", SetUpCommitMessage, "--only", "--"}, present...)
			if _, err := git(args...); err != nil {
				if strings.Contains(err.Error(), "tell me who you are") || strings.Contains(err.Error(), "user.email") || strings.Contains(err.Error(), "user.name") {
					return nil, ErrGitIdentity
				}
				return nil, err
			}
			done.Committed = strings.Split(strings.ReplaceAll(changed, "\r\n", "\n"), "\n")
			done.Commit, _ = git("rev-parse", "HEAD")
		}
	}

	// The integration branch.
	if branches.Integration != branches.Release && !ok("show-ref", "--verify", "--quiet", "refs/heads/"+branches.Integration) {
		if !ok("rev-parse", "--verify", "--quiet", "HEAD") {
			return nil, fmt.Errorf("the repository has no commit to make %s from", branches.Integration)
		}
		from := branches.Release
		if ok("show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branches.Integration) {
			from = "origin/" + branches.Integration
		}
		if !ok("show-ref", "--verify", "--quiet", "refs/heads/"+branches.Release) && from == branches.Release {
			return nil, fmt.Errorf("there is no %s to make %s from", branches.Release, branches.Integration)
		}
		if _, err := git("branch", "--quiet", branches.Integration, from); err != nil {
			return nil, err
		}
		done.Created = branches.Integration
	}
	if now, err := git("symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && now == branches.Release && branches.Integration != branches.Release {
		stays := fmt.Sprintf("the working tree stays on %s, not on %s", branches.Release, branches.Integration)
		switch {
		case !ok("merge-base", "--is-ancestor", "HEAD", "refs/heads/"+branches.Integration):
			done.Stayed = fmt.Sprintf("%s: %s lacks commits of %s, whose files would go from the folder; merge %s into %s first", stays,
				branches.Integration, branches.Release, branches.Release, branches.Integration)
		default:
			if _, err := git("switch", "--quiet", branches.Integration); err != nil {
				done.Stayed = fmt.Sprintf("%s: %v", stays, err)
			} else {
				done.Switched = branches.Integration
			}
		}
	}
	return done, nil
}

// SamePath says whether two paths name one folder: git gives its top level
// with forward slashes, and Windows does not tell cases apart.
func SamePath(a, b string) bool {
	a, b = filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b))
	if a == b {
		return true
	}
	if real, err := filepath.EvalSymlinks(b); err == nil && filepath.Clean(real) == a {
		return true
	}
	return strings.EqualFold(a, b) && os.PathSeparator == '\\'
}

// AWKPaths lists AWK's files in the project at dir, from its root, for its
// first commit: the configuration and the roster, the kit's files, the rules
// it started with (of every preset when preset is ""), the guides, the
// ignore and attributes files, the CI workflows awkit generated, and extra (a
// skeleton's files). The ones that are not there are left out.
func AWKPaths(kit fs.FS, dir, preset string, extra []string) []string {
	set := map[string]bool{}
	add := func(p string) {
		p = path.Clean(filepath.ToSlash(p))
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			set[p] = true
		}
	}
	add(layout.ConfigFile)
	add(layout.RosterFile)
	_ = fs.WalkDir(kit, KitRoot, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			add(p)
		}
		return nil
	})
	// A project whose preset is not known (its configuration was there
	// already) may have started with the rules of any.
	presets := []string{preset}
	if preset == "" {
		presets = Presets
	}
	for _, p := range presets {
		for _, rule := range StarterRules(p) {
			add(layout.RulesDir + "/" + rule + ".md")
		}
	}
	for _, guide := range []string{"CLAUDE.md", "AGENTS.md", ".gitignore", ".gitattributes"} {
		add(guide)
	}
	workflows := filepath.Join(dir, ".github", "workflows")
	if entries, err := os.ReadDir(workflows); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(workflows, entry.Name()))
			if err == nil && bytes.Contains(data, []byte("# Generated by awkit")) {
				add(".github/workflows/" + entry.Name())
			}
		}
	}
	for _, p := range extra {
		if rel, err := filepath.Rel(dir, p); err == nil && filepath.IsAbs(p) {
			p = rel
		}
		add(p)
	}
	var out []string
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
