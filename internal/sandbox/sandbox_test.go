package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// fakeDocker answers as docker would, and runs nothing: what a run prints
// and how it ends is run's, when it is given.
type fakeDocker struct {
	calls [][]string
	built bool
	fail  map[string]error
	run   func(ctx context.Context, out io.Writer, args []string) error
	// created are the arguments of the last container made; what docker
	// says of it is what was asked, or that with tamper done to it.
	created []string
	tamper  func(inspect string) string
}

func (d *fakeDocker) Run(ctx context.Context, _ io.Reader, out io.Writer, args ...string) error {
	d.calls = append(d.calls, args)
	if d.run != nil {
		return d.run(ctx, out, args)
	}
	return nil
}

func (d *fakeDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	key := args[0]
	if len(args) > 1 && (args[0] == "network" || args[0] == "image") {
		key += " " + args[1]
	}
	if slices.Contains(args, "--network") && slices.Contains(args, "none") {
		key = "probe"
	}
	if err := d.fail[key]; err != nil {
		return "", err
	}
	switch key {
	case "create":
		d.created = args
		return "0123abcd\n", nil
	case "inspect":
		out, err := container.FakeInspect(d.created)
		if err == nil && d.tamper != nil {
			out = d.tamper(out)
		}
		return out, err
	case "image ls":
		if d.built {
			return "sha256:abc\n", nil
		}
		return "", nil
	case "probe":
		return "Usage: claude\n  --print\n  --json-schema <s>\n dontAsk\n--- awkit ---\n2.1.332 (Claude Code)\n--- awkit ---\ncodex --output-schema --json\n", nil
	case "info":
		if slices.Contains(args, "{{.NCPU}}") {
			return "8\n", nil
		}
		return "Docker Desktop\n", nil
	}
	return "", nil
}

func (d *fakeDocker) said() string {
	var lines []string
	for _, c := range d.calls {
		lines = append(lines, strings.Join(c, " "))
	}
	return strings.Join(lines, "\n")
}

// project is a project of one Go repo, its image's authority in a folder of
// the test's.
func project(t *testing.T) (string, *config.Config) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".ai"), 0o755)
	os.WriteFile(layout.Config(root), []byte("version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\n"), 0o644)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(egress.DirEnv, filepath.Join(t.TempDir(), "egress"))
	// The folder of this computer, on every system: the tests of a worktree
	// in a volume ask for one (work_test.go).
	if os.Getenv(MountEnv) == "" {
		t.Setenv(MountEnv, mountBind)
	}
	return root, cfg
}

// logins is a computer whose Codex is signed in with ChatGPT, or with a key.
func logins(t *testing.T, chatgpt bool) *egress.HostLogins {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	auth := map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-real"}
	if chatgpt {
		auth = map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": "real-secret", "account_id": "acct-1"}}
	}
	data, _ := json.Marshal(auth)
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), data, 0o600)
	return &egress.HostLogins{Home: home, Getenv: func(string) string { return "" }}
}

func TestNew(t *testing.T) {
	root, cfg := project(t)
	if _, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{}}); err == nil || !strings.Contains(err.Error(), "awkit image build") {
		t.Fatalf("an image not built: %v", err)
	}
	if _, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true, fail: map[string]error{"probe": errors.New("boom")}}}); err == nil {
		t.Fatal("an image whose CLIs cannot be asked")
	}
	if _, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{fail: map[string]error{"image ls": errors.New("cannot connect")}}}); err == nil || !strings.Contains(err.Error(), "docker does not answer") {
		t.Fatalf("docker down: %v", err)
	}
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.Image(), "awkit-agent:") || s.facts.ClaudeVersion != "2.1.332 (Claude Code)" || !strings.Contains(s.facts.CodexHelp, "--output-schema") || !strings.Contains(s.facts.ClaudeHelp, "--json-schema") {
		t.Fatalf("the sandbox: %+v", s.facts)
	}
	if !strings.Contains(d.said(), "ps --all --filter label=awkit.project=") {
		t.Fatal("what earlier awkits left was not looked for")
	}
	if _, err := os.Stat(s.certPath); err != nil {
		t.Fatalf("the authority's certificate: %v", err)
	}

	// What its proxy records goes to the project's files, which Close
	// closes: on Windows an open file cannot be removed.
	s.proxy.Recorder.Connection(egress.Dispatch{StateRoot: root, Issue: 7}, egress.Connection{Role: "reviewer", Host: "example.com"})
	events, _ := filepath.Glob(filepath.Join(root, ".ai", "state", "events", "*.jsonl"))
	if len(events) == 0 {
		t.Fatal("the proxy recorded nothing")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, ".ai", "state", "events")); err != nil {
		t.Fatalf("the proxy's files are still open: %v", err)
	}
}

