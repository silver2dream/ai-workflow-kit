package egress

import (
	"context"
	"errors"
	"time"
)

// LoginStatus is what `awkit login status` and the doctor say of one
// backend's login: where the proxy would take it from, and how long it is
// good for. It never holds the login itself.
type LoginStatus struct {
	Backend string
	// Kind is "subscription", "chatgpt", "google" (agy's), "api-key", or ""
	// with no login.
	Kind string
	// From is where the login is: a file of the CLI's, or an environment
	// variable's name.
	From string
	// Plan is the subscription's plan, when the CLI's file says.
	Plan string
	// Expires is when the login's token expires; zero for a key.
	Expires time.Time
	// Renewed is when the CLI last renewed it, when its file says.
	Renewed time.Time
	// Problem says why there is no usable login.
	Problem string
}

// Status says, of each backend, which login the proxy would put in.
func (h *HostLogins) Status(ctx context.Context) []LoginStatus {
	return []LoginStatus{h.claudeStatus(ctx), h.codexStatus(), h.AgyStatus()}
}

func (h *HostLogins) claudeStatus(ctx context.Context) LoginStatus {
	s := LoginStatus{Backend: BackendClaude}
	if h.getenv("ANTHROPIC_API_KEY") != "" {
		s.Kind, s.From = KindAPIKey, "ANTHROPIC_API_KEY"
		return s
	}
	c, err := h.readClaude(ctx)
	s.From = c.Path
	if err != nil {
		s.Problem = problem(err)
		return s
	}
	s.Kind, s.Plan, s.Expires = "subscription", c.Subscription, c.Expires
	return s
}

func (h *HostLogins) codexStatus() LoginStatus {
	s := LoginStatus{Backend: BackendCodex}
	for _, name := range []string{"CODEX_API_KEY", "OPENAI_API_KEY"} {
		if h.getenv(name) != "" {
			s.Kind, s.From = KindAPIKey, name
			return s
		}
	}
	c, err := h.readCodex()
	s.From = c.Path
	if err != nil && c.Missing && h.Presenter != nil && h.Presenter.Store() != "" {
		// Kept where awkit does not read it: Codex shows it when a run
		// needs it. What it last showed, when it has, says how long it is
		// good for; nothing is asked of Codex for a status.
		s.Kind, s.From = "chatgpt", "Codex's own store ("+h.Presenter.Store()+"), which Codex shows awkit when a container needs it"
		h.mu.Lock()
		if h.shown != nil {
			s.Plan, s.Expires = h.shown.Plan, h.shown.Expires
		}
		h.mu.Unlock()
		return s
	}
	if err != nil {
		s.Problem = problem(err)
		return s
	}
	switch {
	case c.Mode != "chatgpt" && c.APIKey != "":
		s.Kind = KindAPIKey
	case c.Access != "" && c.Account != "":
		s.Kind, s.Plan, s.Expires, s.Renewed = "chatgpt", c.Plan, c.Expires, c.Renewed
	default:
		s.Problem = "Codex is not signed in on this computer"
	}
	return s
}

// problem is an error without the ErrNoLogin it wraps.
func problem(err error) string {
	msg := err.Error()
	prefix := ErrNoLogin.Error() + ": "
	if errors.Is(err, ErrNoLogin) && len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		return msg[len(prefix):]
	}
	return msg
}
