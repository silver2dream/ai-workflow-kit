package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkLeaves(t *testing.T) {
	for _, tc := range []struct {
		at, target string
		leaves     bool
	}{
		// In the worktree: beside it, below it, above it and back.
		{"link", "a.txt", false},
		{"pkg/link", "a.go", false},
		{"pkg/link", "../README.md", false},
		{"pkg/deep/link", "../../docs/x.md", false},
		{"link", "pkg/../a.txt", false},
		{"link", "./pkg/", false},
		{"pkg/link", `..\README.md`, false},
		{"link", "a.txt\n", false},
		// Out of it: by a path of its own, or by going up.
		{"link", "/etc/passwd", true},
		{"pkg/link", "/home/me/.ssh/id_rsa", true},
		{"link", `C:\Users\me\.ssh\id_rsa`, true},
		{"link", "c:/Users/me", true},
		{"link", `\\server\share\x`, true},
		{"link", "..", true},
		{"link", "../other", true},
		{"pkg/link", "../../home/me", true},
		{"pkg/link", `..\..\Users\me`, true},
		{"link", "pkg/../../x", true},
		{"pkg/deep/link", "../../../x", true},
		{"link", "", true},
		{"link", "a\x00b", true},
	} {
		if got := LinkLeaves(tc.at, tc.target); got != tc.leaves {
			t.Errorf("LinkLeaves(%q, %q) = %v", tc.at, tc.target, got)
		}
	}
}

func TestRawEntries(t *testing.T) {
	raw := ":000000 120000 0000000000000000000000000000000000000000 1111111111111111111111111111111111111111 A\x00pkg/a link\x00" +
		":100644 100644 2222222222222222222222222222222222222222 3333333333333333333333333333333333333333 M\x00a.go\x00" +
		":000000 160000 0000000000000000000000000000000000000000 4444444444444444444444444444444444444444 A\x00evil\x00"
	got := rawEntries(raw)
	if len(got) != 3 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	if got[0] != (rawEntry{oldMode: "000000", newMode: "120000", newHash: strings.Repeat("1", 40), path: "pkg/a link"}) {
		t.Errorf("a link with a space in its name: %+v", got[0])
	}
	if got[2].newMode != modeGitlink || got[2].oldMode != modeNone || got[2].path != "evil" {
		t.Errorf("a repository: %+v", got[2])
	}
	if entries := rawEntries(""); len(entries) != 0 {
		t.Errorf("nothing staged: %+v", entries)
	}
}