// git runs git in a folder, and says what it printed.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// worktree makes the project at root a repository, when it is none yet,
// whose line endings are Windows', and a worktree of it: as the engine's
// lanes are. It says the repository (root) and the worktree.
func worktree(t *testing.T, root string) (repo, wt string) {
	t.Helper()
	repo, wt = root, filepath.Join(t.TempDir(), "wt")
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		git(t, repo, "init", "-q", "-b", "develop")
		git(t, repo, "config", "user.email", "t@example.invalid")
		git(t, repo, "config", "user.name", "t")
		git(t, repo, "config", "core.autocrlf", "true")
		os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
		git(t, repo, "add", "a.txt")
		git(t, repo, "commit", "-q", "-m", "first")
	}
	git(t, repo, "worktree", "add", "-q", "-b", "feat/"+filepath.Base(filepath.Dir(wt)), wt)
	return repo, wt
}

// captured is the envelope the inner runner was given.
type captured struct {
	envs []agent.Envelope
	// during runs while the agent would: its container's network and
	// session are there.
	during func(env agent.Envelope)
}

func (c *captured) Run(_ context.Context, env agent.Envelope) agent.Result {
	c.envs = append(c.envs, env)
	if c.during != nil {
		c.during(env)
	}
	if env.Container != nil {
		for _, m := range env.Container.Mounts {
			if m.Volume {
				continue
			}
			if _, err := os.Stat(m.Source); err != nil {
				return agent.Result{Status: agent.StatusFailed, Error: "a mount is not there while the agent runs: " + m.Source}
			}
		}
	}
	return agent.Result{Status: agent.StatusOK}
}

func envOf(c *agent.Container) map[string]string {
	env := map[string]string{}
	for _, kv := range c.Env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	return env
}

func TestRunner_TheReviewer(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	repo, wt := worktree(t, root)
	inner := &captured{}
	r := &Runner{Inner: inner, Sandbox: s}
	res := r.Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusOK {
		t.Fatalf("result %+v", res)
	}
	c := inner.envs[0].Container
	if c == nil || c.Image != s.Image() || !c.ReadOnly || !strings.HasPrefix(c.Network, "awkit-net-") || !strings.HasPrefix(c.Name, "awkit-agent-") {
		t.Fatalf("container %+v", c)
	}
	if c.Facts.ClaudeVersion == "" {
		t.Fatal("the run was not told what the image's CLIs support")
	}
	// Its memory, processes and CPUs are held: all of docker's 8 CPUs but one.
	if !slices.Equal(c.Limits, []string{"--memory", "6g", "--pids-limit", "1024", "--cpus", "7"}) {
		t.Fatalf("the container's limits: %v", c.Limits)
	}
	ca := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == container.CAPath })
	if ca < 0 || !c.Mounts[ca].ReadOnly || c.Mounts[ca].Source != s.certPath {
		t.Fatalf("the authority is not mounted read only: %+v", c.Mounts)
	}
	gitMount := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == containerGit })
	if gitMount < 0 || !c.Mounts[gitMount].ReadOnly || !sameDir(t, c.Mounts[gitMount].Source, filepath.Join(repo, ".git")) {
		t.Fatalf("the repository's .git: %+v", c.Mounts)
	}
	env := envOf(c)
	want := map[string]string{
		"GIT_DIR": "/awkit/git/worktrees/wt", "GIT_WORK_TREE": "/work", "GIT_OPTIONAL_LOCKS": "0", "GIT_CONFIG_COUNT": "2",
		"GIT_CONFIG_KEY_0": "safe.directory", "GIT_CONFIG_VALUE_0": "*", "GIT_CONFIG_KEY_1": "core.autocrlf", "GIT_CONFIG_VALUE_1": "true",
		"CLAUDE_CODE_OAUTH_TOKEN": egress.Placeholder, "HTTPS_PROXY": "http://egress:3128", "SSL_CERT_FILE": "/etc/awkit/ca.pem",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	said := d.said()
	for _, step := range []string{"network create --internal", "run --detach --name awkit-relay-", "network connect --alias egress", "exec awkit-relay-", "rm --force awkit-relay-", "network rm awkit-net-"} {
		if !strings.Contains(said, step) {
			t.Fatalf("the run lacks %q:\n%s", step, said)
		}
	}
	if strings.Index(said, "network rm") < strings.Index(said, "exec awkit-relay-") {
		t.Fatal("the network was removed before the run")
	}
}

