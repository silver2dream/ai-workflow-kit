package workbench

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	awkit "github.com/silver2dream/ai-workflow-kit"
	"github.com/silver2dream/ai-workflow-kit/internal/connect"
	"github.com/silver2dream/ai-workflow-kit/internal/install"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// newGit gives a test a git of its own: no global or system settings, a
// known person making the commits, and no repository above its folders.
func newGit(t *testing.T) {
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
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(filepath.Dir(empty)))
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "Tester"}, {"GIT_AUTHOR_EMAIL", "tester@example.invalid"}, {"GIT_COMMITTER_NAME", "Tester"}, {"GIT_COMMITTER_EMAIL", "tester@example.invalid"}} {
		t.Setenv(kv[0], kv[1])
	}
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// startedWork is what a workbench was asked to start.
type startedWork struct {
	root string
	args []string
	log  string
}

// newWorkbench is a workbench that sets projects up with the real kit, on a
// computer with the tools named, gh logged in as octocat, and work started
// in a list.
func newWorkbench(t *testing.T, tools ...string) (*Server, *[]startedWork) {
	t.Helper()
	var started []startedWork
	s, err := New(Options{
		Store:   NewStore(filepath.Join(t.TempDir(), "workbench.json")),
		Version: "v9.9.9",
		Kit:     awkit.KitFS,
		LookPath: func(program string) (string, error) {
			if slices.Contains(tools, program) {
				return "/usr/bin/" + program, nil
			}
			return "", exec.ErrNotFound
		},
		GitHubUser: func(context.Context) (string, error) { return "octocat", nil },
		Spawn: func(root string, args []string, log string) (int, error) {
			started = append(started, startedWork{root, args, log})
			return 4242, nil
		},
		Alive: func(pid int, _ time.Time) bool { return pid == 4242 },
	})
	if err != nil {
		t.Fatal(err)
	}
	s.port = 4747
	return s, &started
}

func inspect(t *testing.T, s *Server, path string) FolderView {
	t.Helper()
	w := do(t, s, http.MethodPost, "/api/new/inspect", `{"path":`+quote(path)+`}`)
	if w.Code != http.StatusOK {
		t.Fatalf("inspect %s: %d %s", path, w.Code, w.Body)
	}
	return decode[FolderView](t, w)
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// committedRepo makes a repository in dir with a commit on branch.
func committedRepo(t *testing.T, dir, branch string) {
	t.Helper()
	write(t, dir, "README.md", "a game\n")
	gitT(t, dir, "init", "--quiet", "--initial-branch="+branch)
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "--quiet", "-m", "start")
}

