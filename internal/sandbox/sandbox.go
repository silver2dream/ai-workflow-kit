// Package sandbox runs the engine's agents in containers (design.md §5.8,
// "設計（3.3）"): for each run of an agent with tools, a network of its own
// that reaches nothing but the relay, a session of the egress proxy with the
// role's rules and the command-policy hook's answers, and the container's
// mounts and variables. Agents without tools run as they do: they read no
// file and run no command.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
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
	// volume says the lanes' containers have their worktrees in volumes,
	// kept in step with the folders of this computer (work.go); lanes are
	// what the runs of each lane share of that.
	volume  bool
	lanesMu sync.Mutex
	lanes   map[int]*syncLane
	log     func(format string, args ...any)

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
	var err error
	if s.volume, err = worksInVolume(s.goos, os.Getenv(MountEnv)); err != nil {
		return nil, err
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
		// The CLIs' own logins of this computer: read from their files, and
		// a Codex login kept in the system keyring shown by Codex itself.
		s.logins = &egress.HostLogins{
			Renewer:   egress.CLIRenewer{},
			Presenter: &egress.CodexPresenter{CA: ca, CertPath: s.certPath, Settings: agent.CodexLoginSettings},
			// agy's login is in the system's credential store: agy shows
			// it itself (design.md §5.5, 5.2b).
			Agy: &egress.AgyPresenter{CA: ca, CertPath: s.certPath, Root: s.root},
		}
	}
	if s.logins.OnAgyPresent == nil {
		s.logins.OnAgyPresent = func(err error) {
			if err != nil {
				s.log("asked agy to show its login, which failed: %v", err)
				return
			}
			s.log("asked agy to show its login: it is lent to the containers from memory, and written nowhere")
		}
	}
	if s.logins.OnPresent == nil {
		s.logins.OnPresent = func(err error) {
			if err != nil {
				s.log("asked Codex to show the login it keeps in the system keyring, which failed: %v", err)
				return
			}
			s.log("asked Codex to show the login it keeps in the system keyring: it is lent to the containers from memory, and written nowhere")
		}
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
	res := r.Inner.Run(ctx, env)
	// What the agent wrote in the lane's volume is brought to the worktree,
	// however the run ended; what cannot be is the run's failure, and says
	// why to whoever makes the change again.
	if err := box.take(ctx); err != nil {
		r.Sandbox.log("#%d: %v", env.Issue, err)
		said := err.Error()
		if res.Status != agent.StatusOK && res.Error != "" {
			said += " (the " + string(env.Profile.Role) + " itself ended " + string(res.Status) + ": " + res.Error + ")"
		}
		return agent.Result{Status: agent.StatusFailed, Error: said, Usage: res.Usage}
	}
	// The worktree's git pointers are as they were, or the run is not kept:
	// the git of this computer is not run on what an agent made of them.
	if err := box.git.check(); err != nil {
		r.Sandbox.changedPointer(env.Issue, err)
		return agent.Result{Status: agent.StatusFailed, Error: err.Error(), Usage: res.Usage}
	}
	return res
}

// changedPointer records that what ran in a container changed where git
// looks for the worktree's repository.
func (s *Sandbox) changedPointer(issue int, err error) {
	s.log("%v", err)
	guard.Record(s.root, []guard.Verdict{{
		Result: guard.Block, Class: guard.Security, Stage: guard.StageMonitor,
		Rule: pointerRule, Reason: err.Error(),
	}}, issue)
}

// box is what one run's container needs, and what it made.
type box struct {
	container    *agent.Container
	session      *egress.Session
	egress       *container.Egress
	placeholders string
	// checked are the tool calls the container's hook asked this computer
	// about, where the run is held to them (agy's).
	checked checked
	// git is how the container's git sees the worktree, and shields the
	// folder of the files that cover the worktree's git pointers in it.
	git     *gitView
	shields string
	// work is the lane's worktree in a volume, where the container has it
	// there; writes says the container may write in it, and taken that
	// what it wrote was asked for.
	work          *work
	writes, taken bool
}

// volumeOf puts the worktree dir in the lane's volume, where view says the
// container has it there, and says the volume: none where the container has
// the folder itself.
func (b *box) volumeOf(ctx context.Context, s *Sandbox, issue int, dir string, view *gitView, writes bool) (string, error) {
	if view == nil || !view.volume {
		return "", nil
	}
	w, err := s.workOf(ctx, issue, dir, view)
	if err != nil {
		return "", err
	}
	if err := w.put(ctx, writes); err != nil {
		return "", fmt.Errorf("the worktree could not be put in the lane's volume: %w", err)
	}
	b.work, b.writes = w, writes
	return w.volume, nil
}

// take brings what the container wrote in the lane's volume to the
// worktree, once: also when the run was stopped, as a folder of this
// computer would have kept it.
func (b *box) take(ctx context.Context) error {
	if b.work == nil || !b.writes || b.taken {
		return nil
	}
	b.taken = true
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncTimeout)
	defer cancel()
	return b.work.take(ctx)
}

