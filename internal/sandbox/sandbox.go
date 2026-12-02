// Package sandbox runs the engine's agents in containers (design.md §5.8,
// "設計（3.3）"): for each run of an agent with tools, a network of its own
// that reaches nothing but the relay, a session of the egress proxy with the
// role's rules and the command-policy hook's answers, and the container's
// mounts and variables. Agents without tools run as they do: they read no
// file and run no command.
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

// Where a container finds the repository's .git and Codex's placeholder.
const (
	containerGit   = "/awkit/git"
	containerCodex = "/awkit/codex"
)

// goos is the system awkit runs on; a variable for tests.
var goos = runtime.GOOS

// What one agent's container may use. Its CPUs are all docker has but one
// (cpuLimits), so that what it runs does not starve the engine and the proxy.
var limits = []string{"--memory", "6g", "--pids-limit", "1024"}

// cpuLimits are the CPUs of a container when docker has ncpu: all but one,
// and nothing said when docker has one or says what is not a number.
func cpuLimits(ncpu string) []string {
	n, err := strconv.Atoi(strings.TrimSpace(ncpu))
	if err != nil || n < 2 {
		return nil
	}
	return []string{"--cpus", strconv.Itoa(n - 1)}
}

// Sandbox is the containers of a project's agents.
type Sandbox struct {
	root     string
	cfg      *config.Config
	docker   container.Docker
	proxy    *egress.Proxy
	logins   *egress.HostLogins
	image    string
	certPath string
	project  string
	host     string
	gateway  bool
	facts    agent.Facts
	limits   []string
	// recorder is the recorder the sandbox made for its proxy, and closes.
	recorder *egress.TraceRecorder
	// goos is the system awkit runs on: on Windows, Docker Desktop mounts
	// no folder deeper than container.DesktopMountDepth.
	goos string
	log  func(format string, args ...any)

	// Replaced in tests.
	git func(ctx context.Context, dir string, args ...string) (string, error)
}

// Options are what a sandbox is made with.
type Options struct {
	Root string
	Cfg  *config.Config
	// Docker is the docker it asks; nil is the docker on PATH.
	Docker container.Docker
	// Recorder is where the proxy says what it did; nil writes to the
	// event stream of the process.
	Recorder egress.Recorder
	// Logins are what the proxy puts in; nil borrows this computer's CLIs'.
	Logins *egress.HostLogins
	// Log says what the sandbox does; nil says nothing.
	Log func(format string, args ...any)
}

