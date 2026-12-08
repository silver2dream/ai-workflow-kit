package connect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/landing"
)

// gitEnv gives a test a git of its own: no global or system settings, and a
// known person making the commits.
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
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "Tester"}, {"GIT_AUTHOR_EMAIL", "tester@example.invalid"}, {"GIT_COMMITTER_NAME", "Tester"}, {"GIT_COMMITTER_EMAIL", "tester@example.invalid"}} {
		t.Setenv(kv[0], kv[1])
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

const configFile = `version: "1.4"
project:
  name: demo
  type: single-repo
repos:
  - name: root
    path: ./
    type: root
    language: go
git:
  integration_branch: develop
  release_branch: main
`

// project makes a project set up as the workbench sets one up: a commit on
// main, and develop made from it.
func project(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "game")
	if err := os.MkdirAll(filepath.Join(dir, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ai", "config.yaml"), []byte(configFile), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "init", "--quiet", "--initial-branch=main")
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "--quiet", "-m", "[chore] set up AWK")
	gitOut(t, dir, "branch", "develop")
	return dir
}

// github stands in for GitHub and the gh of this computer: a repository it
// makes is a bare one in a folder of the test's, and its https address is
// pointed there (url.<bare>.insteadOf) in the project, so that git pushes to
// it by the address GitHub would give.
type github struct {
	t     *testing.T
	repos string
	login string
	noGh  bool
	calls []string
	// failPush fails the pushes of these branches, once each.
	failPush map[string]string
}

func newGitHub(t *testing.T) *github {
	return &github{t: t, repos: t.TempDir(), login: "octocat", failPush: map[string]string{}}
}

func (g *github) bare(name string) string {
	return filepath.Join(g.repos, filepath.FromSlash(name)+".git")
}

func (g *github) url(name string) string { return "https://github.com/" + name + ".git" }

// make makes a repository on the stand-in, and points its address there in
// dir.
func (g *github) make(name string) {
	g.t.Helper()
	bare := g.bare(name)
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		g.t.Fatal(err)
	}
	gitOut(g.t, filepath.Dir(bare), "init", "--quiet", "--bare", bare)
}

func (g *github) pointIn(dir, name string) {
	g.t.Helper()
	gitOut(g.t, dir, "config", "url."+filepath.ToSlash(g.bare(name))+".insteadOf", g.url(name))
}

func (g *github) run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if name == "git" && len(args) > 0 && args[0] == "push" {
		for branch, why := range g.failPush {
			if strings.Contains(strings.Join(args, " "), "refs/heads/"+branch+":") {
				delete(g.failPush, branch)
				return "", fmt.Errorf("git push -u: exit status 128: %s", why)
			}
		}
	}
	if name != "gh" {
		return landing.Exec(ctx, dir, name, args...)
	}
	g.calls = append(g.calls, strings.Join(args, " "))
	if g.noGh {
		return "", errors.New("exec: \"gh\": executable file not found in %PATH%")
	}
	switch {
	case args[0] == "--version":
		return "gh version 2.80.0", nil
	case args[0] == "api" && args[1] == "user":
		if g.login == "" {
			return "", errors.New("gh api user: exit status 4: To get started with GitHub CLI, please run:  gh auth login")
		}
		return g.login, nil
	case args[0] == "repo" && args[1] == "view":
		if _, err := os.Stat(g.bare(args[2])); err == nil {
			return args[2], nil
		}
		return "", fmt.Errorf("gh repo view: exit status 1: GraphQL: Could not resolve to a Repository with the name '%s'. (repository)", args[2])
	case args[0] == "repo" && args[1] == "create":
		if !slices.Contains(args, "--private") {
			g.t.Errorf("a repository was made that is not private: %v", args)
		}
		g.make(args[2])
		g.pointIn(dir, args[2])
		gitOut(g.t, dir, "remote", "add", "origin", g.url(args[2]))
		return "✓ Created repository " + args[2] + " on GitHub", nil
	}
	return "", fmt.Errorf("the stand-in gh does not know %v", args)
}

