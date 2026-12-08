package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/connect"
)

// connectProject is a project after `awkit init` and its first commit: main,
// no develop, no origin; and an empty repository to take as origin.
func connectProject(t *testing.T) (root, origin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	empty := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// cmdConnect sets it for the git it runs; set here, it is put back.
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "Tester"}, {"GIT_AUTHOR_EMAIL", "tester@example.invalid"}, {"GIT_COMMITTER_NAME", "Tester"}, {"GIT_COMMITTER_EMAIL", "tester@example.invalid"}} {
		t.Setenv(kv[0], kv[1])
	}
	base := t.TempDir()
	root, origin = filepath.Join(base, "game"), filepath.Join(base, "origin.git")
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ai", "config.yaml"), []byte(settingsConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	mergeGit(t, base, "init", "--quiet", "--bare", origin)
	mergeGit(t, root, "init", "--quiet", "--initial-branch=main")
	mergeGit(t, root, "add", "-A")
	mergeGit(t, root, "commit", "--quiet", "-m", "[chore] set up AWK")
	return root, origin
}

func TestCmdConnect_Usage(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"--help"}, 0},
		{[]string{"--create", "octocat/game", "--remote", "https://github.com/octocat/game.git"}, 2},
		{[]string{"octocat/game"}, 2},
		{[]string{"--nope"}, 2},
	} {
		if code := cmdConnect(c.args); code != c.code {
			t.Errorf("awkit connect %v = %d, want %d", c.args, code, c.code)
		}
	}
}

// A project taking a repository it has: origin set, main pushed, develop
// made from it and pushed, and the record says so.
func TestCmdConnect_Remote(t *testing.T) {
	root, origin := connectProject(t)
	url := "file://" + filepath.ToSlash(origin)
	if code := cmdConnect([]string{"--remote", url, "--state-root", root}); code != 0 {
		t.Fatalf("awkit connect = %d", code)
	}
	record, err := connect.ReadRecord(root)
	if err != nil {
		t.Fatal(err)
	}
	if record.State != connect.Done || record.PID != os.Getpid() || !slices.Equal(record.Pushed, []string{"main", "develop"}) || record.URL != url {
		t.Errorf("record = %+v", record)
	}
	for _, b := range []string{"main", "develop"} {
		if mergeGit(t, origin, "rev-parse", b) != mergeGit(t, root, "rev-parse", "main") {
			t.Errorf("origin's %s is not main", b)
		}
	}
	// Again: nothing to do.
	if code := cmdConnect([]string{"--state-root", root}); code != 0 {
		t.Fatalf("awkit connect again = %d", code)
	}
	if again, _ := connect.ReadRecord(root); again.State != connect.Done || len(again.Pushed) != 0 {
		t.Errorf("again = %+v", again)
	}
}

// A project without origin, connected without a repository, fails and
// says why in the record.
func TestCmdConnect_NoOrigin(t *testing.T) {
	root, _ := connectProject(t)
	if code := cmdConnect([]string{"--state-root", root}); code != 1 {
		t.Fatalf("awkit connect = %d", code)
	}
	if record, err := connect.ReadRecord(root); err != nil || record.State != connect.Failed || record.Why != "no-origin" {
		t.Errorf("record = %+v, %v", record, err)
	}
}

// One at a time: a connection at work in a process that is there keeps a
// second from starting.
func TestCmdConnect_OneAtATime(t *testing.T) {
	root, origin := connectProject(t)
	working := &connect.Record{PID: os.Getppid(), State: connect.Working, Step: "push main"}
	if err := connect.WriteRecord(root, working); err != nil {
		t.Fatal(err)
	}
	if code := cmdConnect([]string{"--remote", "file://" + filepath.ToSlash(origin), "--state-root", root}); code != 1 {
		t.Fatalf("awkit connect = %d", code)
	}
	if record, _ := connect.ReadRecord(root); record.State != connect.Working || record.PID != os.Getppid() {
		t.Errorf("the record of the one at work was changed: %+v", record)
	}
	if out := mergeGit(t, root, "remote"); strings.TrimSpace(out) != "" {
		t.Errorf("origin was set: %q", out)
	}
}