// New makes the sandbox of a project: its image must be built, docker must
// answer, and the proxy's authority is loaded. What earlier awkits that died
// left behind is removed.
func New(ctx context.Context, o Options) (*Sandbox, error) {
	s := &Sandbox{root: o.Root, cfg: o.Cfg, docker: o.Docker, logins: o.Logins, log: o.Log, git: runGit, goos: goos}
	if s.docker == nil {
		s.docker = container.CLI{}
	}
	if s.log == nil {
		s.log = func(string, ...any) {}
	}
	if s.goos == "windows" {
		if err := container.CheckProjectDepth(o.Root); err != nil {
			return nil, err
		}
	}
	plan, err := container.PlanOf(o.Root, o.Cfg)
	if err != nil {
		return nil, err
	}
	built, err := container.Exists(ctx, s.docker, plan.Image)
	if err != nil {
		return nil, fmt.Errorf("docker does not answer, and container mode needs it: %w", err)
	}
	if !built {
		return nil, fmt.Errorf("the agent image %s is not built: awkit image build builds it", plan.Image)
	}
	s.image = plan.Image
	if s.facts, err = probe(ctx, s.docker, s.image); err != nil {
		return nil, err
	}
	dir, err := egress.Dir()
	if err != nil {
		return nil, err
	}
	ca, err := egress.LoadCA(dir, nil)
	if err != nil {
		return nil, err
	}
	s.certPath = filepath.Join(dir, "ca-cert.pem")
	if err := os.WriteFile(s.certPath, ca.CertPEM(), 0o644); err != nil {
		return nil, fmt.Errorf("write the egress authority's certificate: %w", err)
	}
	if s.logins == nil {
		s.logins = &egress.HostLogins{Renewer: egress.CLIRenewer{}}
	}
	if s.logins.OnRenew == nil {
		s.logins.OnRenew = func(backend string, err error) {
			if err != nil {
				s.log("asked %s's CLI to renew its login, which failed: %v", backend, err)
				return
			}
			s.log("asked %s's CLI to renew its login", backend)
		}
	}
	recorder := o.Recorder
	if recorder == nil {
		s.recorder = &egress.TraceRecorder{}
		recorder = s.recorder
	}
	s.proxy = &egress.Proxy{CA: ca, Logins: s.logins, Recorder: recorder}
	s.project = container.ProjectKey(o.Root)
	if removed, err := container.SweepEgress(ctx, s.docker, s.project, kickoff.ProcessAlive); err != nil {
		s.log("what earlier dispatches left behind was not all removed: %v", err)
	} else if len(removed) > 0 {
		s.log("removed %d container(s) and network(s) an earlier awkit left behind", len(removed))
	}
	if s.host, s.gateway, err = container.ProxyHost(ctx, s.docker); err != nil {
		return nil, err
	}
	ncpu, _ := s.docker.Output(ctx, "info", "--format", "{{.NCPU}}")
	s.limits = append(append([]string{}, limits...), cpuLimits(ncpu)...)
	return s, nil
}

// Close closes the files the sandbox's proxy opened for its events, once
// its agents are done.
func (s *Sandbox) Close() error {
	if s.recorder != nil {
		return s.recorder.Close()
	}
	return nil
}

// Image is the image the agents run in.
func (s *Sandbox) Image() string { return s.image }

// probe asks the image's CLIs what they support: a container runs the
// image's CLI, whose version is the image's.
func probe(ctx context.Context, d container.Docker, image string) (agent.Facts, error) {
	const mark = "--- awkit ---"
	script := strings.Join([]string{"claude --help", "echo '" + mark + "'", "claude --version", "echo '" + mark + "'", "codex --help", "codex exec --help"}, "; ")
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := d.Output(ctx, "run", "--rm", "--network", "none", "--user", "1000:1000", "--entrypoint", "bash", image, "-c", script)
	if err != nil {
		return agent.Facts{}, fmt.Errorf("the agent image's CLIs could not be asked what they support: %w", err)
	}
	parts := strings.SplitN(out, mark, 3)
	if len(parts) != 3 {
		return agent.Facts{}, errors.New("the agent image's CLIs did not say what they support")
	}
	return agent.Facts{ClaudeHelp: parts[0], ClaudeVersion: strings.TrimSpace(parts[1]), CodexHelp: parts[2]}, nil
}

// Runner runs the agents with tools in containers, and the others as Inner
// does.
type Runner struct {
	Inner interface {
		Run(ctx context.Context, env agent.Envelope) agent.Result
	}
	Sandbox *Sandbox
}

// Run runs one agent.
func (r *Runner) Run(ctx context.Context, env agent.Envelope) agent.Result {
	if env.Profile.Tools == agent.NoTools || r.Sandbox == nil {
		return r.Inner.Run(ctx, env)
	}
	box, err := r.Sandbox.open(ctx, env)
	if err != nil {
		return agent.Result{Status: agent.StatusFailed, Error: "the " + string(env.Profile.Role) + "'s container could not be made: " + err.Error()}
	}
	defer box.close()
	env.Container = box.container
	return r.Inner.Run(ctx, env)
}

// box is what one run's container needs, and what it made.
type box struct {
	container    *agent.Container
	session      *egress.Session
	egress       *container.Egress
	placeholders string
}