func TestRunner_CodexsPlaceholders(t *testing.T) {
	root, cfg := project(t)
	_, wt := worktree(t, root)
	for _, chatgpt := range []bool{true, false} {
		s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, chatgpt)})
		if err != nil {
			t.Fatal(err)
		}
		inner := &captured{}
		resolver := agent.Defaults(agent.Resolver, agent.Profile{Backend: agent.Codex})
		resolver.Backend = agent.Codex
		if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: resolver, Dir: wt, StateRoot: root}); res.Status != agent.StatusOK {
			t.Fatalf("chatgpt %v: %+v", chatgpt, res)
		}
		c := inner.envs[0].Container
		env := envOf(c)
		if c.ReadOnly {
			t.Fatal("the resolver's worktree is read only")
		}
		if chatgpt {
			i := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == containerCodex })
			if i < 0 || env["CODEX_HOME"] != containerCodex || env["OPENAI_API_KEY"] != "" {
				t.Fatalf("Codex with ChatGPT: %+v %v", c.Mounts, env)
			}
			if _, err := os.Stat(c.Mounts[i].Source); !os.IsNotExist(err) {
				t.Fatal("Codex's placeholder was left after the run")
			}
		} else if env["OPENAI_API_KEY"] != egress.Placeholder || env["CODEX_HOME"] != "" {
			t.Fatalf("Codex with a key: %v", env)
		}
	}
}

func TestRunner_NoToolsAndFailures(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	inner := &captured{}
	before := len(d.calls)
	(&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Triage, agent.Profile{})})
	if inner.envs[0].Container != nil || len(d.calls) != before {
		t.Fatal("a role with no tools was put in a container")
	}
	d.fail = map[string]error{"network create": errors.New("boom")}
	inner = &captured{}
	_, wt := worktree(t, root)
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "container could not be made") || len(inner.envs) != 0 {
		t.Fatalf("a network not made: %+v", res)
	}
	d.fail = map[string]error{"exec": errors.New("connection refused")}
	res = (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "cannot reach the egress proxy") {
		t.Fatalf("a relay that cannot reach the proxy: %+v", res)
	}
	if !strings.Contains(d.said(), "network rm") {
		t.Fatal("a run that failed left its network")
	}
}

// deeper is a folder below dir, made, more folders down than Docker Desktop
// on Windows mounts.
func deeper(t *testing.T, dir string, than int) string {
	t.Helper()
	for container.MountDepth(dir) <= than {
		dir = filepath.Join(dir, "d")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// On Windows, a folder deeper than Docker Desktop mounts stops the run before
// its container, saying what to do; elsewhere it does not.
func TestRunner_TooDeepOnWindows(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	s.goos = "windows"
	deep := deeper(t, t.TempDir(), container.DesktopMountDepth)
	inner := &captured{}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: deep, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "Docker Desktop on Windows mounts none more than 16") || !strings.Contains(res.Error, "/work") || len(inner.envs) != 0 {
		t.Fatalf("a worktree too deep: %+v", res)
	}
	if !strings.Contains(d.said(), "network rm awkit-net-") {
		t.Fatal("what the run made was left")
	}
	_, wt := worktree(t, root)
	if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: root}); res.Status != agent.StatusOK {
		t.Fatalf("a worktree Docker Desktop mounts: %+v", res)
	}
	s.goos = "linux"
	if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: deep, Issue: 7, StateRoot: root}); res.Status != agent.StatusOK {
		t.Fatalf("a deep worktree off Windows: %+v", res)
	}

	// A project whose worktrees would be too deep does not start on Windows.
	was := goos
	goos = "windows"
	t.Cleanup(func() { goos = was })
	deepRoot := deeper(t, t.TempDir(), container.DesktopMountDepth-2)
	if _, err := New(t.Context(), Options{Root: deepRoot, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, true)}); err == nil || !strings.Contains(err.Error(), "move the project to a folder at most 14") {
		t.Fatalf("a project too deep: %v", err)
	}
}

// sameDir says whether two paths name one folder: on Windows a temp folder
// may be named in its short form (RUNNER~1) and git names it in its long.
func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// relayPort is the port the relay docker was asked to start carries to.
func relayPort(t *testing.T, d *fakeDocker) string {
	t.Helper()
	for _, call := range d.calls {
		for _, arg := range call {
			if strings.HasPrefix(arg, "TCP:") {
				return arg[strings.LastIndex(arg, ":")+1:]
			}
		}
	}
	t.Fatalf("no relay was started:\n%s", d.said())
	return ""
}

