package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

func usageGuardEgress() {
	fmt.Fprint(os.Stderr, `Run the egress proxy the agents' containers go through, by itself

Usage:
  awkit guard egress serve [options]
  awkit guard egress try [options] [--work <dir>] -- <command> [args...]

serve listens on this computer with the rules of one dispatch and prints
each connection when it ends: what it reached, what was refused and why.
Point a client at it with HTTPS_PROXY and have it trust the proxy's
authority, whose certificate it writes next to the authority.

try runs a command in the project's agent image the way a dispatch's
container runs: on a network of its own that reaches nothing but the
proxy, as the agent user, holding placeholders instead of logins. It prints
each connection, and ends with the command's exit status. "Why does this
package not install?" is what it is for. The image must be built (awkit
image build).

Options:
  --role <role>          implementer, reviewer, resolver, triage, interpreter,
                         judge, distiller or verify (default implementer)
  --backend <backend>    claude-code, codex or agy (default claude-code; none
                         for verify)
  --codex-login <kind>   chatgpt or api-key: how Codex is signed in (default:
                         as it is on this computer)
  --source <host>        A package source of the project's own, read only
                         (repeatable)
  --module-host <host>   A host Go modules may come from, besides the usual
                         ones and those of the project's go.sum (repeatable)
  --state-root <dir>     The project (default: the repository of the current
                         folder)

serve only:
  --listen <address>     Where to listen (default 127.0.0.1:0, a free port)
  --placeholders <dir>   Write there what a CLI holds instead of a login, for
                         a client to be pointed at the proxy: codex/auth.json
                         (CODEX_HOME=<dir>/codex) when Codex is signed in with
                         ChatGPT; Claude Code takes CLAUDE_CODE_OAUTH_TOKEN=
                         awkit-placeholder

try only:
  --work <dir>           A folder mounted at /work, writable (default none)

The engine runs this proxy itself for each dispatch in container mode.
`)
}

func cmdGuardEgress(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			return cmdGuardEgressServe(args[1:])
		case "try":
			return cmdGuardEgressTry(args[1:])
		case "--help", "-h":
			usageGuardEgress()
			return 0
		}
	}
	usageGuardEgress()
	return 2
}

// egressFlags are the flags serve and try share.
type egressFlags struct {
	role, backend, codexLogin, stateRoot *string
	sources, moduleHosts                 stringList
}

func newEgressFlags(name string) (*flag.FlagSet, *egressFlags) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageGuardEgress
	f := &egressFlags{
		role:       fs.String("role", "implementer", ""),
		backend:    fs.String("backend", "", ""),
		codexLogin: fs.String("codex-login", "", ""),
		stateRoot:  fs.String("state-root", "", ""),
	}
	fs.Var(&f.sources, "source", "")
	fs.Var(&f.moduleHosts, "module-host", "")
	return fs, f
}

// egressSetup is what serve and try make of their flags: the dispatch's
// rules, the logins, the authority.
type egressSetup struct {
	root     string
	cfg      *config.Config
	spec     egress.Spec
	policy   egress.Policy
	logins   *egress.HostLogins
	ca       *egress.CA
	certPath string
}

// setupEgress makes the setup of the flags, or says why not and the exit
// status.
func setupEgress(f *egressFlags) (*egressSetup, int) {
	s := &egressSetup{logins: loginHost()}
	codexLogin := *f.codexLogin
	if codexLogin == "" {
		codexLogin = "chatgpt"
		if s.logins.CodexLogin() == egress.LoginOpenAI {
			codexLogin = "api-key"
		}
	}
	spec, err := egressSpec(*f.role, *f.backend, codexLogin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return nil, 2
	}
	spec.Sources = f.sources
	spec.ModuleHosts = f.moduleHosts
	s.root = *f.stateRoot
	if s.root == "" {
		cwd, _ := os.Getwd()
		s.root = guard.ProjectRoot(cwd)
	}
	if s.cfg, err = config.Load(s.root); err == nil {
		spec = egress.ProjectSpec(s.root, s.cfg, spec)
	} else {
		fmt.Fprintf(os.Stderr, "awkit guard egress: the project's configuration was not read (%v); no package sources of its languages are allowed\n", err)
	}
	s.spec, s.policy = spec, egress.PolicyFor(spec)
	dir, err := egress.Dir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return nil, 1
	}
	if s.ca, err = egress.LoadCA(dir, nil); err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return nil, 1
	}
	s.certPath = filepath.Join(dir, "ca-cert.pem")
	if err := os.WriteFile(s.certPath, s.ca.CertPEM(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: write the authority's certificate: "+err.Error())
		return nil, 1
	}
	// A Codex login kept in the system keyring is shown by Codex to a proxy
	// that shows it this authority's certificates.
	if p, ok := s.logins.Presenter.(*egress.CodexPresenter); ok {
		p.CA, p.CertPath = s.ca, s.certPath
	}
	// agy's login is shown by agy the same way (design.md §5.5, 5.2b).
	if s.logins.Agy == nil {
		s.logins.Agy = &egress.AgyPresenter{CA: s.ca, CertPath: s.certPath}
	}
	return s, 0
}

