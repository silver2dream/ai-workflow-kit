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

func TestLoginLine(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.Local)
	cases := []struct {
		s    egress.LoginStatus
		want []string
	}{
		{egress.LoginStatus{Backend: egress.BackendClaude, Kind: "subscription", Plan: "team", From: "C:\\u\\.claude\\.credentials.json", Expires: now.Add(4 * time.Hour)},
			[]string{"Claude Code: a subscription login (team), from C:\\u\\.claude\\.credentials.json", "good until 2026-12-02 13:00"}},
		{egress.LoginStatus{Backend: egress.BackendClaude, Kind: "subscription", From: "f", Expires: now.Add(-time.Hour)},
			[]string{"expired at 2026-12-02 08:00, and Claude Code renews it the next time it is used"}},
		{egress.LoginStatus{Backend: egress.BackendCodex, Kind: "chatgpt", From: "a.json", Expires: now.Add(48 * time.Hour), Renewed: now.Add(-24 * time.Hour)},
			[]string{"Codex: a ChatGPT login, from a.json; its token is good until 2026-12-04 09:00 (renewed 2026-12-01)"}},
		{egress.LoginStatus{Backend: egress.BackendCodex, Kind: egress.KindAPIKey, From: "OPENAI_API_KEY"},
			[]string{"Codex: an API key, from OPENAI_API_KEY"}},
		{egress.LoginStatus{Backend: egress.BackendCodex, Problem: "Codex is not signed in on this computer"},
			[]string{"Codex: no login: Codex is not signed in on this computer"}},
		{egress.LoginStatus{Backend: egress.BackendAgy, Kind: "google", From: "agy's own store, which agy shows awkit", Expires: now.Add(30 * time.Minute)},
			[]string{"agy: a Google login, from agy's own store, which agy shows awkit; its token is good until 2026-12-02 09:30"}},
		{egress.LoginStatus{Backend: egress.BackendAgy, Kind: "google", From: "agy's own store", Expires: now.Add(-time.Minute)},
			[]string{"agy: a Google login, from agy's own store; its token expired at 2026-12-02 08:59, and agy renews it the next time it is used"}},
		{egress.LoginStatus{Backend: egress.BackendAgy, Problem: "agy is not installed on this computer"},
			[]string{"agy: no login: agy is not installed on this computer"}},
	}
	for _, c := range cases {
		got := loginLine(c.s, now)
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("loginLine(%+v) = %q, want %q in it", c.s, got, want)
			}
		}
	}
}

func TestCmdLogin(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	data, _ := json.Marshal(map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-secret"})
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), data, 0o600)
	was := loginHost
	defer func() { loginHost = was }()
	loginHost = func() *egress.HostLogins {
		return &egress.HostLogins{Home: home, Getenv: func(string) string { return "" }, AgyInstalled: func() bool { return true }}
	}
	var out bytes.Buffer
	h := loginHost()
	writeLoginStatus(&out, h.Status(t.Context()), time.Now())
	got := out.String()
	if !strings.Contains(got, "Claude Code: no login") || !strings.Contains(got, "Codex: an API key, from "+filepath.Join(home, ".codex", "auth.json")) || strings.Contains(got, "sk-secret") {
		t.Fatalf("status:\n%s", got)
	}
	// agy's line: where its login comes from, with nothing asked of agy.
	if !strings.Contains(got, "agy: a Google login, from agy's own store (the system's credential store), which agy shows awkit when a container needs it\n") || strings.Count(got, "\n") != 3 {
		t.Fatalf("agy's status:\n%s", got)
	}
	if code := cmdLogin([]string{"status"}); code != 0 {
		t.Fatalf("status: exit %d", code)
	}
	if code := cmdLogin([]string{"--help"}); code != 0 {
		t.Fatalf("--help: exit %d", code)
	}
	if code := cmdLogin([]string{"claude"}); code != 2 {
		t.Fatalf("an unknown subcommand: exit %d", code)
	}
}