// While the agent runs, its dispatch's session answers its hook with the
// role's policy: what may be read is let through, what holds credentials
// is not.
func TestRunner_TheSessionAnswersTheHook(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	var answers []string
	inner := &captured{during: func(agent.Envelope) {
		port := relayPort(t, d)
		for _, body := range []string{
			`{"tool_name":"Read","tool_input":{"file_path":"/work/a.txt"}}`,
			`{"tool_name":"Read","tool_input":{"file_path":"/work/.netrc"}}`,
		} {
			resp, err := http.Post("http://127.0.0.1:"+port+egress.HookPath, "application/json", strings.NewReader(body))
			if err != nil {
				t.Errorf("the hook could not be asked: %v", err)
				return
			}
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			answers = append(answers, string(data))
		}
	}}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusOK || len(answers) != 2 {
		t.Fatalf("result %+v, answers %q", res, answers)
	}
	if !strings.Contains(answers[0], `"allow":true`) {
		t.Fatalf("a read of the worktree: %s", answers[0])
	}
	if !strings.Contains(answers[1], `"allow":false`) || !strings.Contains(answers[1], "credentials") {
		t.Fatalf("a read of credentials: %s", answers[1])
	}
}

func TestHook(t *testing.T) {
	root, cfg := project(t)
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	answer := s.hook(agent.Envelope{Profile: agent.Defaults(agent.Resolver, agent.Profile{}), Issue: 9}, &checked{})
	if allow, _ := answer([]byte(`{"tool_name":"Read","tool_input":{"file_path":"/work/a.go"}}`)); !allow {
		t.Fatal("a read was refused")
	}
	allow, reason := answer([]byte(`{"tool_name":"Bash","tool_input":{"command":"git push origin develop"}}`))
	if allow || !strings.Contains(reason, "tool-policy/1") {
		t.Fatalf("a push: %v %q", allow, reason)
	}
	data, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", "guard.jsonl"))
	if err != nil || !strings.Contains(string(data), "tool-policy/1") || !strings.Contains(string(data), `"issue_id":9`) {
		t.Fatalf("the refused call was not recorded: %s %v", data, err)
	}
}

func TestCPULimits(t *testing.T) {
	for ncpu, want := range map[string][]string{
		"8\n": {"--cpus", "7"}, "2": {"--cpus", "1"}, "1": nil, "0": nil, "": nil, "Docker Desktop": nil, "-4": nil,
	} {
		if got := cpuLimits(ncpu); !slices.Equal(got, want) {
			t.Errorf("cpuLimits(%q) = %v, want %v", ncpu, got, want)
		}
	}
}