func (b *box) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if b.egress != nil {
		b.egress.Close(ctx)
	}
	if b.session != nil {
		b.session.Close()
	}
	if b.placeholders != "" {
		os.RemoveAll(b.placeholders)
	}
}

// open makes a run's container ready: its network and relay, the proxy's
// session with the role's rules and hook, and the container's mounts and
// variables. What it made is removed again when a step fails.
func (s *Sandbox) open(ctx context.Context, env agent.Envelope) (_ *box, err error) {
	b := &box{}
	defer func() {
		if err != nil {
			b.close()
		}
	}()
	p := env.Profile
	spec := egress.Spec{Role: string(p.Role), Backend: p.Backend, CodexLogin: s.logins.CodexLogin()}
	dispatch, err := s.network(ctx, b, spec, env.Issue, s.hook(env))
	if err != nil {
		return nil, err
	}

	c := &agent.Container{
		Image: s.image, Network: b.egress.Network, Name: "awkit-agent-" + dispatch,
		Labels:   s.labels(),
		ReadOnly: p.Tools == agent.ReadTools,
		Mounts:   []agent.Mount{{Source: s.certPath, Target: container.CAPath, ReadOnly: true}},
		Env:      container.AgentEnv(),
		Limits:   s.limits,
		Facts:    s.facts,
	}
	// A role that runs commands or changes files builds and tests: the
	// toolchains' caches are the lane's volume (the root is read only).
	if p.Tools == agent.ShellTools || p.Tools == agent.EditTools {
		volume, err := s.cache(ctx, env.Issue)
		if err != nil {
			return nil, err
		}
		c.Mounts = append(c.Mounts, agent.Mount{Source: volume, Target: container.Cache, Volume: true})
	}
	gitMount, gitEnv, err := s.gitOf(ctx, env.Dir)
	if err != nil {
		return nil, err
	}
	if gitMount != nil {
		c.Mounts = append(c.Mounts, *gitMount)
	}
	c.Env = append(c.Env, gitEnv...)
	switch p.Backend {
	case agent.ClaudeCode:
		c.Env = append(c.Env, egress.ClaudePlaceholderEnv())
	case agent.Codex:
		if s.logins.CodexLogin() == egress.LoginOpenAI {
			c.Env = append(c.Env, "OPENAI_API_KEY="+egress.Placeholder)
			break
		}
		data, err := s.logins.CodexPlaceholder(time.Now())
		if err != nil {
			return nil, err
		}
		if b.placeholders, err = os.MkdirTemp("", "awkit-codex-"); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(b.placeholders, "auth.json"), data, 0o600); err != nil {
			return nil, err
		}
		c.Mounts = append(c.Mounts, agent.Mount{Source: b.placeholders, Target: containerCodex})
		c.Env = append(c.Env, "CODEX_HOME="+containerCodex)
	}
	if s.goos == "windows" {
		for _, m := range append([]agent.Mount{{Source: env.Dir, Target: agent.ContainerWork}}, c.Mounts...) {
			if err := container.CheckMountDepth("the folder for "+m.Target, m.Source); err != nil {
				return nil, err
			}
		}
	}
	b.container = c
	return b, nil
}

