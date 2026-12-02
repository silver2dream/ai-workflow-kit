package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/egress"
)

func TestEgressSpec(t *testing.T) {
	good := []struct {
		role, backend, login string
		want                 egress.Spec
	}{
		{"implementer", "", "chatgpt", egress.Spec{Role: "implementer", Backend: "claude-code", CodexLogin: egress.LoginChatGPT}},
		{"reviewer", "codex", "api-key", egress.Spec{Role: "reviewer", Backend: "codex", CodexLogin: egress.LoginOpenAI}},
		{"verify", "", "chatgpt", egress.Spec{Role: "verify", CodexLogin: egress.LoginChatGPT}},
	}
	for _, c := range good {
		got, err := egressSpec(c.role, c.backend, c.login)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.role, c.backend, err)
		}
		if got.Role != c.want.Role || got.Backend != c.want.Backend || got.CodexLogin != c.want.CodexLogin {
			t.Fatalf("%s/%s: %+v, want %+v", c.role, c.backend, got, c.want)
		}
	}
	bad := [][3]string{
		{"principal", "", "chatgpt"},
		{"implementer", "gemini", "chatgpt"},
		{"implementer", "codex", "password"},
		{"verify", "claude-code", "chatgpt"},
	}
	for _, c := range bad {
		if _, err := egressSpec(c[0], c[1], c[2]); err == nil {
			t.Errorf("%v: accepted", c)
		}
	}
}

func TestCmdGuardEgress_Usage(t *testing.T) {
	if code := cmdGuardEgress(nil); code != 2 {
		t.Fatalf("no subcommand: exit %d", code)
	}
	if code := cmdGuardEgress([]string{"--help"}); code != 0 {
		t.Fatalf("--help: exit %d", code)
	}
	if code := cmdGuard([]string{"egress", "serve", "--role", "nobody"}); code != 2 {
		t.Fatalf("an unknown role: exit %d", code)
	}
}

func TestPrintRecorder(t *testing.T) {
	var out bytes.Buffer
	p := &printRecorder{out: &out, next: &egress.TraceRecorder{}}
	p.Connection(egress.Dispatch{}, egress.Connection{Host: "registry.npmjs.org", Allowed: true, Requests: 3, Up: 2048, Down: 3 << 20, Seconds: 1.25,
		Refused: []egress.Refusal{
			{Method: "PUT", Path: "/evil", Rule: "egress/1#method", Reason: "PUT is not allowed"},
			{Method: "GET", Path: "/backend-api/ps/plugins", Rule: "egress/1#path", Reason: "background", Background: true},
		}, RefusedMore: 4})
	p.Connection(egress.Dispatch{}, egress.Connection{Host: "evil.example", Reason: "evil.example is not allowed"})
	got := out.String()
	for _, want := range []string{
		"ok      registry.npmjs.org: 3 request(s), 2.0 KB up, 3.0 MB down, 1.2s",
		"    refused PUT /evil: PUT is not allowed (egress/1#method)",
		"    skipped GET /backend-api/ps/plugins: background (egress/1#path)",
		"    and 4 more refused",
		"refused evil.example: evil.example is not allowed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if byteWords(12) != "12 B" {
		t.Errorf("byteWords(12) = %q", byteWords(12))
	}
	line := connectionLine(egress.Connection{Host: "chatgpt.com", Allowed: true, Requests: 3, Statuses: map[int]int{401: 1, 200: 2}, Login: "chatgpt", LoginPut: 3})
	if !strings.HasSuffix(line, "; answered 200×2, 401×1; the chatgpt login put into 3") {
		t.Errorf("the answers are not said in order: %q", line)
	}
}

func TestWritePlaceholders(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	auth, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": "real-secret", "account_id": "acct-1"}})
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), auth, 0o600)
	logins := &egress.HostLogins{Home: home, Getenv: func(string) string { return "" }}
	dir := filepath.Join(t.TempDir(), "placeholders")
	if err := writePlaceholders(dir, logins, time.Now()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "codex", "auth.json"))
	if err != nil || strings.Contains(string(data), "real-secret") || !strings.Contains(string(data), "acct-1") {
		t.Fatalf("the placeholder: %s, %v", data, err)
	}

	keyed := &egress.HostLogins{Home: t.TempDir(), Getenv: func(name string) string {
		if name == "OPENAI_API_KEY" {
			return "sk"
		}
		return ""
	}}
	none := filepath.Join(t.TempDir(), "none")
	if err := writePlaceholders(none, keyed, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(none); !os.IsNotExist(err) {
		t.Fatal("a placeholder was written for Codex with an API key, which needs none")
	}
}