func (g *github) made() int {
	n := 0
	for _, call := range g.calls {
		if strings.HasPrefix(call, "repo create") {
			n++
		}
	}
	return n
}

// connectWith connects dir and returns the record and the steps it went
// through.
func connectWith(dir string, g *github, opts Options) (*Record, []string) {
	var steps []string
	opts.Root, opts.Run = dir, g.run
	opts.Save = func(r *Record) {
		if len(steps) == 0 || steps[len(steps)-1] != r.Step {
			steps = append(steps, r.Step)
		}
	}
	return Connect(context.Background(), opts), steps
}

// A new private repository: made, taken as origin, main and develop pushed
// there with their upstreams, main first (GitHub's default branch is the
// first pushed). Done again, nothing is made or pushed.
func TestConnect_Create(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)

	record, steps := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Done || !record.Created || record.Repo != "octocat/game" || !slices.Equal(record.Pushed, []string{"main", "develop"}) {
		t.Fatalf("record = %+v", record)
	}
	if want := []string{"check", "create", "push main", "push develop", "done"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if got := gitOut(t, dir, "config", "--get", "remote.origin.url"); got != g.url("octocat/game") {
		t.Errorf("origin is %s", got)
	}
	for _, b := range []string{"main", "develop"} {
		if gitOut(t, g.bare("octocat/game"), "rev-parse", b) != gitOut(t, dir, "rev-parse", b) {
			t.Errorf("origin's %s is not this one", b)
		}
		if up := gitOut(t, dir, "rev-parse", "--abbrev-ref", b+"@{upstream}"); up != "origin/"+b {
			t.Errorf("%s follows %q", b, up)
		}
	}

	again, steps := connectWith(dir, g, Options{Create: "octocat/game"})
	if again.State != Done || again.Created || len(again.Pushed) != 0 || !slices.Equal(again.Already, []string{"main", "develop"}) {
		t.Errorf("again = %+v", again)
	}
	if g.made() != 1 || slices.Contains(steps, "create") {
		t.Errorf("made again: calls %v, steps %v", g.calls, steps)
	}
}

// A push that failed is made again, and only it: the repository made is not
// made again.
func TestConnect_AgainAfterAFailedPush(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	g.failPush["develop"] = "fatal: unable to access 'https://github.com/octocat/game.git/': Could not resolve host: github.com"

	record, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Failed || record.Why != "push" || record.Step != "push develop" || !slices.Equal(record.Pushed, []string{"main"}) {
		t.Fatalf("record = %+v", record)
	}
	again, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if again.State != Done || !slices.Equal(again.Pushed, []string{"develop"}) || !slices.Equal(again.Already, []string{"main"}) || g.made() != 1 {
		t.Errorf("again = %+v, calls %v", again, g.calls)
	}
}

// git that cannot log in is said as what to do about it.
func TestConnect_NoLoginForGit(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	g.failPush["main"] = "fatal: could not read Username for 'https://github.com': terminal prompts disabled"
	record, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Failed || record.Why != "auth" || !strings.Contains(record.Error, "gh auth setup-git") {
		t.Errorf("record = %+v", record)
	}
}

// A project set up by `awkit init` and a first commit has no integration
// branch: it is made from the release branch, and pushed.
func TestConnect_MakesTheIntegrationBranch(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	gitOut(t, dir, "branch", "-D", "develop")
	record, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Done || !slices.Equal(record.Pushed, []string{"main", "develop"}) {
		t.Fatalf("record = %+v", record)
	}
	if gitOut(t, dir, "rev-parse", "develop") != gitOut(t, dir, "rev-parse", "main") || !slices.Contains(record.Lines, "made develop from main") {
		t.Errorf("develop was not made from main: %v", record.Lines)
	}
}