// network opens what a dispatch's container needs to reach anything: the
// proxy's session with the spec's rules (and hook, when the container has
// one), the dispatch's network and its relay, which is tried before it is
// used. They are b's to close. It says the dispatch's id.
func (s *Sandbox) network(ctx context.Context, b *box, spec egress.Spec, issue int, hook egress.HookFunc) (string, error) {
	policy := egress.PolicyFor(egress.ProjectSpec(s.root, s.cfg, spec))
	var relay atomic.Value
	var accept func(net.Addr) bool
	if s.gateway {
		accept = func(a net.Addr) bool {
			ip, _ := relay.Load().(net.IP)
			tcp, ok := a.(*net.TCPAddr)
			return ok && ip != nil && ip.Equal(tcp.IP)
		}
	}
	var err error
	if b.session, err = s.proxy.Open(net.JoinHostPort(s.host, "0"), accept, policy, egress.Dispatch{StateRoot: s.root, Issue: issue}); err != nil {
		return "", err
	}
	if hook != nil {
		b.session.SetHook(hook)
	}
	port := b.session.Addr().(*net.TCPAddr).Port
	dispatch := container.DispatchID(s.project)
	if b.egress, err = container.OpenEgress(ctx, s.docker, container.EgressOptions{
		Project: s.project, Dispatch: dispatch, Owner: os.Getpid(), Image: s.image,
		ProxyHost: s.host, ProxyPort: port, AddGateway: s.gateway,
	}); err != nil {
		return "", err
	}
	if s.gateway {
		ip, err := b.egress.RelayAddress(ctx)
		if err != nil {
			return "", err
		}
		relay.Store(ip)
	}
	if err := b.egress.Check(ctx, port); err != nil {
		return "", err
	}
	return dispatch, nil
}

// labels are what the sandbox's containers carry: the project, and this
// awkit, whose leftovers a later one removes once it is gone.
func (s *Sandbox) labels() []string {
	return []string{container.LabelProject + "=" + s.project, fmt.Sprintf("%s=%d", container.LabelOwner, os.Getpid())}
}

// hook answers the container's command-policy hook with the role's policy,
// as `awkit guard tool` does for an agent on this computer, and records what
// it refuses.
func (s *Sandbox) hook(env agent.Envelope) egress.HookFunc {
	policy := guard.Policy{Role: env.Profile.GuardRole(), Protected: env.Protected, AllowControl: env.AllowControl}
	return func(input []byte) (bool, string) {
		v := policy.Answer(input)
		if v.Result != guard.Block {
			return true, ""
		}
		guard.Record(s.root, []guard.Verdict{v}, env.Issue)
		return false, v.Reason + " (" + v.Rule + "). If the task needs it, say so in your answer instead."
	}
}

// gitOf is how git in the container sees the worktree: the repository's
// .git mounted read only (the agent changes neither its settings nor its
// hooks, and commits nothing: the engine does), the worktree's own git
// folder in it, and the line-ending settings of the repository, without
// which a Windows checkout's every line reads as changed.
func (s *Sandbox) gitOf(ctx context.Context, dir string) (*agent.Mount, []string, error) {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	common, gitDir := dotGit, containerGit
	if !info.IsDir() {
		data, err := os.ReadFile(dotGit)
		if err != nil {
			return nil, nil, err
		}
		own := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
		if !filepath.IsAbs(own) {
			own = filepath.Join(dir, own)
		}
		link, err := os.ReadFile(filepath.Join(own, "commondir"))
		if err != nil {
			return nil, nil, fmt.Errorf("the worktree's git folder names no repository: %w", err)
		}
		common = filepath.Clean(strings.TrimSpace(string(link)))
		if !filepath.IsAbs(common) {
			common = filepath.Clean(filepath.Join(own, common))
		}
		rel, err := filepath.Rel(common, own)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, nil, fmt.Errorf("the worktree's git folder %s is not in its repository's %s", own, common)
		}
		gitDir = containerGit + "/" + filepath.ToSlash(rel)
	}
	settings := []string{"safe.directory=*"}
	for _, key := range []string{"core.autocrlf", "core.eol"} {
		if v, err := s.git(ctx, dir, "config", "--get", key); err == nil && strings.TrimSpace(v) != "" {
			settings = append(settings, key+"="+strings.TrimSpace(v))
		}
	}
	env := []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + agent.ContainerWork, "GIT_OPTIONAL_LOCKS=0", fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(settings))}
	for i, kv := range settings {
		k, v, _ := strings.Cut(kv, "=")
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, k), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, v))
	}
	return &agent.Mount{Source: common, Target: containerGit, ReadOnly: true}, env, nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	err := cmd.Run()
	return out.String(), err
}
