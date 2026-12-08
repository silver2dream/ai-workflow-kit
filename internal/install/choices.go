package install

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// What a project is set up with, as `awkit init` asks it and the workbench's
// new project form does: the checks of an answer, and the defaults.

// DefaultWorker is who writes the code when nobody said: Codex where it is
// installed, else Claude Code where that is, else Codex.
func DefaultWorker(lookPath func(string) (string, error)) string {
	if _, err := lookPath("codex"); err == nil {
		return WorkerCodex
	}
	if _, err := lookPath("claude"); err == nil {
		return WorkerClaudeCode
	}
	return WorkerCodex
}

// SkeletonFits reports whether a preset's skeleton has room in the project
// at dir: the preset has one, and none of its repos' directories is there
// yet.
func SkeletonFits(dir, preset string) bool {
	if !HasScaffold(preset) {
		return false
	}
	for _, repo := range PresetRepos(preset) {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(repo.Path))); err == nil {
			return false
		}
	}
	return true
}

// UnknownRepoError is what is decided for a repo the preset does not have.
type UnknownRepoError struct {
	Repo, Preset string
	// Has are the repos the preset has.
	Has []string
}

func (e *UnknownRepoError) Error() string {
	return fmt.Sprintf("the preset %s has no repo named %s (it has %s)", e.Preset, e.Repo, strings.Join(e.Has, ", "))
}

// CheckDecided reports what is decided for a repo the preset does not have,
// as an *UnknownRepoError.
func CheckDecided(preset string, decided map[string]string) error {
	repos := PresetRepos(preset)
	names := make([]string, len(repos))
	for i, repo := range repos {
		names[i] = repo.Name
	}
	for _, name := range slices.Sorted(maps.Keys(decided)) {
		if !slices.Contains(names, name) {
			return &UnknownRepoError{Repo: name, Preset: preset, Has: names}
		}
	}
	return nil
}

// CheckPreset reports a preset that is not known.
func CheckPreset(preset string) error {
	if !slices.Contains(Presets, preset) {
		return unknownPreset(preset)
	}
	return nil
}

// CheckProjectName reports a project name a configuration cannot carry.
func CheckProjectName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("the project needs a name")
	}
	if err := validateProjectName(name); err != nil {
		return fmt.Errorf("%q: %w (/ \\ $ \" ' ; | & < > and backquotes)", name, err)
	}
	return nil
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// CheckBranch reports a name that is not one a branch of the configuration
// can have: letters, digits and . _ / -, starting with a letter or a digit,
// as git takes it.
func CheckBranch(name string) error {
	if !branchName.MatchString(name) || strings.Contains(name, "..") || strings.Contains(name, "//") ||
		strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") || strings.Contains(name, "/.") {
		return fmt.Errorf("%q is not a branch's name (letters, digits and . _ / -, like develop or main)", name)
	}
	return nil
}
