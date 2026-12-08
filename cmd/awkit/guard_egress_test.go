package main

import (
	"bytes"
	"encoding/json"
	"errors"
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
		{"implementer", "agy", "chatgpt", egress.Spec{Role: "implementer", Backend: egress.BackendAgy, CodexLogin: egress.LoginChatGPT}},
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

// A try on agy is given agy's folder with a placeholder for its login, and
// told to keep its login there and to trust the proxy's authority (design.md
// §5.5, 5.2b). No login of this computer is in what it is given.
func TestTryArgs_Agy(t *testing.T) {
	s := &egressSetup{spec: egress.Spec{Role: "implementer", Backend: egress.BackendAgy}, certPath: filepath.Join(t.TempDir(), "ca-cert.pem"), logins: &egress.HostLogins{}}
	run, err := tryArgs(s, "d1", "proj", "awkit-net-d1", "awkit-agent:x", "", []string{"agy", "--version"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(run.placeholders)
	args := strings.Join(run.args, " ")
	folder := filepath.Join(run.placeholders, "agy")
	for _, want := range []string{
		"--mount type=bind,source=" + folder + ",target=/awkit/agy",
		"--env AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "--env AGY_CA_CERT=/etc/awkit/ca.pem", "--env AGY_CLI_DISABLE_AUTO_UPDATE=true",
		"awkit-agent:x agy --version",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("the run lacks %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "CLAUDE_CODE_OAUTH_TOKEN") || strings.Contains(args, "CODEX_HOME") {
		t.Errorf("another backend's placeholder:\n%s", args)
	}
	login, err := os.ReadFile(filepath.Join(folder, "antigravity-cli", "antigravity-oauth-token"))
	if err != nil || !strings.Contains(string(login), `"access_token":"`+egress.Placeholder+`"`) {
		t.Errorf("the placeholder login: %s, %v", login, err)
	}
	if hook, _ := os.ReadFile(filepath.Join(folder, "hook.js")); !strings.Contains(string(hook), "/awkit/hook") {
		t.Error("the folder has no hook")
	}
}

// The setup has agy show its login to the proxy's authority.
func TestSetupEgress_Agy(t *testing.T) {
	t.Setenv(egress.DirEnv, t.TempDir())
	t.Chdir(t.TempDir())
	fs, f := newEgressFlags("guard egress serve")
	if err := fs.Parse([]string{"--backend", "agy"}); err != nil {
		t.Fatal(err)
	}
	s, code := setupEgress(f)
	if s == nil {
		t.Fatalf("setup: exit %d", code)
	}
	p, ok := s.logins.Agy.(*egress.AgyPresenter)
	if !ok || p.CA != s.ca || p.CertPath != s.certPath || s.spec.Backend != egress.BackendAgy {
		t.Errorf("agy's presenter: %+v", s.logins.Agy)
	}
	if hosts := s.policy.Hosts(); len(hosts) != 1 || hosts[0] != egress.AgyHost {
		t.Errorf("the hosts allowed: %v", hosts)
	}
	var out bytes.Buffer
	proxy, recorder := s.proxy(&out, "egress: ")
	defer recorder.next.Close()
	if proxy.Logins != s.logins || s.logins.OnAgyPresent == nil {
		t.Fatal("the proxy's logins")
	}
	s.logins.OnAgyPresent(nil)
	s.logins.OnAgyPresent(errors.New("it did not send it"))
	if got := out.String(); got != "egress: asked agy to show its login (kept in memory only)\negress: asked agy to show its login, which failed: it did not send it\n" {
		t.Errorf("what is said of a presentation: %q", got)
	}
}
