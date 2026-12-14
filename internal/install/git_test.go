package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// gitEnv gives the tests a git of their own: no global or system settings,
// and a known person making the commits.
func gitEnv(t *testing.T) {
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
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "Tester"}, {"GIT_AUTHOR_EMAIL", "tester@example.invalid"}, {"GIT_COMMITTER_NAME", "Tester"}, {"GIT_COMMITTER_EMAIL", "tester@example.invalid"}} {
		t.Setenv(kv[0], kv[1])
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeIn(t *testing.T, dir, rel, content string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

var awkFiles = []string{".ai/config.yaml", ".claude/rules/_kit/git-workflow.md", "CLAUDE.md", ".gitignore"}

func withAWKFiles(t *testing.T, dir string) {
	t.Helper()
	for _, f := range awkFiles {
		writeIn(t, dir, f, "awk "+f+"\n")
	}
}

var trunks = Branches{Integration: "develop", Release: "main"}

// An empty folder becomes a repository: the release branch holds a commit
// of AWK's files only, and the integration branch is made from it, and the
// working tree is on it. Done again, nothing changes.
func TestSetUpGit_AnEmptyFolder(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	withAWKFiles(t, dir)
	writeIn(t, dir, "notes.txt", "the person's own\n")

	done, err := SetUpGit(dir, trunks, append(awkFiles, "docs/not-there.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !done.Initialized || done.Commit == "" || done.Created != "develop" || done.Switched != "develop" || done.Stayed != "" ||
		!slices.Equal(done.Committed, []string{".ai/config.yaml", ".claude/rules/_kit/git-workflow.md", ".gitignore", "CLAUDE.md"}) {
		t.Errorf("done = %+v", done)
	}
	if head := gitOut(t, dir, "symbolic-ref", "--short", "HEAD"); head != "develop" {
		t.Errorf("HEAD is %s", head)
	}
	if msg := gitOut(t, dir, "log", "-1", "--format=%s", "main"); msg != SetUpCommitMessage {
		t.Errorf("the commit says %q", msg)
	}
	if gitOut(t, dir, "rev-parse", "develop") != gitOut(t, dir, "rev-parse", "main") {
		t.Error("develop was not made from main")
	}
	if tracked := gitOut(t, dir, "ls-files"); strings.Contains(tracked, "notes.txt") {
		t.Errorf("the person's own file was committed:\n%s", tracked)
	}

	again, err := SetUpGit(dir, trunks, awkFiles)
	if err != nil || again.Initialized || again.Commit != "" || again.Created != "" || again.Switched != "" || again.Stayed != "" {
		t.Errorf("done again: %+v, %v", again, err)
	}
}

// In a repository a person works in, only AWK's files are committed: what
// the person changed, staged or not, stays as it was.
func TestSetUpGit_ARepositoryInUse(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	gitOut(t, dir, "init", "--quiet", "--initial-branch=main")
	writeIn(t, dir, "app.go", "package app\n")
	writeIn(t, dir, "staged.go", "package app\n")
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "--quiet", "-m", "start")
	writeIn(t, dir, "app.go", "package app // changed\n")
	writeIn(t, dir, "staged.go", "package app // staged\n")
	gitOut(t, dir, "add", "staged.go")
	withAWKFiles(t, dir)

	done, err := SetUpGit(dir, trunks, awkFiles)
	if err != nil {
		t.Fatal(err)
	}
	if done.Initialized || len(done.Committed) != len(awkFiles) || done.Created != "develop" || done.Switched != "develop" {
		t.Errorf("done = %+v", done)
	}
	inCommit := gitOut(t, dir, "show", "--name-only", "--format=", "HEAD")
	if strings.Contains(inCommit, "app.go") || strings.Contains(inCommit, "staged.go") {
		t.Errorf("the person's changes went into the commit:\n%s", inCommit)
	}
	unstaged, staged := gitOut(t, dir, "diff", "--name-only"), gitOut(t, dir, "diff", "--cached", "--name-only")
	if unstaged != "app.go" || staged != "staged.go" {
		t.Errorf("the person's changes are not as they were: unstaged %q, staged %q", unstaged, staged)
	}
}

// A file of AWK's the project's .gitignore names is left out of the commit:
// the rest is committed all the same.
func TestSetUpGit_AnIgnoredFile(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	withAWKFiles(t, dir)
	writeIn(t, dir, ".gitignore", "CLAUDE.md\n")
	done, err := SetUpGit(dir, trunks, awkFiles)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(done.Committed, "CLAUDE.md") || !slices.Contains(done.Committed, ".ai/config.yaml") {
		t.Errorf("committed %v", done.Committed)
	}
	if tracked := gitOut(t, dir, "ls-files"); strings.Contains(tracked, "CLAUDE.md") {
		t.Errorf("an ignored file was committed:\n%s", tracked)
	}
}

// A repository on another branch is refused: AWK's files go on the
// release or the integration branch.
func TestSetUpGit_OnAnotherBranch(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	gitOut(t, dir, "init", "--quiet", "--initial-branch=main")
	writeIn(t, dir, "app.go", "package app\n")
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "--quiet", "-m", "start")
	gitOut(t, dir, "checkout", "--quiet", "-b", "feat/login")
	withAWKFiles(t, dir)
	_, err := SetUpGit(dir, trunks, awkFiles)
	if err == nil || !strings.Contains(err.Error(), "feat/login") || !strings.Contains(err.Error(), "check one of them out") {
		t.Errorf("err = %v", err)
	}
	if n := gitOut(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("a commit was made: %s", n)
	}
}

// A repository with no commit yet, on a branch of another name, takes the
// release branch's name with its first commit.
func TestSetUpGit_NoCommitYet(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	gitOut(t, dir, "init", "--quiet", "--initial-branch=master")
	withAWKFiles(t, dir)
	done, err := SetUpGit(dir, Branches{Integration: "trunk", Release: "trunk"}, awkFiles)
	if err != nil {
		t.Fatal(err)
	}
	if done.Initialized || done.Commit == "" || done.Created != "" {
		t.Errorf("done = %+v", done)
	}
	if head := gitOut(t, dir, "symbolic-ref", "--short", "HEAD"); head != "trunk" {
		t.Errorf("HEAD is %s", head)
	}
}

// A folder inside another repository is not a project's root.
func TestSetUpGit_InsideAnotherRepository(t *testing.T) {
	gitEnv(t)
	outer := t.TempDir()
	gitOut(t, outer, "init", "--quiet", "--initial-branch=main")
	dir := filepath.Join(outer, "game")
	withAWKFiles(t, dir)
	_, err := SetUpGit(dir, trunks, awkFiles)
	if err == nil || !strings.Contains(err.Error(), "inside another git repository") {
		t.Errorf("err = %v", err)
	}
}

// The integration branch origin has is the one made here.
func TestSetUpGit_TheIntegrationBranchOfOrigin(t *testing.T) {
	gitEnv(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	gitOut(t, filepath.Dir(origin), "init", "--quiet", "--bare", origin)
	seed := t.TempDir()
	gitOut(t, seed, "init", "--quiet", "--initial-branch=main")
	writeIn(t, seed, "README.md", "x\n")
	gitOut(t, seed, "add", "-A")
	gitOut(t, seed, "commit", "--quiet", "-m", "start")
	gitOut(t, seed, "remote", "add", "origin", origin)
	gitOut(t, seed, "push", "--quiet", "origin", "main")
	writeIn(t, seed, "later.md", "x\n")
	gitOut(t, seed, "add", "-A")
	gitOut(t, seed, "commit", "--quiet", "-m", "on develop")
	gitOut(t, seed, "push", "--quiet", "origin", "HEAD:develop")

	dir := filepath.Join(t.TempDir(), "clone")
	gitOut(t, filepath.Dir(dir), "clone", "--quiet", origin, dir)
	withAWKFiles(t, dir)
	done, err := SetUpGit(dir, trunks, awkFiles)
	if err != nil {
		t.Fatal(err)
	}
	if done.Created != "develop" || gitOut(t, dir, "rev-parse", "develop") != gitOut(t, dir, "rev-parse", "origin/develop") {
		t.Errorf("develop was not made from origin's: %+v", done)
	}
	// Origin's develop lacks the commit of AWK's files on main: on it, they
	// would go from the folder. The working tree stays, and says why.
	if done.Switched != "" || !strings.Contains(done.Stayed, "develop lacks commits of main") {
		t.Errorf("done = %+v", done)
	}
	if head := gitOut(t, dir, "symbolic-ref", "--short", "HEAD"); head != "main" {
		t.Errorf("HEAD is %s", head)
	}
	for _, f := range awkFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s went from the folder: %v", f, err)
		}
	}
}

// A switch git refuses, over a change of the person's it would overwrite,
// leaves the working tree where it is, and the change as it was.
func TestSetUpGit_TheSwitchRefused(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	gitOut(t, dir, "init", "--quiet", "--initial-branch=main")
	writeIn(t, dir, "app.go", "package app\n")
	withAWKFiles(t, dir)
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "--quiet", "-m", "start")
	gitOut(t, dir, "switch", "--quiet", "-c", "develop")
	writeIn(t, dir, "app.go", "package app // on develop\n")
	gitOut(t, dir, "commit", "--quiet", "-am", "on develop")
	gitOut(t, dir, "switch", "--quiet", "main")
	writeIn(t, dir, "app.go", "package app // the person's\n")

	done, err := SetUpGit(dir, trunks, awkFiles)
	if err != nil {
		t.Fatal(err)
	}
	if done.Switched != "" || !strings.Contains(done.Stayed, "the working tree stays on main") {
		t.Errorf("done = %+v", done)
	}
	if head := gitOut(t, dir, "symbolic-ref", "--short", "HEAD"); head != "main" {
		t.Errorf("HEAD is %s", head)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "app.go")); string(data) != "package app // the person's\n" {
		t.Errorf("the person's change is %q", data)
	}
}

