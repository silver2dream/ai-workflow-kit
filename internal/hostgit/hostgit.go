// Package hostgit holds the git of this computer to the project's own
// settings while agents run in containers.
//
// The engine runs git on this computer in worktrees that agents wrote: it
// stages, commits and pushes their changes. Three things git does there run
// what an agent wrote, on this computer, outside any container (design.md
// §5.8, 3.3e; each was tried):
//
//   - a hook, when the project keeps its hooks in a folder of the tree
//     (core.hooksPath, as husky sets it), or when a hook of .git/hooks runs
//     what the tree says (pre-commit, husky 4);
//   - the file-system monitor of a git repository the agent made in the
//     worktree (core.fsmonitor names a command), once git looks into it;
//   - git looking into such a repository at all, which it does for a
//     submodule to see whether it has changes.
//
// So every git awkit starts is told three settings, over those of any
// repository: no hooks, no file-system monitor, and submodules looked at by
// the commit they are at only. They are given in the environment, which the
// git processes awkit starts inherit, and so do the ones those start.
package hostgit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// NoHooks is a hooks folder that holds none, on every system git runs on.
const NoHooks = "/dev/null"

// Settings are what every git awkit starts is told in container mode.
var Settings = [][2]string{
	{"core.hooksPath", NoHooks},
	{"core.fsmonitor", "false"},
	{"diff.ignoreSubmodules", "dirty"},
}

// Env is the environment that gives git the settings, after the ones the
// environment getenv reads already gives it (GIT_CONFIG_COUNT and its keys
// and values): a later setting is the one git takes. It is empty when the
// environment gives them already.
func Env(getenv func(string) string) []string {
	n, err := strconv.Atoi(strings.TrimSpace(getenv("GIT_CONFIG_COUNT")))
	if err != nil || n < 0 {
		n = 0
	}
	given := map[string]string{}
	for i := 0; i < n; i++ {
		given[strings.ToLower(getenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", i)))] = getenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", i))
	}
	var env []string
	at := n
	for _, kv := range Settings {
		if v, ok := given[strings.ToLower(kv[0])]; ok && v == kv[1] {
			continue
		}
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", at, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", at, kv[1]))
		at++
	}
	if at == n {
		return nil
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", at))
}

// Harden gives the settings to every git this process starts from here on,
// and checks with git that it takes them: a git older than 2.31 reads no
// setting from the environment, and would run with none of them.
func Harden(ctx context.Context) error {
	for _, kv := range Env(os.Getenv) {
		k, v, _ := strings.Cut(kv, "=")
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return Check(ctx)
}

// Check asks git whether it takes the settings of this process's
// environment.
func Check(ctx context.Context) error {
	for _, kv := range Settings {
		out, err := exec.CommandContext(ctx, "git", "config", "--get", kv[0]).Output()
		got := strings.TrimSpace(string(out))
		if err != nil || !sameSetting(kv, got) {
			version, _ := exec.CommandContext(ctx, "git", "--version").Output()
			return fmt.Errorf("git on this computer does not take the settings awkit gives it for container mode (%s reads %q, not %q): git 2.31 or later is needed, and this is %q", kv[0], got, kv[1], strings.TrimSpace(string(version)))
		}
	}
	return nil
}

// sameSetting says whether git read the setting as it was given. Git for
// Windows reads /dev/null as its own name of it.
func sameSetting(kv [2]string, got string) bool {
	if kv[1] == NoHooks && strings.EqualFold(got, "nul") {
		return true
	}
	return got == kv[1]
}