// shieldDir is the folder of the box's shields, made when the first is
// written.
func (b *box) shieldDir() (string, error) {
	if b.shields == "" {
		dir, err := os.MkdirTemp("", "awkit-git-")
		if err != nil {
			return "", err
		}
		b.shields = dir
	}
	return b.shields, nil
}

func (b *box) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// A container that may write and was not taken (it was not made, or
	// its run did not come to the take) writes no more: nothing is taken
	// of it after, and the next put brings the volume back.
	if b.work != nil && b.writes && !b.taken {
		b.taken = true
		b.work.leave()
	}
	if b.egress != nil {
		b.egress.Close(ctx)
	}
	if b.session != nil {
		b.session.Close()
	}
	if b.placeholders != "" {
		os.RemoveAll(b.placeholders)
	}
	if b.shields != "" {
		os.RemoveAll(b.shields)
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
	dispatch, err := s.network(ctx, b, spec, env.Issue, s.hook(env, &b.checked))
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
	if b.git, err = s.gitOf(ctx, env.Dir, b.shieldDir); err != nil {
		return nil, err
	}
	if b.git != nil {
		c.Mounts = append(c.Mounts, b.git.mounts...)
		c.Env = append(c.Env, b.git.env...)
	}
	if c.Work, err = b.volumeOf(ctx, s, env.Issue, env.Dir, b.git, !c.ReadOnly); err != nil {
		return nil, err
	}
	switch p.Backend {
	case agent.ClaudeCode:
		c.Env = append(c.Env, egress.ClaudePlaceholderEnv())
	case agent.Codex:
		if s.logins.CodexLogin() == egress.LoginOpenAI {
			c.Env = append(c.Env, "OPENAI_API_KEY="+egress.Placeholder)
			break
		}
		data, err := s.logins.CodexPlaceholder(ctx, time.Now())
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
	case agent.Agy:
		// agy's folder in the container (design.md §5.5, 5.2b): its agents
		// and settings, a login that is a placeholder, and the hook that
		// asks this computer. agy writes its conversations and log in it;
		// what holds it to the policy it may not change.
		if b.placeholders, err = os.MkdirTemp("", "awkit-agy-"); err != nil {
			return nil, err
		}
		if err := agycli.PrepareContainer(b.placeholders, egress.Placeholder, time.Now()); err != nil {
			return nil, err
		}
		c.Mounts = append(c.Mounts, agent.Mount{Source: b.placeholders, Target: agycli.ContainerDir})
		for _, name := range agycli.ContainerReadOnly {
			c.Mounts = append(c.Mounts, agent.Mount{Source: filepath.Join(b.placeholders, filepath.FromSlash(name)), Target: agycli.ContainerDir + "/" + name, ReadOnly: true})
		}
		c.Env = append(c.Env, agycli.ContainerEnv(container.CAPath)...)
		c.Checked = b.checked.take
	}
	if s.goos == "windows" {
		bound := c.Mounts
		if c.Work == "" {
			bound = append([]agent.Mount{{Source: env.Dir, Target: agent.ContainerWork}}, c.Mounts...)
		}
		for _, m := range bound {
			if m.Volume {
				continue
			}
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
//
// agy's hook gives the call in agy's own words, and each call it asks about
// is kept in calls: the run is held to them when it ends, since agy does not
// always ask (design.md §5.5, 5.2b). A container's agy runs its commands in
// bash.
func (s *Sandbox) hook(env agent.Envelope, calls *checked) egress.HookFunc {
	policy := guard.Policy{Role: env.Profile.GuardRole(), AllowControl: env.AllowControl}
	agy := env.Profile.Backend == agent.Agy
	return func(input []byte) (bool, string) {
		var v guard.Verdict
		if agy {
			var in guard.AgyHookInput
			if v, in = policy.AnswerAgy(input, false); in.ToolCall.Name != "" {
				input, _ := modelcalls.ToolInput(in.ToolCall.Args)
				checked := agycli.Checked{Step: in.Step, Tool: in.ToolCall.Name, Allowed: v.Result != guard.Block, Input: input}
				if !checked.Allowed {
					checked.Why = v.Reason
				}
				calls.add(checked)
			}
		} else {
			v = policy.Answer(input)
		}
		if v.Result != guard.Block {
			return true, ""
		}
		guard.Record(s.root, []guard.Verdict{v}, env.Issue)
		return false, v.Reason + " (" + v.Rule + "). If the task needs it, say so in your answer instead."
	}
}

// checked are the tool calls a container's hook asked this computer about.
type checked struct {
	mu    sync.Mutex
	calls []agycli.Checked
}

func (c *checked) add(call agycli.Checked) {
	c.mu.Lock()
	c.calls = append(c.calls, call)
	c.mu.Unlock()
}

// take gives the calls asked about since the last take: a try of a run is
// held to its own.
func (c *checked) take() []agycli.Checked {
	c.mu.Lock()
	defer c.mu.Unlock()
	calls := c.calls
	c.calls = nil
	return calls
}