// linkRepo is a repository with one commit, and git in it.
func linkRepo(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "develop")
	git("config", "user.email", "t@example.invalid")
	git("config", "user.name", "t")
	os.MkdirAll(filepath.Join(dir, "pkg"), 0o755)
	os.WriteFile(filepath.Join(dir, "pkg", "a.go"), []byte("package pkg\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "first")
	return dir, git
}

// stageLink stages a symbolic link as git keeps one, whatever this computer
// lets a user make: the link's target is a blob, and its mode says link.
func stageLink(t *testing.T, dir string, git func(args ...string) string, at, target string) {
	t.Helper()
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(target)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	git("update-index", "--add", "--cacheinfo", "120000,"+strings.TrimSpace(string(out))+","+at)
}

func TestCheckLinks(t *testing.T) {
	dir, git := linkRepo(t)
	os.WriteFile(filepath.Join(dir, "pkg", "b.go"), []byte("package pkg\n"), 0o644)
	git("add", "-A")
	if got, err := CheckLinks(t.Context(), dir); err != nil || len(got) != 0 {
		t.Fatalf("a change of files: %v, %v", got, err)
	}

	// Links that stay in the worktree are the project's own.
	stageLink(t, dir, git, "pkg/current", "a.go")
	stageLink(t, dir, git, "pkg/up", "../pkg/a.go")
	if got, err := CheckLinks(t.Context(), dir); err != nil || len(got) != 0 {
		t.Fatalf("links in the worktree: %v, %v", got, err)
	}

	stageLink(t, dir, git, "pkg/keys", "/home/me/.ssh/id_rsa")
	stageLink(t, dir, git, "above", "../../etc/passwd")
	stageLink(t, dir, git, "a drive", `C:\Users\me\.codex`)
	got, err := CheckLinks(t.Context(), dir)
	if err != nil || len(got) != 3 {
		t.Fatalf("links out of the worktree: %v, %v", got, err)
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"pkg/keys is a link to `/home/me/.ssh/id_rsa`, which is outside the working folder",
		"above is a link to `../../etc/passwd`",
		"a drive is a link to `C:\\Users\\me\\.codex`",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the violations lack %q:\n%s", want, joined)
		}
	}
	feedback := LinksFeedback(got)
	if !strings.Contains(feedback, "pkg/keys is a link to") || !strings.Contains(feedback, "Remove these") {
		t.Errorf("what the next attempt is told: %s", feedback)
	}

	// A link that was a file, and is changed into a link out, is one too;
	// one that was committed and is not changed is not this change's.
	git("commit", "-q", "-m", "links")
	if got, err := CheckLinks(t.Context(), dir); err != nil || len(got) != 0 {
		t.Fatalf("links of an earlier commit: %v, %v", got, err)
	}
	stageLink(t, dir, git, "pkg/a.go", "/etc/shadow")
	stageLink(t, dir, git, "pkg/current", "../../outside")
	got, err = CheckLinks(t.Context(), dir)
	if err != nil || len(got) != 2 || !strings.Contains(strings.Join(got, "\n"), "pkg/a.go is a link to `/etc/shadow`") {
		t.Fatalf("a file made a link, and a link changed: %v, %v", got, err)
	}
}

// A git repository an agent made in the worktree is staged by `git add` as
// a submodule: it is not handed in. A submodule the project has, moved to
// another commit, is the project's own.
func TestCheckLinks_ARepositoryOfItsOwn(t *testing.T) {
	dir, git := linkRepo(t)
	evil := filepath.Join(dir, "tools", "evil")
	os.MkdirAll(evil, 0o755)
	inner := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = evil
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	inner("init", "-q", "-b", "x")
	inner("config", "user.email", "t@example.invalid")
	inner("config", "user.name", "t")
	os.WriteFile(filepath.Join(evil, "b.txt"), []byte("b\n"), 0o644)
	inner("add", "-A")
	inner("commit", "-q", "-m", "inner")
	git("add", "-A")
	got, err := CheckLinks(t.Context(), dir)
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "tools/evil is a git repository of its own") {
		t.Fatalf("a repository in the worktree: %v, %v", got, err)
	}

	// Once the project has it, another commit of it is a change of the
	// project's submodule.
	git("commit", "-q", "-m", "a submodule")
	os.WriteFile(filepath.Join(evil, "b.txt"), []byte("c\n"), 0o644)
	inner("commit", "-q", "-am", "more")
	git("add", "-A")
	if staged := git("diff", "--cached", "--name-only"); staged != "tools/evil" {
		t.Fatalf("the submodule's new commit is not staged: %q", staged)
	}
	if got, err := CheckLinks(t.Context(), dir); err != nil || len(got) != 0 {
		t.Fatalf("a submodule moved to another commit: %v, %v", got, err)
	}
	// A file made a repository is one that is added.
	os.RemoveAll(filepath.Join(dir, "pkg", "a.go"))
	git("update-index", "--add", "--cacheinfo", "160000,"+inner("rev-parse", "HEAD")+",pkg/a.go")
	got, err = CheckLinks(t.Context(), dir)
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "pkg/a.go is a git repository of its own") {
		t.Fatalf("a file made a repository: %v, %v", got, err)
	}
}

func TestCheckLinks_NoRepository(t *testing.T) {
	if _, err := CheckLinks(t.Context(), t.TempDir()); err == nil {
		t.Fatal("a folder that is no repository was checked")
	}
}
