package egress

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Placeholder is what a container's CLI holds instead of a login: a value
// of the right kind and shape, which the proxy takes out of each request
// and replaces with the login it borrows.
const Placeholder = "awkit-placeholder"

// ClaudePlaceholderEnv is the variable a container's Claude Code is given:
// a subscription's token that is none. Measured with 2.1.332: with it, and
// with a placeholder API key alike, Claude Code sends one header the proxy
// replaces, whichever login it borrows.
func ClaudePlaceholderEnv() string { return "CLAUDE_CODE_OAUTH_TOKEN=" + Placeholder }

// CodexPlaceholder is the auth.json a container's Codex is given when Codex
// is signed in with ChatGPT on this computer. It names the account Codex is
// signed in to and the account's plan, because Codex picks its workspace by
// the account (one it does not find in the account's workspaces stops it),
// and nothing else of the login: its tokens are no tokens, unsigned and
// good for a year, so Codex never tries to renew them in the container. The
// email address and the user are left out.
func (h *HostLogins) CodexPlaceholder(ctx context.Context, now time.Time) ([]byte, error) {
	c, err := h.codex(ctx)
	if err != nil {
		return nil, err
	}
	if c.Mode != "chatgpt" || c.Account == "" {
		return nil, fmt.Errorf("%w: Codex is not signed in with ChatGPT on this computer (%s)", ErrNoLogin, c.Path)
	}
	auth := map[string]any{"chatgpt_account_id": c.Account}
	if c.Plan != "" {
		auth["chatgpt_plan_type"] = c.Plan
	}
	year := now.Add(365 * 24 * time.Hour).Unix()
	token := func(claims map[string]any) string {
		claims["iat"], claims["exp"] = now.Unix(), year
		claims["https://api.openai.com/auth"] = auth
		return unsignedJWT(claims)
	}
	return json.MarshalIndent(map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      token(map[string]any{"email": "agent@awkit.invalid"}),
			"access_token":  token(map[string]any{}),
			"refresh_token": Placeholder,
			"account_id":    c.Account,
		},
		"last_refresh": now.UTC().Format(time.RFC3339Nano),
	}, "", "  ")
}

func unsignedJWT(claims map[string]any) string {
	enc := func(v any) string {
		data, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return enc(map[string]string{"alg": "none", "typ": "JWT"}) + "." + enc(claims) + "." + Placeholder
}

// jwtClaims reads a JWT's claims, without checking it.
func jwtClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	return claims
}

// planOf is the ChatGPT plan an id token names.
func planOf(idToken string) string {
	auth, _ := jwtClaims(idToken)["https://api.openai.com/auth"].(map[string]any)
	plan, _ := auth["chatgpt_plan_type"].(string)
	return plan
}
