package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
)

func usageLogin() {
	fmt.Fprint(os.Stderr, `Which logins container mode borrows

Usage:
  awkit login [status]

In container mode the agents run with no login at all: the egress proxy on
this computer puts one into each request they make. It borrows the logins
Claude Code, Codex and agy already have here, and never writes them:

  Claude Code   ANTHROPIC_API_KEY, or its own login (~/.claude/.credentials.json,
                CLAUDE_CONFIG_DIR, or the macOS keychain)
  Codex         CODEX_API_KEY or OPENAI_API_KEY, or its own login
                (~/.codex/auth.json, or CODEX_HOME). A login Codex keeps in
                the system keyring (cli_auth_credentials_store) is not read:
                Codex is run once when a container needs it, and shows it to
                awkit's proxy, which keeps it in memory only
  agy           its own login, which it keeps in the system's credential
                store: awkit does not read it. agy is run when a container
                needs it (and again when the login is about to expire), and
                shows it to awkit's proxy, which keeps it in memory only;
                the run is stopped before it asks a model. Before that agy
                is asked for its quota (agy usage), which renews an expired
                login and asks no model

When a subscription's login is about to expire, awkit asks the CLI itself to
renew it (claude auth status; a tiny codex exec; agy usage), so your own use of the CLI
stays signed in. To sign in, use the CLI: claude, then /login; codex login;
agy (it signs in when it starts).
`)
}

// loginHost is where the command reads the logins; a test gives its own.
var loginHost = func() *egress.HostLogins {
	return &egress.HostLogins{Presenter: &egress.CodexPresenter{Settings: agent.CodexLoginSettings}}
}

func cmdLogin(args []string) int {
	if len(args) > 0 && args[0] != "status" {
		usageLogin()
		if args[0] == "--help" || args[0] == "-h" {
			return 0
		}
		return 2
	}
	h := loginHost()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	writeLoginStatus(os.Stdout, h.Status(ctx), time.Now())
	return 0
}

// backendName is a backend as people know it.
func backendName(backend string) string {
	switch backend {
	case egress.BackendClaude:
		return "Claude Code"
	case egress.BackendAgy:
		return "agy"
	}
	return "Codex"
}

func writeLoginStatus(w io.Writer, statuses []egress.LoginStatus, now time.Time) {
	for _, s := range statuses {
		fmt.Fprintln(w, loginLine(s, now))
	}
}

// loginLine says one backend's login in a line.
func loginLine(s egress.LoginStatus, now time.Time) string {
	name := backendName(s.Backend)
	switch s.Kind {
	case "":
		return fmt.Sprintf("%s: no login: %s", name, s.Problem)
	case egress.KindAPIKey:
		return fmt.Sprintf("%s: an API key, from %s", name, s.From)
	}
	what := "a ChatGPT login"
	if s.Kind == "google" {
		what = "a Google login"
	}
	if s.Kind == "subscription" {
		what = "a subscription login"
		if s.Plan != "" {
			what += " (" + s.Plan + ")"
		}
	}
	line := fmt.Sprintf("%s: %s, from %s", name, what, s.From)
	if !s.Expires.IsZero() {
		if s.Expires.After(now) {
			line += fmt.Sprintf("; its token is good until %s", s.Expires.Local().Format("2006-01-02 15:04"))
		} else {
			line += fmt.Sprintf("; its token expired at %s, and %s renews it the next time it is used", s.Expires.Local().Format("2006-01-02 15:04"), name)
		}
	}
	if !s.Renewed.IsZero() {
		line += fmt.Sprintf(" (renewed %s)", s.Renewed.Local().Format("2006-01-02"))
	}
	return line
}
