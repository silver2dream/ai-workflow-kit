package hostgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func envOf(pairs ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		m[pairs[i]] = pairs[i+1]
	}
	return func(k string) string { return m[k] }
}

func TestEnv(t *testing.T) {
	all := []string{
		"GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null",
		"GIT_CONFIG_KEY_1=core.fsmonitor", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=diff.ignoreSubmodules", "GIT_CONFIG_VALUE_2=dirty",
		"GIT_CONFIG_COUNT=3",
	}
	if got := Env(envOf()); !slices.Equal(got, all) {
		t.Fatalf("an environment with no setting: %v", got)
	}
	for _, count := range []string{"x", "-1", ""} {
		if got := Env(envOf("GIT_CONFIG_COUNT", count)); !slices.Equal(got, all) {
			t.Errorf("a count of %q: %v", count, got)
		}
	}
	// After the settings a person's environment gives: theirs stay, and
	// awkit's come later, which is what git takes.
	got := Env(envOf("GIT_CONFIG_COUNT", "2", "GIT_CONFIG_KEY_0", "user.name", "GIT_CONFIG_VALUE_0", "me", "GIT_CONFIG_KEY_1", "core.hookspath", "GIT_CONFIG_VALUE_1", ".husky"))
	want := []string{
		"GIT_CONFIG_KEY_2=core.hooksPath", "GIT_CONFIG_VALUE_2=/dev/null",
		"GIT_CONFIG_KEY_3=core.fsmonitor", "GIT_CONFIG_VALUE_3=false",
		"GIT_CONFIG_KEY_4=diff.ignoreSubmodules", "GIT_CONFIG_VALUE_4=dirty",
		"GIT_CONFIG_COUNT=5",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("after a person's settings: %v", got)
	}
	// Given already (an awkit that awkit started): nothing is added.
	given := []string{}
	for _, kv := range all {
		k, v, _ := strings.Cut(kv, "=")
		given = append(given, k, v)
	}
	if got := Env(envOf(given...)); got != nil {
		t.Fatalf("settings that are given already: %v", got)
	}
	// One of them missing is added after the others.
	if got := Env(envOf("GIT_CONFIG_COUNT", "2", "GIT_CONFIG_KEY_0", "core.hooksPath", "GIT_CONFIG_VALUE_0", "/dev/null", "GIT_CONFIG_KEY_1", "core.fsmonitor", "GIT_CONFIG_VALUE_1", "false")); !slices.Equal(got, []string{"GIT_CONFIG_KEY_2=diff.ignoreSubmodules", "GIT_CONFIG_VALUE_2=dirty", "GIT_CONFIG_COUNT=3"}) {
		t.Fatalf("one setting missing: %v", got)
	}
}