// A role on agy has its container given agy's folder (design.md §5.5,
// "設計（5.2b）"): a placeholder for its login, the hook that asks this
// computer, what holds it to the policy read only; it is told to keep its
// login in that folder's file and to trust the proxy's authority. The
// session answers its hook in agy's words, and keeps the calls it was asked
// about for the run to be held to. The folder goes with the run.
func TestRunner_AgysContainer(t *testing.T) {
	root, cfg := project(t)
	_, wt := worktree(t, root)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	var login, script, hooks string
	var answers []string
	var taken [][]agycli.Checked
	inner := &captured{during: func(env agent.Envelope) {
		c := env.Container
		i := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == agycli.ContainerDir })
		if i < 0 {
			return
		}
		read := func(name string) string {
			data, _ := os.ReadFile(filepath.Join(c.Mounts[i].Source, filepath.FromSlash(name)))
			return string(data)
		}
		login, script, hooks = read(agycli.LoginFile), read("hook.js"), read("config/hooks.json")
		// What the container's hook would ask, of the dispatch's session.
		ask := func(body string) {
			resp, err := http.Post("http://127.0.0.1:"+relayPort(t, d)+egress.HookPath, "application/json", strings.NewReader(body))
			if err != nil {
				t.Errorf("the hook could not be asked: %v", err)
				return
			}
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			answers = append(answers, string(data))
		}
		ask(`{"toolCall":{"name":"write_file","args":{"Path":"/work/a.go"}},"cwd":"/work","stepIdx":2}`)
		ask(`{"toolCall":{"name":"run_command","args":{"CommandLine":"git push origin develop"}},"cwd":"/work","stepIdx":4}`)
		ask(`not agy's`)
		taken = append(taken, c.Checked(), c.Checked())
	}}
	p, err := agent.Resolve(agent.Implementer, agent.Profile{Backend: agent.Codex}, agent.Override{Backend: agent.Agy})
	if err != nil {
		t.Fatal(err)
	}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: p, Dir: wt, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusOK {
		t.Fatalf("result %+v", res)
	}
	c := inner.envs[0].Container
	env := envOf(c)
	if env["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] != "1" || env["AGY_CA_CERT"] != container.CAPath || env["AGY_CLI_DISABLE_AUTO_UPDATE"] != "true" || env["CLAUDE_CODE_OAUTH_TOKEN"] != "" || env["CODEX_HOME"] != "" {
		t.Errorf("what agy is told: %v", env)
	}
	folder := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == agycli.ContainerDir })
	if folder < 0 || c.Mounts[folder].ReadOnly {
		t.Fatalf("agy's folder: %+v", c.Mounts)
	}
	for _, name := range agycli.ContainerReadOnly {
		i := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == agycli.ContainerDir+"/"+name })
		if i < 0 || !c.Mounts[i].ReadOnly || c.Mounts[i].Source != filepath.Join(c.Mounts[folder].Source, filepath.FromSlash(name)) {
			t.Errorf("%s is not mounted read only: %+v", name, c.Mounts)
		}
	}
	if !strings.Contains(login, `"access_token":"`+egress.Placeholder+`"`) || strings.Contains(login, "ya29") || script != agycli.RemoteHookScript || !strings.Contains(hooks, agycli.ContainerHookCommand) {
		t.Errorf("the folder: login %s, hooks %s", login, hooks)
	}
	if _, err := os.Stat(c.Mounts[folder].Source); !os.IsNotExist(err) {
		t.Error("agy's folder was left after the run")
	}
	if len(answers) != 3 || !strings.Contains(answers[0], `"allow":true`) || !strings.Contains(answers[1], `"allow":false`) || !strings.Contains(answers[1], "tool-policy/1#git-push") || !strings.Contains(answers[2], `"allow":false`) {
		t.Fatalf("the hook's answers: %q", answers)
	}
	// The calls asked about, once: the two that were read, with what each
	// was given and why the refused one was.
	if len(taken) != 2 || len(taken[0]) != 2 || len(taken[1]) != 0 {
		t.Fatalf("the calls kept: %+v", taken)
	}
	if c := taken[0][0]; c.Step != 2 || c.Tool != "write_file" || !c.Allowed || c.Input["path"] == "" || c.Why != "" {
		t.Errorf("the write kept: %+v", c)
	}
	if c := taken[0][1]; c.Step != 4 || c.Tool != "run_command" || c.Allowed || !strings.Contains(c.Input["command"], "git push") || c.Why == "" {
		t.Errorf("the push kept: %+v", c)
	}
	verdicts, _ := os.ReadFile(filepath.Join(root, ".ai", "state", "events", "guard.jsonl"))
	if !strings.Contains(string(verdicts), "implementer agy run_command") || !strings.Contains(string(verdicts), `"issue_id":7`) {
		t.Errorf("the refusal on record:\n%s", verdicts)
	}
	// A role on Claude Code has none of it, and its hook is read as Claude
	// Code's.
	inner = &captured{}
	(&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 8, StateRoot: root})
	c = inner.envs[0].Container
	if slices.ContainsFunc(c.Mounts, func(m agent.Mount) bool { return strings.HasPrefix(m.Target, agycli.ContainerDir) }) || envOf(c)["AGY_CA_CERT"] != "" || c.Checked != nil {
		t.Errorf("a Claude Code container has agy's: %+v", c)
	}
	var calls checked
	claude := s.hook(agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Issue: 8}, &calls)
	if allow, _ := claude([]byte(`{"tool_name":"Read","tool_input":{"file_path":"/work/a.go"}}`)); !allow || len(calls.take()) != 0 {
		t.Error("Claude Code's hook")
	}
	if allow, _ := claude([]byte(`{"toolCall":{"name":"read_file","args":{"Path":"/work/a.go"}}}`)); allow {
		t.Error("agy's words were read on Claude Code's hook")
	}
}

// The sandbox of this computer has agy show its login to the proxy's
// authority.
func TestNew_AgyShowsItsLogin(t *testing.T) {
	root, cfg := project(t)
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := s.logins.Agy.(*egress.AgyPresenter)
	if !ok || p.CA == nil || p.CertPath != s.certPath || s.logins.OnAgyPresent == nil {
		t.Errorf("agy's presenter: %+v", s.logins.Agy)
	}
}