// proxy is the setup's proxy, which says each connection to out.
func (s *egressSetup) proxy(out io.Writer, prefix string) (*egress.Proxy, *printRecorder) {
	recorder := &printRecorder{out: out, prefix: prefix, next: &egress.TraceRecorder{}}
	s.logins.Renewer = egress.CLIRenewer{}
	s.logins.OnRenew = func(backend string, err error) {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		if err != nil {
			fmt.Fprintf(recorder.out, "%sasked %s to renew its login, which failed: %v\n", prefix, backendName(backend), err)
			return
		}
		fmt.Fprintf(recorder.out, "%sasked %s to renew its login\n", prefix, backendName(backend))
	}
	s.logins.OnAgyPresent = func(err error) {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		if err != nil {
			fmt.Fprintf(recorder.out, "%sasked agy to show its login, which failed: %v\n", prefix, err)
			return
		}
		fmt.Fprintf(recorder.out, "%sasked agy to show its login (kept in memory only)\n", prefix)
	}
	return &egress.Proxy{CA: s.ca, Logins: s.logins, Recorder: recorder}, recorder
}

func cmdGuardEgressServe(args []string) int {
	fs, f := newEgressFlags("guard egress serve")
	listen := fs.String("listen", "127.0.0.1:0", "")
	placeholders := fs.String("placeholders", "", "")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	s, code := setupEgress(f)
	if s == nil {
		return code
	}
	proxy, recorder := s.proxy(os.Stdout, "")
	defer recorder.next.Close()
	session, err := proxy.Open(*listen, nil, s.policy, egress.Dispatch{StateRoot: s.root})
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return 1
	}
	addr := session.Addr().String()
	who := s.spec.Role
	if s.spec.Backend != "" {
		who += " (" + s.spec.Backend + ")"
	}
	fmt.Printf("The egress proxy of the %s listens on %s.\n", who, addr)
	fmt.Printf("Allowed: %s\n", strings.Join(s.policy.Hosts(), ", "))
	fmt.Printf("Point a client at it with HTTPS_PROXY=http://%s and have it trust\n  %s\n", addr, s.certPath)
	fmt.Println("  (SSL_CERT_FILE, NODE_EXTRA_CA_CERTS, CODEX_CA_CERTIFICATE, REQUESTS_CA_BUNDLE, PIP_CERT; curl --cacert).")
	fmt.Println("The logins it puts in are borrowed from this computer's CLIs:")
	ctxStatus, cancelStatus := context.WithTimeout(context.Background(), 30*time.Second)
	for _, st := range s.logins.Status(ctxStatus) {
		fmt.Println("  " + loginLine(st, time.Now()))
	}
	cancelStatus()
	if *placeholders != "" {
		if err := writePlaceholders(*placeholders, s.logins, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
			session.Close()
			return 1
		}
		fmt.Printf("A client holds placeholders, not logins: %s (Claude Code: %s)\n", *placeholders, egress.ClaudePlaceholderEnv())
	}
	fmt.Println("Each connection is printed when it ends. Ctrl-C stops.")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
	session.Close()
	return 0
}

// egressDocker is the docker try asks; a test gives its own.
var egressDocker container.Docker = container.CLI{}

