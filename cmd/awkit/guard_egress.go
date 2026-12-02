package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

func usageGuardEgress() {
	fmt.Fprint(os.Stderr, `Run the egress proxy the agents' containers go through, by itself

Usage:
  awkit guard egress serve [--role <role>] [--backend <backend>] [options]

It listens on this computer with the rules of one dispatch and prints each
connection when it ends: what it reached, what was refused and why. Point a
client at it with HTTPS_PROXY and have it trust the proxy's authority, whose
certificate it writes next to the authority.

Options:
  --role <role>          implementer, reviewer, resolver, triage, interpreter,
                         judge, distiller or verify (default implementer)
  --backend <backend>    claude-code or codex (default claude-code; none for
                         verify)
  --codex-login <kind>   chatgpt or api-key: how Codex is signed in (default:
                         as it is on this computer)
  --listen <address>     Where to listen (default 127.0.0.1:0, a free port)
  --source <host>        A package source of the project's own, read only
                         (repeatable)
  --module-host <host>   A host Go modules may come from, besides the usual
                         ones and those of the project's go.sum (repeatable)
  --state-root <dir>     The project (default: the repository of the current
                         folder)
  --placeholders <dir>   Write there what a CLI holds instead of a login, for
                         a client to be pointed at the proxy: codex/auth.json
                         (CODEX_HOME=<dir>/codex) when Codex is signed in with
                         ChatGPT; Claude Code takes CLAUDE_CODE_OAUTH_TOKEN=
                         awkit-placeholder

The engine runs this proxy itself for each dispatch in container mode.
`)
}

func cmdGuardEgress(args []string) int {
	if len(args) == 0 || args[0] != "serve" {
		usageGuardEgress()
		if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
			return 0
		}
		return 2
	}
	fs := flag.NewFlagSet("guard egress serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageGuardEgress
	role := fs.String("role", "implementer", "")
	backend := fs.String("backend", "", "")
	codexLogin := fs.String("codex-login", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	stateRoot := fs.String("state-root", "", "")
	placeholders := fs.String("placeholders", "", "")
	var sources, moduleHosts stringList
	fs.Var(&sources, "source", "")
	fs.Var(&moduleHosts, "module-host", "")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	logins := loginHost()
	if *codexLogin == "" {
		*codexLogin = "chatgpt"
		if logins.CodexLogin() == egress.LoginOpenAI {
			*codexLogin = "api-key"
		}
	}
	spec, err := egressSpec(*role, *backend, *codexLogin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return 2
	}
	spec.Sources = sources
	spec.ModuleHosts = moduleHosts

	root := *stateRoot
	if root == "" {
		cwd, _ := os.Getwd()
		root = guard.ProjectRoot(cwd)
	}
	if cfg, err := config.Load(root); err == nil {
		spec = egress.ProjectSpec(root, cfg, spec)
	} else {
		fmt.Fprintf(os.Stderr, "awkit guard egress: the project's configuration was not read (%v); no package sources of its languages are allowed\n", err)
	}
	policy := egress.PolicyFor(spec)

	dir, err := egress.Dir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return 1
	}
	ca, err := egress.LoadCA(dir, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return 1
	}
	certPath := filepath.Join(dir, "ca-cert.pem")
	if err := os.WriteFile(certPath, ca.CertPEM(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: write the authority's certificate: "+err.Error())
		return 1
	}

	recorder := &printRecorder{out: os.Stdout, next: &egress.TraceRecorder{}}
	defer recorder.next.Close()
	logins.Renewer = egress.CLIRenewer{}
	logins.OnRenew = func(backend string, err error) {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		if err != nil {
			fmt.Fprintf(recorder.out, "asked %s to renew its login, which failed: %v\n", backendName(backend), err)
			return
		}
		fmt.Fprintf(recorder.out, "asked %s to renew its login\n", backendName(backend))
	}
	proxy := &egress.Proxy{CA: ca, Logins: logins, Recorder: recorder}
	session, err := proxy.Open(*listen, nil, policy, egress.Dispatch{StateRoot: root})
	if err != nil {
		fmt.Fprintln(os.Stderr, "awkit guard egress: "+err.Error())
		return 1
	}
	addr := session.Addr().String()
	who := spec.Role
	if spec.Backend != "" {
		who += " (" + spec.Backend + ")"
	}
	fmt.Printf("The egress proxy of the %s listens on %s.\n", who, addr)
	fmt.Printf("Allowed: %s\n", strings.Join(policy.Hosts(), ", "))
	fmt.Printf("Point a client at it with HTTPS_PROXY=http://%s and have it trust\n  %s\n", addr, certPath)
	fmt.Println("  (SSL_CERT_FILE, NODE_EXTRA_CA_CERTS, CODEX_CA_CERTIFICATE, REQUESTS_CA_BUNDLE, PIP_CERT; curl --cacert).")
	fmt.Println("The logins it puts in are borrowed from this computer's CLIs:")
	ctxStatus, cancelStatus := context.WithTimeout(context.Background(), 30*time.Second)
	for _, s := range logins.Status(ctxStatus) {
		fmt.Println("  " + loginLine(s, time.Now()))
	}
	cancelStatus()
	if *placeholders != "" {
		if err := writePlaceholders(*placeholders, logins, time.Now()); err != nil {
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

// writePlaceholders writes what a CLI pointed at the proxy holds instead of a
// login: Codex's auth.json, when Codex is signed in with ChatGPT here.
func writePlaceholders(dir string, logins *egress.HostLogins, now time.Time) error {
	if logins.CodexLogin() != egress.LoginChatGPT {
		return nil
	}
	data, err := logins.CodexPlaceholder(now)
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
	known := false
	for _, r := range roles {
		known = known || r == role
	}
	if !known {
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
		if backend != "claude-code" && backend != "codex" {
			return egress.Spec{}, fmt.Errorf("unknown backend %q (claude-code or codex)", backend)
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
	out  io.Writer
	next *egress.TraceRecorder
	mu   sync.Mutex
}

func (p *printRecorder) Connection(d egress.Dispatch, c egress.Connection) {
	p.next.Connection(d, c)
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.out, connectionLine(c))
	for _, r := range c.Refused {
		word := "refused"
		if r.Background {
			word = "skipped"
		}
		fmt.Fprintf(p.out, "    %s %s %s: %s (%s)\n", word, r.Method, r.Path, r.Reason, r.Rule)
	}
	if c.RefusedMore > 0 {
		fmt.Fprintf(p.out, "    and %d more refused\n", c.RefusedMore)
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