// A repository on GitHub already is not taken: it may be someone else's
// work.
func TestConnect_TheRepositoryIsThere(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	g.make("octocat/game")
	record, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Failed || record.Why != "exists" || g.made() != 0 {
		t.Errorf("record = %+v, calls %v", record, g.calls)
	}
	if out, err := exec.Command("git", "-C", dir, "remote").Output(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("a remote was added: %q", out)
	}
}

// A branch origin has otherwise than here is left as it is, and said; the
// other branch is pushed.
func TestConnect_OriginHasTheBranchOtherwise(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	g.make("octocat/game")
	other := t.TempDir()
	gitOut(t, other, "init", "--quiet", "--initial-branch=develop")
	if err := os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, other, "add", "-A")
	gitOut(t, other, "commit", "--quiet", "-m", "theirs")
	gitOut(t, other, "push", "--quiet", g.bare("octocat/game"), "develop")
	theirs := gitOut(t, g.bare("octocat/game"), "rev-parse", "develop")

	g.pointIn(dir, "octocat/game")
	record, _ := connectWith(dir, g, Options{Remote: g.url("octocat/game")})
	if record.State != Done || !slices.Equal(record.Pushed, []string{"main"}) || !slices.Equal(record.Differ, []string{"develop"}) || record.Repo != "octocat/game" {
		t.Errorf("record = %+v", record)
	}
	if now := gitOut(t, g.bare("octocat/game"), "rev-parse", "develop"); now != theirs {
		t.Error("origin's develop was changed")
	}
	if g.made() != 0 {
		t.Errorf("gh made a repository: %v", g.calls)
	}
}

// A repository the person has is taken as origin; asked again with the same
// address, it is not added again; with another, it is refused.
func TestConnect_Remote(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	g.make("octocat/game")
	url := "file://" + filepath.ToSlash(g.bare("octocat/game"))

	record, steps := connectWith(dir, g, Options{Remote: url})
	if record.State != Done || !slices.Equal(record.Pushed, []string{"main", "develop"}) || record.URL != url || record.Repo != "" {
		t.Fatalf("record = %+v", record)
	}
	if !slices.Contains(steps, "remote") {
		t.Errorf("steps = %v", steps)
	}
	again, _ := connectWith(dir, g, Options{Remote: url + "/"})
	if again.State != Done || len(again.Pushed) != 0 {
		t.Errorf("again = %+v", again)
	}
	other, _ := connectWith(dir, g, Options{Remote: "https://github.com/someone/else.git"})
	if other.State != Failed || other.Why != "origin" {
		t.Errorf("another = %+v", other)
	}
	if len(g.calls) != 0 {
		t.Errorf("gh was asked: %v", g.calls)
	}
}

// Asked to make a repository while origin is another one, nothing is made.
func TestConnect_OriginIsAnother(t *testing.T) {
	gitEnv(t)
	dir, g := project(t), newGitHub(t)
	gitOut(t, dir, "remote", "add", "origin", "git@github.com:someone/else.git")
	record, _ := connectWith(dir, g, Options{Create: "octocat/game"})
	if record.State != Failed || record.Why != "origin" || record.Repo != "someone/else" || g.made() != 0 {
		t.Errorf("record = %+v", record)
	}
}

