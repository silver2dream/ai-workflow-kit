package egress

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCodexPlaceholder(t *testing.T) {
	home := t.TempDir()
	id := unsignedJWT(map[string]any{
		"email":                       "someone@example.com",
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro", "chatgpt_account_id": "acct-real", "chatgpt_user_id": "user-real"},
	})
	auth := chatgptAuth("real-access-token", "acct-real", t0.Add(-24*time.Hour))
	auth["tokens"].(map[string]any)["id_token"] = id
	auth["tokens"].(map[string]any)["refresh_token"] = "real-refresh-token"
	codexFile(t, home, auth)
	h := hostLogins(home, nil, nil)

	data, err := h.CodexPlaceholder(t.Context(), t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"real-access-token", "real-refresh-token", "someone@example.com", "user-real"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("the placeholder carries %q:\n%s", secret, data)
		}
	}
	var file struct {
		Mode   string  `json:"auth_mode"`
		Key    *string `json:"OPENAI_API_KEY"`
		Tokens struct {
			ID, Access, Refresh, Account string
		} `json:"-"`
		Raw         map[string]string `json:"tokens"`
		LastRefresh string            `json:"last_refresh"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if file.Mode != "chatgpt" || file.Key != nil || file.Raw["account_id"] != "acct-real" || file.Raw["refresh_token"] != Placeholder {
		t.Fatalf("placeholder = %s", data)
	}
	if renewed, err := time.Parse(time.RFC3339Nano, file.LastRefresh); err != nil || !renewed.Equal(t0) {
		t.Fatalf("last_refresh = %q: Codex would renew it at once", file.LastRefresh)
	}
	for _, name := range []string{"access_token", "id_token"} {
		token := file.Raw[name]
		if !strings.HasSuffix(token, "."+Placeholder) {
			t.Fatalf("%s is signed: %s", name, token)
		}
		if exp := jwtExpiry(token); !exp.After(t0.Add(300 * 24 * time.Hour)) {
			t.Fatalf("%s expires at %v: Codex would try to renew it in the container", name, exp)
		}
		auth, _ := jwtClaims(token)["https://api.openai.com/auth"].(map[string]any)
		if auth["chatgpt_account_id"] != "acct-real" || auth["chatgpt_plan_type"] != "pro" {
			t.Fatalf("%s names %v", name, auth)
		}
	}
	if planOf(file.Raw["id_token"]) != "pro" {
		t.Fatal("the plan is not read back")
	}
	if s := h.Status(t.Context())[1]; s.Plan != "pro" {
		t.Fatalf("the status has plan %q", s.Plan)
	}
}

func TestCodexPlaceholder_NoChatGPTLogin(t *testing.T) {
	home := t.TempDir()
	if _, err := hostLogins(home, nil, nil).CodexPlaceholder(t.Context(), t0); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("no login: %v", err)
	}
	codexFile(t, home, map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk"})
	if _, err := hostLogins(home, nil, nil).CodexPlaceholder(t.Context(), t0); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("an API key: %v", err)
	}
}

func TestPlanOf(t *testing.T) {
	if planOf("") != "" || planOf("not.a.jwt") != "" || planOf(unsignedJWT(map[string]any{})) != "" {
		t.Fatal("a plan out of nothing")
	}
}

func TestClaudePlaceholderEnv(t *testing.T) {
	if ClaudePlaceholderEnv() != "CLAUDE_CODE_OAUTH_TOKEN="+Placeholder {
		t.Fatal(ClaudePlaceholderEnv())
	}
}