func cmdGuardEgressTry(args []string) int {
	fs, f := newEgressFlags("guard egress try")
	work := fs.String("work", "", "")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(os.Stderr, "awkit guard egress try: name the command to run, after --")
		return 2
	}
	s, code := setupEgress(f)
	if s == nil {
		return code
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, "awkit guard egress try: "+format+"\n", a...)
		return 1
	}
	if s.cfg == nil {
		return fail("the project's configuration is needed for its image")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	d := egressDocker
	plan, err := container.PlanOf(s.root, s.cfg)
	if err != nil {
		return fail("%v", err)
	}
	if built, err := container.Exists(ctx, d, plan.Image); err != nil {
		return fail("%v", err)
	} else if !built {
		return fail("%s is not built: awkit image build builds it", plan.Image)
	}
	project := container.ProjectKey(s.root)
	if removed, err := container.SweepEgress(ctx, d, project, kickoff.ProcessAlive); err != nil {
		fmt.Fprintf(os.Stderr, "awkit guard egress try: what earlier dispatches left behind was not all removed: %v\n", err)
	} else if len(removed) > 0 {
		fmt.Printf("egress: removed %d container(s) and network(s) an earlier awkit left behind\n", len(removed))
	}
	host, addGateway, err := container.ProxyHost(ctx, d)
	if err != nil {
		return fail("%v", err)
	}

	proxy, recorder := s.proxy(os.Stdout, "egress: ")
	defer recorder.next.Close()
	var relay atomic.Value // net.IP, where docker other than Docker Desktop has the relay
	var accept func(net.Addr) bool
	if addGateway {
		accept = func(a net.Addr) bool {
			ip, _ := relay.Load().(net.IP)
			tcp, ok := a.(*net.TCPAddr)
			return ok && ip != nil && ip.Equal(tcp.IP)
		}
	}
	session, err := proxy.Open(net.JoinHostPort(host, "0"), accept, s.policy, egress.Dispatch{StateRoot: s.root})
	if err != nil {
		return fail("%v", err)
	}
	defer session.Close()
	dispatch := container.DispatchID(project)
	cleanup := context.WithoutCancel(ctx)
	egressNet, err := container.OpenEgress(ctx, d, container.EgressOptions{
		Project: project, Dispatch: dispatch, Owner: os.Getpid(), Image: plan.Image,
		ProxyHost: host, ProxyPort: session.Addr().(*net.TCPAddr).Port, AddGateway: addGateway,
	})
	if err != nil {
		return fail("%v", err)
	}
	defer egressNet.Close(cleanup)
	if addGateway {
		ip, err := egressNet.RelayAddress(ctx)
		if err != nil {
			return fail("%v", err)
		}
		relay.Store(ip)
	}
	if err := egressNet.Check(ctx, session.Addr().(*net.TCPAddr).Port); err != nil {
		return fail("%v", err)
	}

	run, err := tryArgs(s, dispatch, project, egressNet.Network, plan.Image, *work, command)
	if err != nil {
		return fail("%v", err)
	}
	defer os.RemoveAll(run.placeholders)
	fmt.Printf("egress: %s runs %s in %s on its own network; allowed: %s\n", s.spec.Role, strings.Join(command, " "), plan.Image, strings.Join(s.policy.Hosts(), ", "))
	err = d.Run(ctx, nil, os.Stdout, run.args...)
	d.Output(cleanup, "rm", "--force", run.name)
	egressNet.Close(cleanup)
	session.Close()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitCode()
	}
	return fail("%v", err)
}

// tryRun is the docker run of a try, and what it made to run it.
type tryRun struct {
	name, placeholders string
	args               []string
}

// tryArgs is the docker run of a try: the agent user, no Linux capability,
// the dispatch's network, the proxy's authority, and placeholders instead of
// the backend's login.
func tryArgs(s *egressSetup, dispatch, project, network, image, work string, command []string) (*tryRun, error) {
	r := &tryRun{name: "awkit-try-" + dispatch}
	dir, err := os.MkdirTemp("", "awkit-placeholders-")
	if err != nil {
		return nil, err
	}
	r.placeholders = dir
	r.args = []string{"run", "--rm", "--name", r.name,
		"--label", container.LabelProject + "=" + project,
		"--label", fmt.Sprintf("%s=%d", container.LabelOwner, os.Getpid()),
		"--network", network,
		"--user", "1000:1000",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "1024",
		"--mount", "type=bind,source=" + s.certPath + ",target=" + container.CAPath + ",readonly",
	}
	env := container.AgentEnv()
	switch s.spec.Backend {
	case "claude-code":
		env = append(env, egress.ClaudePlaceholderEnv())
	case "codex":
		if s.spec.CodexLogin == egress.LoginChatGPT {
			if err := writePlaceholders(dir, s.logins, time.Now()); err != nil {
				os.RemoveAll(dir)
				return nil, err
			}
			r.args = append(r.args, "--mount", "type=bind,source="+filepath.Join(dir, "codex")+",target=/awkit/codex")
			env = append(env, "CODEX_HOME=/awkit/codex")
		} else {
			env = append(env, "OPENAI_API_KEY="+egress.Placeholder)
		}
	case egress.BackendAgy:
		// agy's folder with a placeholder for its login. Its hook asks the
		// proxy, which answers no hook of a try: a tool call is refused.
		folder := filepath.Join(dir, "agy")
		if err := agycli.PrepareContainer(folder, egress.Placeholder, time.Now()); err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		r.args = append(r.args, "--mount", "type=bind,source="+folder+",target="+agycli.ContainerDir)
		env = append(env, agycli.ContainerEnv(container.CAPath)...)
	}
	if work != "" {
		abs, err := filepath.Abs(work)
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		r.args = append(r.args, "--mount", "type=bind,source="+abs+",target=/work")
	}
	for _, kv := range env {
		r.args = append(r.args, "--env", kv)
	}
	r.args = append(append(r.args, image), command...)
	return r, nil
}