// What the workbench sees in each kind of folder, and what it refuses.
func TestInspectFolder(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "codex", "gh")
	base := t.TempDir()
	at := func(name string) string { return filepath.Join(base, name) }

	t.Run("a folder that is not there yet", func(t *testing.T) {
		v := inspect(t, s, at("tennis"))
		want := NewDefaults{Name: "tennis", Preset: "generic", Implementer: "codex", Integration: "develop", Release: "main"}
		if v.Refused != "" || v.Exists || !v.Empty || v.Git != nil || v.Defaults != want || !v.Tools.Codex || v.Tools.Claude || !v.Tools.Gh {
			t.Errorf("view = %+v", v)
		}
		if len(v.Presets) != 2 || v.Presets[0].Name != "generic" || v.Presets[0].Skeleton || v.Presets[1].Name != "godot-go" || !v.Presets[1].Skeleton || len(v.Presets[1].Repos) != 2 {
			t.Errorf("presets = %+v", v.Presets)
		}
	})
	t.Run("an empty folder", func(t *testing.T) {
		if err := os.Mkdir(at("empty"), 0o755); err != nil {
			t.Fatal(err)
		}
		if v := inspect(t, s, at("empty")); v.Refused != "" || !v.Exists || !v.Empty {
			t.Errorf("view = %+v", v)
		}
	})
	t.Run("a repository on main", func(t *testing.T) {
		dir := at("repo")
		committedRepo(t, dir, "main")
		gitT(t, dir, "remote", "add", "origin", "git@github.com:octocat/repo.git")
		write(t, dir, "notes.txt", "x\n")
		v := inspect(t, s, dir)
		if v.Refused != "" || v.Git == nil || !v.Git.Commit || v.Git.Branch != "main" || !v.Git.Dirty || v.Git.Repo != "octocat/repo" || !slices.Equal(v.Git.Branches, []string{"main"}) {
			t.Fatalf("view = %+v, git %+v", v, v.Git)
		}
		// One trunk, as `awkit init` would find it.
		if v.Defaults.Integration != "main" || v.Defaults.Release != "main" {
			t.Errorf("defaults = %+v", v.Defaults)
		}
	})
	t.Run("a project set up and committed", func(t *testing.T) {
		dir := at("ready")
		write(t, dir, ".ai/config.yaml", testConfig)
		committedRepo(t, dir, "main")
		gitT(t, dir, "branch", "develop")
		v := inspect(t, s, dir)
		if !v.AWK || !v.Ready || v.Refused != "" || v.Defaults.Name != "rally" || v.Branches == nil || v.Branches.Integration != "develop" {
			t.Errorf("view = %+v", v)
		}
	})
	t.Run("a project set up and not committed", func(t *testing.T) {
		dir := at("inited")
		write(t, dir, ".ai/config.yaml", testConfig)
		if v := inspect(t, s, dir); !v.AWK || v.Ready || v.Refused != "" || v.Git != nil {
			t.Errorf("view = %+v", v)
		}
	})
	t.Run("listed", func(t *testing.T) {
		dir := at("listed")
		write(t, dir, ".ai/config.yaml", testConfig)
		if _, err := s.AddProject(dir); err != nil {
			t.Fatal(err)
		}
		if v := inspect(t, s, dir); v.Listed != projectID(dir) {
			t.Errorf("view = %+v", v)
		}
	})

	refused := map[string]func() string{
		"path":   func() string { return "relative/game" },
		"parent": func() string { return filepath.Join(at("nowhere"), "game") },
		"file": func() string {
			write(t, base, "a-file", "x")
			return at("a-file")
		},
		"files": func() string {
			write(t, at("files"), "secret.env", "TOKEN=x\n")
			return at("files")
		},
		"old": func() string {
			write(t, at("old"), layout.OldConfigFile, "version: 1\n")
			return at("old")
		},
		"config": func() string {
			write(t, at("broken"), layout.ConfigFile, "git: [not, a, mapping\n")
			return at("broken")
		},
		"inside": func() string {
			committedRepo(t, at("outer"), "main")
			return filepath.Join(at("outer"), "game")
		},
		"branch": func() string {
			dir := at("feature")
			committedRepo(t, dir, "main")
			gitT(t, dir, "checkout", "--quiet", "-b", "feat/login")
			return dir
		},
		"detached": func() string {
			dir := at("detached")
			committedRepo(t, dir, "main")
			gitT(t, dir, "checkout", "--quiet", "--detach")
			return dir
		},
	}
	for code, setUp := range refused {
		t.Run("refused: "+code, func(t *testing.T) {
			if v := inspect(t, s, setUp()); v.Refused != code || v.Problem == "" {
				t.Errorf("view = %+v", v)
			}
		})
	}
	// A folder `awkit init` set up, with a file of the person's beside AWK's.
	t.Run("refused: files, beside AWK's", func(t *testing.T) {
		dir := at("inited-and-more")
		write(t, dir, ".ai/config.yaml", testConfig)
		write(t, dir, "notes/plan.md", "x\n")
		if v := inspect(t, s, dir); v.Refused != "files" || !strings.Contains(v.Problem, "notes/plan.md") {
			t.Errorf("view = %+v", v)
		}
	})
	// A folder inside a repository, there already.
	t.Run("refused: inside, there", func(t *testing.T) {
		dir := filepath.Join(at("outer"), "there")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if v := inspect(t, s, dir); v.Refused != "inside" {
			t.Errorf("view = %+v", v)
		}
	})
}

const newForm = `{"path":%q,"name":"Tennis Arena","preset":"godot-go","skeleton":false,"implementer":"claude-code","integration":"develop","release":"main","decided":{"backend":"Go 1.27, net/http","frontend":"  "},"contract":"backend/api/proto/"}`

func newBody(path string) string {
	return strings.Replace(newForm, "%q", quote(path), 1)
}