// A branch name git would read as an option is refused before git runs.
func TestSetUpGit_ABranchNameGitDoesNotTake(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	withAWKFiles(t, dir)
	for _, b := range []Branches{{Integration: "-D", Release: "main"}, {Integration: "develop", Release: "--orphan"}} {
		if _, err := SetUpGit(dir, b, awkFiles); err == nil {
			t.Errorf("%+v was taken", b)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Error("git ran")
	}
}

// A commit git cannot make for want of a name is said as what to do.
func TestSetUpGit_NoIdentity(t *testing.T) {
	gitEnv(t)
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.useConfigOnly")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	dir := t.TempDir()
	withAWKFiles(t, dir)
	_, err := SetUpGit(dir, trunks, awkFiles)
	if !errors.Is(err, ErrGitIdentity) {
		t.Errorf("err = %v", err)
	}
}

// AWK's files of a project: the configuration, the kit's files, the rules it
// started with, the guides, the workflows awkit generated and what else is
// named; not a workflow the project wrote, nor what is not there.
func TestAWKPaths(t *testing.T) {
	dir := t.TempDir()
	kit := fstest.MapFS{
		".claude/rules/_kit/git-workflow.md": &fstest.MapFile{Data: []byte("x")},
		".claude/skills/ticket/SKILL.md":     &fstest.MapFile{Data: []byte("x")},
	}
	for _, f := range []string{".ai/config.yaml", ".ai/roster.yaml", ".claude/rules/_kit/git-workflow.md", ".claude/skills/ticket/SKILL.md", ".claude/rules/agents.md", "CLAUDE.md", "AGENTS.md", ".gitignore", "backend/go.mod"} {
		writeIn(t, dir, f, "x\n")
	}
	writeIn(t, dir, ".github/workflows/ci.yml", "# Generated by awkit from .ai/config.yaml. Do not edit.\nname: ci\n")
	writeIn(t, dir, ".github/workflows/deploy.yml", "name: deploy\n")
	got := AWKPaths(kit, dir, PresetGeneric, []string{filepath.Join(dir, "backend", "go.mod"), "backend/missing.go"})
	want := []string{".ai/config.yaml", ".ai/roster.yaml", ".claude/rules/_kit/git-workflow.md", ".claude/rules/agents.md", ".claude/skills/ticket/SKILL.md", ".github/workflows/ci.yml", ".gitignore", "AGENTS.md", "CLAUDE.md", "backend/go.mod"}
	if !slices.Equal(got, want) {
		t.Errorf("AWKPaths =\n%v\nwant\n%v", got, want)
	}
}