// writePlaceholders writes what a CLI pointed at the proxy holds instead of a
// login: Codex's auth.json, when Codex is signed in with ChatGPT here.
func writePlaceholders(dir string, logins *egress.HostLogins, now time.Time) error {
	if logins.CodexLogin() != egress.LoginChatGPT {
		return nil
	}
	data, err := logins.CodexPlaceholder(context.Background(), now)
	if err != nil {
		return fmt.Errorf("Codex's placeholder: %w", err)
	}
	codex := filepath.Join(dir, "codex")
	if err := os.MkdirAll(codex, 0o700); err != nil {
		return fmt.Errorf("Codex's placeholder: %w", err)
	}
	return os.WriteFile(filepath.Join(codex, "auth.json"), data, 0o600)
}

// egressSpec checks the flags of a dispatch's spec.
func egressSpec(role, backend, codexLogin string) (egress.Spec, error) {
	roles := []string{"implementer", "reviewer", "resolver", "triage", "interpreter", "judge", "distiller", egress.RoleVerify}
	if !slices.Contains(roles, role) {
		return egress.Spec{}, fmt.Errorf("unknown role %q (one of %s)", role, strings.Join(roles, ", "))
	}
	if role == egress.RoleVerify {
		if backend != "" {
			return egress.Spec{}, fmt.Errorf("the verify container runs no agent, so it has no backend")
		}
	} else {
		if backend == "" {
			backend = "claude-code"
		}
		if backend != "claude-code" && backend != "codex" && backend != egress.BackendAgy {
			return egress.Spec{}, fmt.Errorf("unknown backend %q (claude-code, codex or agy)", backend)
		}
	}
	login := egress.LoginChatGPT
	switch codexLogin {
	case "chatgpt":
	case "api-key":
		login = egress.LoginOpenAI
	default:
		return egress.Spec{}, fmt.Errorf("unknown Codex login %q (chatgpt or api-key)", codexLogin)
	}
	return egress.Spec{Role: role, Backend: backend, CodexLogin: login}, nil
}

// printRecorder prints each connection as it ends, and records it where the
// proxy's events go.
type printRecorder struct {
	out    io.Writer
	prefix string
	next   *egress.TraceRecorder
	mu     sync.Mutex
}

func (p *printRecorder) Connection(d egress.Dispatch, c egress.Connection) {
	p.next.Connection(d, c)
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.out, p.prefix+connectionLine(c))
	for _, r := range c.Refused {
		word := "refused"
		if r.Background {
			word = "skipped"
		}
		fmt.Fprintf(p.out, "%s    %s %s %s: %s (%s)\n", p.prefix, word, r.Method, r.Path, r.Reason, r.Rule)
	}
	if c.RefusedMore > 0 {
		fmt.Fprintf(p.out, "%s    and %d more refused\n", p.prefix, c.RefusedMore)
	}
}

func (p *printRecorder) Verdict(d egress.Dispatch, v guard.Verdict) { p.next.Verdict(d, v) }

// connectionLine is a connection in one line.
func connectionLine(c egress.Connection) string {
	host := c.Host
	if host == "" {
		host = "(no host)"
	}
	if !c.Allowed {
		return fmt.Sprintf("refused %s: %s", host, c.Reason)
	}
	line := fmt.Sprintf("ok      %s: %d request(s), %s up, %s down, %.1fs", host, c.Requests, byteWords(c.Up), byteWords(c.Down), c.Seconds)
	if len(c.Statuses) > 0 {
		var codes []int
		for code := range c.Statuses {
			codes = append(codes, code)
		}
		slices.Sort(codes)
		var said []string
		for _, code := range codes {
			said = append(said, fmt.Sprintf("%d×%d", code, c.Statuses[code]))
		}
		line += "; answered " + strings.Join(said, ", ")
	}
	if c.LoginPut > 0 {
		line += fmt.Sprintf("; the %s login put into %d", c.Login, c.LoginPut)
	}
	if c.Reason != "" {
		line += "; " + c.Reason
	}
	return line
}

func byteWords(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