// From a folder that is not there to a project in the list: AWK's files as
// the form said, a repository with only them committed on main, develop made
// from it. Asked again, it is only added.
func TestNewProject_FromNothing(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "claude")
	root := filepath.Join(t.TempDir(), "tennis")

	w := do(t, s, http.MethodPost, "/api/new", newBody(root))
	if w.Code != http.StatusOK {
		t.Fatalf("new: %d %s", w.Code, w.Body)
	}
	result := decode[NewResult](t, w)
	if !result.Wrote || result.Git == nil || !result.Git.Initialized || result.Git.Created != "develop" || result.Project.Name != "Tennis Arena" || result.Project.ID != projectID(root) {
		t.Fatalf("result = %+v", result)
	}
	config, err := os.ReadFile(layout.Config(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Tennis Arena", "integration_branch: \"develop\"", "release_branch: \"main\"", "claude-code"} {
		if !strings.Contains(string(config), want) {
			t.Errorf("the configuration lacks %q:\n%s", want, config)
		}
	}
	rules, _ := os.ReadFile(filepath.Join(root, ".claude", "rules", "backend.md"))
	if !strings.Contains(string(rules), "Go 1.27, net/http") || !strings.Contains(string(rules), "backend/api/proto") {
		t.Errorf("what was decided is not in the backend's rule:\n%s", rules)
	}
	// The folder is on the integration branch: what the settings page
	// changes reaches it there.
	if head := gitT(t, root, "symbolic-ref", "--short", "HEAD"); head != "develop" {
		t.Errorf("HEAD is %s", head)
	}
	if gitT(t, root, "rev-parse", "develop") != gitT(t, root, "rev-parse", "main") {
		t.Error("develop is not main")
	}
	if status := gitT(t, root, "status", "--porcelain"); status != "" {
		t.Errorf("not everything AWK wrote was committed:\n%s", status)
	}
	if _, err := os.Stat(filepath.Join(root, "backend")); err == nil {
		t.Error("the skeleton was written without being asked for")
	}
	settings, _ := s.opts.Store.Load()
	if _, ok := findProject(settings, projectID(root)); !ok {
		t.Error("the project is not in the list")
	}

	again := do(t, s, http.MethodPost, "/api/new", `{"path":`+quote(root)+`}`)
	if again.Code != http.StatusOK {
		t.Fatalf("again: %d %s", again.Code, again.Body)
	}
	if r := decode[NewResult](t, again); r.Wrote || r.Git != nil {
		t.Errorf("again = %+v", r)
	}
	if n := gitT(t, root, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("%s commits", n)
	}
}

// A project with its skeleton: the skeleton's files are committed with
// AWK's.
func TestNewProject_WithTheSkeleton(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "codex")
	root := filepath.Join(t.TempDir(), "arena")
	body := strings.Replace(strings.Replace(newBody(root), `"skeleton":false`, `"skeleton":true`, 1), `"Tennis Arena"`, `"arena"`, 1)
	w := do(t, s, http.MethodPost, "/api/new", body)
	if w.Code != http.StatusOK {
		t.Fatalf("new: %d %s", w.Code, w.Body)
	}
	tracked := gitT(t, root, "ls-files")
	if !strings.Contains(tracked, "backend/") || !strings.Contains(tracked, "frontend/") {
		t.Errorf("the skeleton was not committed:\n%s", tracked)
	}
	if status := gitT(t, root, "status", "--porcelain"); status != "" {
		t.Errorf("left out of the commit:\n%s", status)
	}
}