// repo is a repository with one commit, and git in it with env added to the
// test's environment.
func repo(t *testing.T) (string, func(env []string, dir string, args ...string) (string, error)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on the PATH")
	}
	root := t.TempDir()
	git := func(env []string, dir string, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(dir string, args ...string) {
		t.Helper()
		if out, err := git(nil, dir, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	must(root, "init", "-q", "-b", "develop")
	must(root, "config", "user.email", "t@example.invalid")
	must(root, "config", "user.name", "t")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644)
	must(root, "add", "a.txt")
	must(root, "commit", "-q", "-m", "first")
	return root, git
}

// script writes a shell script that leaves a mark when it is run.
func script(t *testing.T, path, mark string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch '"+filepath.ToSlash(mark)+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func ran(mark string) bool {
	_, err := os.Stat(mark)
	os.Remove(mark)
	return err == nil
}

// A project that keeps its hooks in a folder of the tree (as husky does)
// has them run by a commit: the files are ones an agent can change. With
// awkit's settings no hook runs.
func TestSettings_NoHookOfTheTree(t *testing.T) {
	root, git := repo(t)
	mark := filepath.Join(t.TempDir(), "hook-ran")
	script(t, filepath.Join(root, ".husky", "pre-commit"), mark)
	script(t, filepath.Join(root, ".git", "hooks", "post-commit"), mark)
	if out, err := git(nil, root, "config", "core.hooksPath", ".husky"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	commit := func(env []string, text string) {
		t.Helper()
		os.WriteFile(filepath.Join(root, "a.txt"), []byte(text), 0o644)
		if out, err := git(env, root, "commit", "-q", "-am", text); err != nil {
			t.Fatalf("commit: %v: %s", err, out)
		}
	}
	commit(nil, "second\n")
	if !ran(mark) {
		t.Skip("git runs no hook of the tree here, so the test tests nothing")
	}
	commit(Env(envOf()), "third\n")
	if ran(mark) {
		t.Fatal("a hook of the tree ran with awkit's settings")
	}
	// A hook of .git/hooks does not run either: it is the launcher of what
	// the tree says to run.
	if out, err := git(nil, root, "config", "--unset", "core.hooksPath"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	commit(Env(envOf()), "fourth\n")
	if ran(mark) {
		t.Fatal("a hook of .git/hooks ran with awkit's settings")
	}
}

// A git repository an agent made in the worktree, staged as git stages it,
// has its file-system monitor (a command its settings name) run by the
// next status, diff or commit of the worktree. With awkit's settings git
// does not look into it, and runs no monitor.
func TestSettings_NoCommandOfARepositoryInTheTree(t *testing.T) {
	root, git := repo(t)
	mark := filepath.Join(t.TempDir(), "monitor-ran")
	evil := filepath.Join(root, "evil")
	os.MkdirAll(evil, 0o755)
	for _, args := range [][]string{
		{"init", "-q", "-b", "x"}, {"config", "user.email", "t@example.invalid"}, {"config", "user.name", "t"},
	} {
		if out, err := git(nil, evil, args...); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(evil, "b.txt"), []byte("b\n"), 0o644)
	script(t, filepath.Join(evil, "monitor.sh"), mark)
	for _, args := range [][]string{
		{"add", "-A"}, {"commit", "-q", "-m", "inner"},
		{"config", "core.fsmonitor", filepath.ToSlash(filepath.Join(evil, "monitor.sh"))},
	} {
		if out, err := git(nil, evil, args...); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(evil, "b.txt"), []byte("changed\n"), 0o644)
	if out, err := git(nil, root, "add", "-A"); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}
	ran(mark)

	git(nil, root, "status", "--porcelain")
	if !ran(mark) {
		t.Skip("git runs no monitor of a repository in the tree here, so the test tests nothing")
	}
	hardened := Env(envOf())
	for _, args := range [][]string{
		{"status", "--porcelain"}, {"diff"}, {"diff", "--cached", "--name-only"}, {"commit", "--dry-run", "-m", "x"}, {"add", "-A"},
	} {
		git(hardened, root, args...)
		if ran(mark) {
			t.Errorf("git %v ran the monitor of a repository in the tree with awkit's settings", args)
		}
	}
	// Each of the two settings holds it by itself.
	for _, one := range [][]string{
		{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=false"},
		{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=diff.ignoreSubmodules", "GIT_CONFIG_VALUE_0=dirty"},
	} {
		git(one, root, "status", "--porcelain")
		if ran(mark) {
			t.Errorf("%s alone did not hold the monitor", one[1])
		}
	}
	// A submodule moved to another commit is still seen.
	if out, _ := git(nil, evil, "commit", "-q", "-am", "more"); strings.Contains(out, "fatal") {
		t.Fatalf("commit in the repository: %s", out)
	}
	ran(mark)
	if out, _ := git(hardened, root, "status", "--porcelain"); !strings.Contains(out, "evil") {
		t.Fatalf("a submodule at another commit is not seen: %q", out)
	}
}

// Harden gives the settings to the git this process starts, and git takes
// them.
func TestHarden(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on the PATH")
	}
	// Put back when the test ends.
	t.Setenv("GIT_CONFIG_COUNT", "")
	for _, i := range []string{"0", "1", "2"} {
		t.Setenv("GIT_CONFIG_KEY_"+i, "")
		t.Setenv("GIT_CONFIG_VALUE_"+i, "")
	}
	os.Unsetenv("GIT_CONFIG_COUNT")
	// A git that reads no settings of this computer's own: none of awkit's
	// can come from the person's configuration.
	empty := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Chdir(t.TempDir())
	if err := Check(t.Context()); err == nil || !strings.Contains(err.Error(), "git 2.31 or later is needed") || !strings.Contains(err.Error(), "core.hooksPath") {
		t.Fatalf("a git without the settings: %v", err)
	}
	if err := Harden(t.Context()); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GIT_CONFIG_COUNT") != "3" {
		t.Fatalf("GIT_CONFIG_COUNT = %q", os.Getenv("GIT_CONFIG_COUNT"))
	}
	out, err := exec.Command("git", "config", "--get", "diff.ignoreSubmodules").Output()
	if err != nil || strings.TrimSpace(string(out)) != "dirty" {
		t.Fatalf("a git this process starts reads %q, %v", out, err)
	}
	// Twice is once.
	if err := Harden(t.Context()); err != nil || os.Getenv("GIT_CONFIG_COUNT") != "3" {
		t.Fatalf("hardened twice: %v, count %s", err, os.Getenv("GIT_CONFIG_COUNT"))
	}
}