// Every way a connection cannot start says why, and nothing is made.
func TestConnect_CannotStart(t *testing.T) {
	gitEnv(t)
	cases := []struct {
		name  string
		setUp func(t *testing.T, dir string, g *github)
		opts  Options
		why   string
	}{
		{"no origin and none asked for", nil, Options{}, "no-origin"},
		{"gh not installed", func(t *testing.T, dir string, g *github) { g.noGh = true }, Options{Create: "octocat/game"}, "gh"},
		{"gh not logged in", func(t *testing.T, dir string, g *github) { g.login = "" }, Options{Create: "octocat/game"}, "login"},
		{"no commit", func(t *testing.T, dir string, g *github) {
			if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
				t.Fatal(err)
			}
			gitOut(t, dir, "init", "--quiet")
		}, Options{Create: "octocat/game"}, "repo"},
		{"no configuration", func(t *testing.T, dir string, g *github) {
			if err := os.Remove(filepath.Join(dir, ".ai", "config.yaml")); err != nil {
				t.Fatal(err)
			}
		}, Options{Create: "octocat/game"}, "config"},
		{"no main here", func(t *testing.T, dir string, g *github) {
			gitOut(t, dir, "checkout", "--quiet", "develop")
			gitOut(t, dir, "branch", "-D", "main")
		}, Options{Create: "octocat/game"}, "branch"},
		{"not a repository's name", nil, Options{Create: "octocat/game/x"}, "error"},
		{"an option for a name", nil, Options{Create: "--public/x"}, "error"},
		{"not an address", nil, Options{Remote: "--upload-pack=evil"}, "error"},
		{"both", nil, Options{Create: "octocat/game", Remote: "https://github.com/octocat/game.git"}, "error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, g := project(t), newGitHub(t)
			if c.setUp != nil {
				c.setUp(t, dir, g)
			}
			record, _ := connectWith(dir, g, c.opts)
			if record.State != Failed || record.Why != c.why || record.Error == "" {
				t.Errorf("record = %+v", record)
			}
			if g.made() != 0 {
				t.Errorf("a repository was made: %v", g.calls)
			}
		})
	}
}

// The record is written whole, and read back.
func TestRecord_WrittenAndRead(t *testing.T) {
	root := t.TempDir()
	record := &Record{PID: 7, State: Working, Step: "push main"}
	for i := range maxLines + 5 {
		record.Say(fmt.Sprintf("line %d", i))
	}
	if err := WriteRecord(root, record); err != nil {
		t.Fatal(err)
	}
	read, err := ReadRecord(root)
	if err != nil {
		t.Fatal(err)
	}
	if read.Step != "push main" || len(read.Lines) != maxLines || read.Lines[0] != "line 5" || read.Pushed == nil || read.Differ == nil || read.Updated.IsZero() {
		t.Errorf("read = %+v", read)
	}
}

func TestCheckRepo(t *testing.T) {
	for name, ok := range map[string]bool{
		"octocat/game": true, "my-org/my.game_2": true, "a/b": true,
		"": false, "octocat": false, "octocat/game/x": false, "-x/game": false, "octocat/game.git": false,
		"octo cat/game": false, "octocat/..": false, "octocat/" + strings.Repeat("x", 101): false,
	} {
		if err := CheckRepo(name); (err == nil) != ok {
			t.Errorf("CheckRepo(%q) = %v", name, err)
		}
	}
}

func TestCheckRemote(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://github.com/octocat/game.git": true, "git@github.com:octocat/game.git": true,
		"ssh://git@github.com/octocat/game": true, "file:///D:/repos/game.git": true,
		"": false, "https://": false, "github.com/octocat/game": false, "--upload-pack=x": false,
		"https://github.com/octo cat/game": false,
	} {
		if err := CheckRemote(url); (err == nil) != ok {
			t.Errorf("CheckRemote(%q) = %v", url, err)
		}
	}
}

func TestRepoOf(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/octocat/game.git":     "octocat/game",
		"https://github.com/octocat/game":         "octocat/game",
		"git@github.com:octocat/game.git":         "octocat/game",
		"ssh://git@github.com/octocat/game.git":   "octocat/game",
		"https://GitHub.com/Octocat/Game/":        "Octocat/Game",
		"https://gitlab.com/octocat/game.git":     "",
		"file:///D:/repos/game.git":               "",
		"https://github.com/octocat/game/sub.git": "",
	} {
		if got := RepoOf(url); got != want {
			t.Errorf("RepoOf(%q) = %q, want %q", url, got, want)
		}
	}
}
