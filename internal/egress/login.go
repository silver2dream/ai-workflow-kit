package egress

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// The kinds of a login.
const (
	// KindAPIKey is an API key.
	KindAPIKey = "api-key"
	// KindToken is a subscription's token, sent as a bearer token.
	KindToken = "token"
)

// Secret is a login the proxy puts into a request.
type Secret struct {
	Kind  string
	Token string
	// Account is the ChatGPT account of a Codex login.
	Account string
}

// Logins gives the proxy the login of a backend: the login of that
// backend's CLI on this computer, or an API key from the operating system's
// credential store (task 3.2b); a map in tests.
type Logins interface {
	Login(ctx context.Context, name string) (Secret, error)
}

// loginHosts are the only hosts each login is ever put into. The rules name
// the login of their host; the proxy checks it again where it puts the login
// in, so a rule that named another host (a mistake, or a setting that went
// too far) gets no login. CVE-2026-136998 in Docker Sandboxes was a proxy
// that recorded the approved destinations of a login and never read them
// where it put the login in.
var loginHosts = map[string]string{
	LoginAnthropic: "api.anthropic.com",
	LoginOpenAI:    "api.openai.com",
	LoginChatGPT:   "chatgpt.com",
	LoginAgy:       AgyHost,
}

// ErrNoLogin is what Logins answers for a backend nobody signed in to.
var ErrNoLogin = errors.New("not signed in")

// credentialHeaders are every header a client can carry a login in. The
// proxy takes each out of every request: what a container sends never
// reaches a host, and only the login the proxy puts in does.
var credentialHeaders = []string{
	"Authorization", "Proxy-Authorization", "X-Api-Key", "Cookie",
	"Chatgpt-Account-Id", "Openai-Organization", "Openai-Project",
	"X-Nuget-Apikey", "Npm-Auth-Type", "Npm-Otp",
}

// oauthBeta is the beta Claude's API needs to take a subscription's token.
const oauthBeta = "oauth-2025-04-20"

// stripLogins takes every login out of h.
func stripLogins(h http.Header) {
	for _, name := range credentialHeaders {
		h.Del(name)
	}
}

// putLogin puts the login of a backend into h, which has none.
func putLogin(h http.Header, name string, s Secret) error {
	if s.Token == "" {
		return ErrNoLogin
	}
	switch name {
	case LoginAnthropic:
		switch s.Kind {
		case KindAPIKey:
			h.Set("X-Api-Key", s.Token)
			setBeta(h, false)
		case KindToken:
			h.Set("Authorization", "Bearer "+s.Token)
			setBeta(h, true)
		default:
			return fmt.Errorf("a Claude login of kind %q", s.Kind)
		}
	case LoginOpenAI, LoginAgy:
		h.Set("Authorization", "Bearer "+s.Token)
	case LoginChatGPT:
		if s.Account == "" {
			return errors.New("the ChatGPT login has no account")
		}
		h.Set("Authorization", "Bearer "+s.Token)
		h.Set("Chatgpt-Account-Id", s.Account)
	default:
		return fmt.Errorf("no login is named %q", name)
	}
	return nil
}

// setBeta puts the OAuth beta into the request's anthropic-beta when the
// login is a token, and takes it out when it is a key: the container may
// have been given a placeholder of the other kind.
func setBeta(h http.Header, token bool) {
	var betas []string
	for _, value := range h.Values("Anthropic-Beta") {
		for _, beta := range strings.Split(value, ",") {
			beta = strings.TrimSpace(beta)
			if beta != "" && beta != oauthBeta {
				betas = append(betas, beta)
			}
		}
	}
	if token {
		betas = append(betas, oauthBeta)
	}
	h.Del("Anthropic-Beta")
	if len(betas) > 0 {
		h.Set("Anthropic-Beta", strings.Join(betas, ","))
	}
}

// StaticLogins is a fixed set of logins by name.
type StaticLogins map[string]Secret

// Login gives the login of name, or ErrNoLogin.
func (s StaticLogins) Login(_ context.Context, name string) (Secret, error) {
	if secret, ok := s[name]; ok && secret.Token != "" {
		return secret, nil
	}
	return Secret{}, ErrNoLogin
}