// A folder `awkit init` set up and nobody committed: git is set up for it,
// the configuration as it is.
func TestNewProject_AnInitedFolder(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "codex")
	root := filepath.Join(t.TempDir(), "rally")
	if _, err := install.Install(awkit.KitFS, mkdir(t, root), install.Options{Preset: "godot-go", Scaffold: true, Branches: install.Branches{Integration: "develop", Release: "main"}}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(layout.Config(root))
	w := do(t, s, http.MethodPost, "/api/new", `{"path":`+quote(root)+`,"preset":"godot-go"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("new: %d %s", w.Code, w.Body)
	}
	result := decode[NewResult](t, w)
	if result.Wrote || result.Git == nil || !result.Git.Initialized || !slices.Contains(result.Git.Committed, layout.ConfigFile) || !slices.Contains(result.Git.Committed, "backend/go.mod") {
		t.Errorf("result = %+v", result)
	}
	if after, _ := os.ReadFile(layout.Config(root)); string(after) != string(before) {
		t.Error("the configuration was written again")
	}
	if status := gitT(t, root, "status", "--porcelain"); status != "" {
		t.Errorf("left out of the commit:\n%s", status)
	}
}

func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// What the form says wrong is refused before anything is written.
func TestNewProject_Invalid(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "codex")
	base := t.TempDir()
	noDecided := `"decided":{"backend":"Go 1.27, net/http","frontend":"  "},"contract":"backend/api/proto/"`
	for name, change := range map[string][][2]string{
		"no name":           {{`"name":"Tennis Arena"`, `"name":"  "`}},
		"a name with a $":   {{`"name":"Tennis Arena"`, `"name":"a$b"`}},
		"no such preset":    {{`"preset":"godot-go"`, `"preset":"unity"`}},
		"no such writer":    {{`"implementer":"claude-code"`, `"implementer":"gpt"`}},
		"no branch":         {{`"integration":"develop"`, `"integration":""`}},
		"an option":         {{`"release":"main"`, `"release":"-f"`}},
		"a repo not there":  {{`"frontend":"  "`, `"server":"x"`}},
		"no room":           {{`"skeleton":false`, `"skeleton":true`}},
		"a contract of one": {{`"preset":"godot-go"`, `"preset":"generic"`}, {noDecided, `"contract":"api/"`}},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(base, strings.ReplaceAll(name, " ", "-"))
			if name == "no room" {
				// The skeleton's folder is there already: it has no room.
				write(t, root, "backend/main.go", "package main\n")
				gitT(t, root, "init", "--quiet", "--initial-branch=main")
			}
			body := newBody(root)
			for _, c := range change {
				if strings.Count(body, c[0]) != 1 {
					t.Fatalf("%q is not in the form once", c[0])
				}
				body = strings.Replace(body, c[0], c[1], 1)
			}
			w := do(t, s, http.MethodPost, "/api/new", body)
			if w.Code == http.StatusBadRequest && strings.Contains(w.Body.String(), "cannot be read") {
				t.Fatalf("the body is not a form: %s", body)
			}
			if w.Code != http.StatusUnprocessableEntity || decode[map[string]string](t, w)["code"] != "invalid" {
				t.Errorf("%d %s", w.Code, w.Body)
			}
			if _, err := os.Stat(layout.Config(root)); err == nil {
				t.Error("the configuration was written")
			}
			if name != "no room" {
				if _, err := os.Stat(root); err == nil {
					t.Error("the folder was made")
				}
			}
		})
	}
}

// A folder the workbench will not set up is refused with why, and nothing
// is written.
func TestNewProject_Refused(t *testing.T) {
	newGit(t)
	s, _ := newWorkbench(t, "codex")
	root := filepath.Join(t.TempDir(), "files")
	write(t, root, "secret.env", "TOKEN=x\n")
	w := do(t, s, http.MethodPost, "/api/new", newBody(root))
	if w.Code != http.StatusConflict || decode[map[string]string](t, w)["code"] != "files" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(layout.Config(root)); err == nil {
		t.Error("the configuration was written")
	}
}

// git that does not know who is committing: said as such, and the files
// written stay for the next try.
func TestNewProject_NoIdentity(t *testing.T) {
	newGit(t)
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.useConfigOnly")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	s, _ := newWorkbench(t, "codex")
	root := filepath.Join(t.TempDir(), "tennis")
	w := do(t, s, http.MethodPost, "/api/new", newBody(root))
	if w.Code != http.StatusConflict || decode[map[string]string](t, w)["code"] != "identity" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if v := inspect(t, s, root); !v.AWK || v.Ready || v.Refused != "" {
		t.Errorf("after: %+v", v)
	}
	settings, _ := s.opts.Store.Load()
	if _, ok := findProject(settings, projectID(root)); ok {
		t.Error("a project git could not take was added")
	}
}

// Who gh is logged in as.
func TestGitHubAPI(t *testing.T) {
	s, _ := newWorkbench(t, "gh")
	if v := decode[GitHubView](t, do(t, s, http.MethodGet, "/api/github", "")); !v.Installed || v.User != "octocat" || v.Problem != "" {
		t.Errorf("view = %+v", v)
	}
	s.opts.GitHubUser = func(context.Context) (string, error) {
		return "", errors.New("gh is not logged in to GitHub (gh auth login)")
	}
	if v := decode[GitHubView](t, do(t, s, http.MethodGet, "/api/github", "")); v.User != "" || v.Problem == "" {
		t.Errorf("not logged in = %+v", v)
	}
	without, _ := newWorkbench(t)
	if v := decode[GitHubView](t, do(t, without, http.MethodGet, "/api/github", "")); v.Installed {
		t.Errorf("without gh = %+v", v)
	}
}

// Putting a project on GitHub: a repository is made only when the page
// confirms it by its name; one connection at a time; where it is, read back.
func TestConnectAPI(t *testing.T) {
	newGit(t)
	s, started := newWorkbench(t, "gh")
	root := newProject(t)
	gitT(t, root, "init", "--quiet", "--initial-branch=main")
	if _, err := s.AddProject(root); err != nil {
		t.Fatal(err)
	}
	base := "/api/projects/" + projectID(root) + "/connect"

	for _, c := range []struct{ body, code string }{
		{`{"create":"octocat/rally"}`, "confirm"},
		{`{"create":"octocat/rally","confirm":"octocat/rall"}`, "confirm"},
		{`{"create":"octocat/rally","confirm":"Octocat/rally"}`, "confirm"},
		{`{"create":"--public","confirm":"--public"}`, "invalid"},
		{`{"remote":"--upload-pack=x"}`, "invalid"},
		{`{"create":"octocat/rally","confirm":"octocat/rally","remote":"https://github.com/octocat/rally.git"}`, "invalid"},
	} {
		w := do(t, s, http.MethodPost, base, c.body)
		if w.Code != http.StatusBadRequest || decode[map[string]string](t, w)["code"] != c.code {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body)
		}
	}
	if len(*started) != 0 {
		t.Fatalf("started without a confirmation: %v", *started)
	}

	if w := do(t, s, http.MethodPost, base, `{"create":"octocat/rally","confirm":"octocat/rally"}`); w.Code != http.StatusAccepted {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	got := (*started)[0]
	if want := []string{"connect", "--create", "octocat/rally", "--state-root", root}; got.root != root || !slices.Equal(got.args, want) || got.log != filepath.Join(connect.Dir(root), connect.LogFile) {
		t.Errorf("started %+v", got)
	}

	// The process at work writes where it is; a second one is refused.
	if err := connect.WriteRecord(root, &connect.Record{PID: 4242, State: connect.Working, Step: "push main"}); err != nil {
		t.Fatal(err)
	}
	if w := do(t, s, http.MethodPost, base, `{}`); w.Code != http.StatusConflict || decode[map[string]string](t, w)["code"] != "busy" {
		t.Errorf("a second one: %d %s", w.Code, w.Body)
	}
	view := decode[ConnectView](t, do(t, s, http.MethodGet, base, ""))
	if view.Record == nil || view.Record.Step != "push main" || view.Integration != "develop" || view.Release != "main" || view.Origin != "" {
		t.Errorf("view = %+v", view)
	}

	// Its process gone without a word: it stopped, and can be done again.
	if err := connect.WriteRecord(root, &connect.Record{PID: 1, State: connect.Working, Step: "push develop"}); err != nil {
		t.Fatal(err)
	}
	if view := decode[ConnectView](t, do(t, s, http.MethodGet, base, "")); view.Record.State != connectStopped || view.Record.Error == "" {
		t.Errorf("stopped = %+v", view.Record)
	}
	gitT(t, root, "remote", "add", "origin", "https://github.com/octocat/rally.git")
	if w := do(t, s, http.MethodPost, base, `{}`); w.Code != http.StatusAccepted {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
	if got := (*started)[1].args; !slices.Equal(got, []string{"connect", "--state-root", root}) {
		t.Errorf("again started %v", got)
	}
	// The record of the one before is gone: until its process writes, the
	// new one is starting, by its pid.
	if view := decode[ConnectView](t, do(t, s, http.MethodGet, base, "")); view.Repo != "octocat/rally" || view.Record == nil || view.Record.PID != 4242 || view.Record.State != connect.Working || view.Record.Step != "check" {
		t.Errorf("view = %+v, record %+v", view, view.Record)
	}
	// One whose process ended before it wrote has stopped.
	s.opts.Alive = func(int, time.Time) bool { return false }
	if view := decode[ConnectView](t, do(t, s, http.MethodGet, base, "")); view.Record.State != connectStopped {
		t.Errorf("a process gone before it wrote: %+v", view.Record)
	}
	// A record the process wrote first is not written over.
	if err := connect.WriteRecord(root, &connect.Record{PID: 7, State: connect.Done, Step: "done"}); err != nil {
		t.Fatal(err)
	}
	startingRecord(root, 4242, time.Now())
	if record, _ := connect.ReadRecord(root); record.PID != 7 || record.State != connect.Done {
		t.Errorf("the process's record was written over: %+v", record)
	}
}

// The page hears of a connection as it goes.
func TestStream_Connect(t *testing.T) {
	root := t.TempDir()
	var area area
	for _, a := range areas {
		if a.name == "connect" {
			area = a
		}
	}
	if area.name == "" {
		t.Fatal("no connect area")
	}
	before, status := fingerprint(root, area), fingerprint(root, areas[0])
	if err := connect.WriteRecord(root, &connect.Record{State: connect.Working, Step: "check"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if fingerprint(root, area) == before {
		t.Error("a connection's record did not change the connect area")
	}
	if fingerprint(root, areas[0]) != status {
		t.Error("a connection's record changed the run's status")
	}
}
