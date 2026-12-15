package kickoff

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// The logins' check: the backends the project uses, said by what the proxy
// would borrow; a warning at most, and never the login itself.
func TestCheckAgentLogins(t *testing.T) {
	// The implementer's backend is agents.implementer's: the key it had
	// before says the other one, and is not the one that counts.
	project := func(implementer string) string {
		root := t.TempDir()
		os.MkdirAll(filepath.Join(root, ".ai"), 0o755)
		before := map[string]string{"codex": "claude-code", "claude-code": "codex"}[implementer]
		cfg := "version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\nagents: {implementer: {backend: " + implementer + "}}\nworker: {backend: " + before + "}\n"
		if err := os.WriteFile(layout.Config(root), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	home := t.TempDir()
	write := func(path string, v any) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		data, _ := json.Marshal(v)
		os.WriteFile(path, data, 0o600)
	}
	write(filepath.Join(home, ".claude", ".credentials.json"), map[string]any{
		"claudeAiOauth": map[string]any{"accessToken": "secret-token", "expiresAt": time.Now().Add(time.Hour).UnixMilli(), "subscriptionType": "team"},
	})
	was := agentLogins
	defer func() { agentLogins = was }()
	agyInstalled := true
	agentLogins = func() *egress.HostLogins {
		return &egress.HostLogins{Home: home, Getenv: func(string) string { return "" }, AgyInstalled: func() bool { return agyInstalled }}
	}
	check := func(root string) CheckResult {
		return NewPreflightChecker(layout.Config(root), "").In(root).CheckAgentLogins()
	}

	if r := check(project("claude-code")); !r.Passed || r.Warning || r.Message != "container mode borrows Claude Code with your team subscription" {
		t.Errorf("claude only: %+v", r)
	}
	// A role with tools on agy: its login is the one agy shows (design.md
	// §5.5, 5.2b); an agy that is not installed has none to show.
	if r := check(project("agy")); !r.Passed || r.Warning || r.Message != "container mode borrows Claude Code with your team subscription and agy with the Google login agy shows it" {
		t.Errorf("agy: %+v", r)
	}
	agyInstalled = false
	if r := check(project("agy")); !r.Passed || !r.Warning || !strings.Contains(r.Message, "agy: agy is not installed on this computer") {
		t.Errorf("agy not installed: %+v", r)
	}
	if r := check(project("claude-code")); r.Warning || strings.Contains(r.Message, "agy") {
		t.Errorf("a project with no agy is told of agy: %+v", r)
	}
	agyInstalled = true
	r := check(project("codex"))
	if !r.Passed || !r.Warning || !strings.Contains(r.Message, "Codex: Codex is not signed in on this computer") || !strings.Contains(r.Message, "borrows the CLIs' logins") {
		t.Errorf("codex not signed in: %+v", r)
	}
	// The page is given each login by its backend and kind, and why there
	// is none.
	if logins, _ := r.Facts.(LoginFacts); !LoginsMissing.Is(r.Said) || len(logins.Logins) != 2 ||
		logins.Logins[0].Backend != "claude-code" || logins.Logins[0].Kind != "subscription" || logins.Logins[0].Plan != "team" ||
		logins.Logins[1].Backend != "codex" || logins.Logins[1].Kind != "" || !strings.Contains(logins.Logins[1].Problem, "not signed in") {
		t.Errorf("codex not signed in, said to the page: %s/%s %+v", r.ID, r.Found, r.Facts)
	}
	// A tester on Codex needs Codex's login only where the project has
	// tests written of a change (review.jittest).
	withTester := func(enabled string) string {
		root := project("claude-code")
		data, _ := os.ReadFile(layout.Config(root))
		text := strings.Replace(string(data), "agents: {implementer: {backend: claude-code}}", "agents: {implementer: {backend: claude-code}, tester: {backend: codex}}\nreview: {jittest: {enabled: "+enabled+"}}", 1)
		if text == string(data) {
			t.Fatal("the project's configuration is not what the test takes it to be")
		}
		os.WriteFile(layout.Config(root), []byte(text), 0o644)
		return root
	}
	if r := check(withTester("false")); !r.Passed || r.Warning || strings.Contains(r.Message, "Codex") {
		t.Errorf("a tester on Codex that is not used: %+v", r)
	}
	if r := check(withTester("true")); !r.Passed || !r.Warning || !strings.Contains(r.Message, "Codex: Codex is not signed in on this computer") {
		t.Errorf("a tester on Codex that is used, with Codex not signed in: %+v", r)
	}
	write(filepath.Join(home, ".codex", "auth.json"), map[string]any{
		"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": "secret-access", "account_id": "secret-account"},
	})
	r = check(project("codex"))
	if !r.Passed || r.Warning || r.Message != "container mode borrows Claude Code with your team subscription and Codex with your ChatGPT login" {
		t.Errorf("both: %+v", r)
	}
	facts, _ := json.Marshal(r.Facts)
	for _, secret := range []string{"secret-token", "secret-access", "secret-account"} {
		if strings.Contains(r.Message, secret) || strings.Contains(string(facts), secret) {
			t.Fatalf("the check shows a login: %s %s", r.Message, facts)
		}
	}
	if logins, _ := r.Facts.(LoginFacts); !LoginsBorrowed.Is(r.Said) || len(logins.Logins) != 2 || logins.Logins[1].Kind != "chatgpt" {
		t.Errorf("both, said to the page: %s/%s %+v", r.ID, r.Found, r.Facts)
	}
	broken := t.TempDir()
	if r := check(broken); !r.Passed || !r.Warning {
		t.Errorf("no configuration: %+v", r)
	}
}
