package egress

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// the clock of these tests
var t0 = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	data, _ := json.Marshal(v)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeFile(t *testing.T, home, token string, expires time.Time) {
	writeJSON(t, filepath.Join(home, ".claude", ".credentials.json"), map[string]any{
		"claudeAiOauth": map[string]any{"accessToken": token, "refreshToken": "never-read", "expiresAt": expires.UnixMilli(), "subscriptionType": "team"},
	})
}

func fakeJWT(exp time.Time) string {
	enc := func(v any) string {
		data, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(map[string]any{"exp": exp.Unix()}) + ".sig"
}

func codexFile(t *testing.T, home string, auth map[string]any) {
	writeJSON(t, filepath.Join(home, ".codex", "auth.json"), auth)
}

func chatgptAuth(access, account string, renewed time.Time) map[string]any {
	return map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens":         map[string]any{"access_token": access, "refresh_token": "never-read", "account_id": account},
		"last_refresh":   renewed.Format(time.RFC3339Nano),
	}
}

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// renewer stands for a CLI: it counts the renewals and does what it is told.
type renewer struct {
	calls atomic.Int32
	do    func(backend string) error
}

func (r *renewer) Renew(_ context.Context, backend string) error {
	r.calls.Add(1)
	if r.do != nil {
		return r.do(backend)
	}
	return nil
}

func hostLogins(home string, vars map[string]string, r Renewer) *HostLogins {
	return &HostLogins{Home: home, Getenv: env(vars), Renewer: r, Now: func() time.Time { return t0 }}
}

func TestHostLogins_Claude(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	claudeFile(t, home, "claude-access", t0.Add(3*time.Hour))
	h := hostLogins(home, nil, nil)
	s, err := h.Login(ctx, LoginAnthropic)
	if err != nil || s.Kind != KindToken || s.Token != "claude-access" {
		t.Fatalf("Login = %+v, %v", s, err)
	}

	withKey := hostLogins(home, map[string]string{"ANTHROPIC_API_KEY": "sk-env"}, nil)
	if s, _ := withKey.Login(ctx, LoginAnthropic); s.Kind != KindAPIKey || s.Token != "sk-env" {
		t.Fatalf("an API key in the environment comes first: %+v", s)
	}

	other := t.TempDir()
	claudeFile(t, other, "from-config-dir", t0.Add(time.Hour))
	moved := hostLogins(home, map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(other, ".claude")}, nil)
	if s, _ := moved.Login(ctx, LoginAnthropic); s.Token != "from-config-dir" {
		t.Fatalf("CLAUDE_CONFIG_DIR was not followed: %+v", s)
	}
}

func TestHostLogins_ClaudeNotSignedIn(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(home string){
		"no file": func(string) {},
		"not JSON": func(home string) {
			os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
			os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{"), 0o600)
		},
		"no Claude login": func(home string) {
			writeJSON(t, filepath.Join(home, ".claude", ".credentials.json"), map[string]any{"mcpOAuth": map[string]any{}})
		},
	}
	defer func(was bool) { claudeInKeychain = was }(claudeInKeychain)
	claudeInKeychain = false
	for name, set := range cases {
		home := t.TempDir()
		set(home)
		_, err := hostLogins(home, nil, nil).Login(ctx, LoginAnthropic)
		if !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "Claude Code") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHostLogins_ClaudeFromTheKeychain(t *testing.T) {
	defer func(was bool) { claudeInKeychain = was }(claudeInKeychain)
	claudeInKeychain = true
	h := hostLogins(t.TempDir(), nil, nil)
	h.Keychain = func(context.Context) ([]byte, error) {
		return json.Marshal(map[string]any{"claudeAiOauth": map[string]any{"accessToken": "from-keychain", "expiresAt": t0.Add(time.Hour).UnixMilli()}})
	}
	if s, err := h.Login(context.Background(), LoginAnthropic); err != nil || s.Token != "from-keychain" {
		t.Fatalf("Login = %+v, %v", s, err)
	}
	h.Keychain = func(context.Context) ([]byte, error) { return nil, os.ErrNotExist }
	if _, err := h.Login(context.Background(), LoginAnthropic); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("no login in the keychain: %v", err)
	}
}

// A login about to expire is renewed by the CLI, and read again.
func TestHostLogins_ClaudeRenewed(t *testing.T) {
	home := t.TempDir()
	claudeFile(t, home, "old", t0.Add(claudeEarly-time.Minute))
	r := &renewer{do: func(backend string) error {
		if backend != BackendClaude {
			t.Errorf("renewed %s", backend)
		}
		claudeFile(t, home, "new", t0.Add(8*time.Hour))
		return nil
	}}
	h := hostLogins(home, nil, r)
	var heard []string
	h.OnRenew = func(backend string, err error) { heard = append(heard, backend) }
	s, err := h.Login(context.Background(), LoginAnthropic)
	if err != nil || s.Token != "new" || r.calls.Load() != 1 {
		t.Fatalf("Login = %+v, %v; renewals %d", s, err, r.calls.Load())
	}
	if len(heard) != 1 || heard[0] != BackendClaude {
		t.Fatalf("OnRenew heard %v", heard)
	}
	if s, _ := h.Login(context.Background(), LoginAnthropic); s.Token != "new" || r.calls.Load() != 1 {
		t.Fatalf("a renewed login was renewed again: %d", r.calls.Load())
	}
}

// A login with a few minutes left is still used when the CLI did not renew
// it yet; an expired one that the CLI could not renew is no login.
func TestHostLogins_ClaudeNotRenewed(t *testing.T) {
	home := t.TempDir()
	claudeFile(t, home, "few-minutes-left", t0.Add(2*time.Minute))
	r := &renewer{do: func(string) error { return errors.New("offline") }}
	h := hostLogins(home, nil, r)
	if s, err := h.Login(context.Background(), LoginAnthropic); err != nil || s.Token != "few-minutes-left" {
		t.Fatalf("Login = %+v, %v", s, err)
	}
	claudeFile(t, home, "expired", t0.Add(-time.Minute))
	_, err := h.Login(context.Background(), LoginAnthropic)
	if !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "did not help") {
		t.Fatalf("an expired login: %v", err)
	}
	if r.calls.Load() != 1 {
		t.Fatalf("the CLI was asked %d times within %v", r.calls.Load(), renewGap)
	}
}

// Many requests that find the login expiring ask the CLI once.
func TestHostLogins_OneRenewalAtATime(t *testing.T) {
	home := t.TempDir()
	claudeFile(t, home, "old", t0.Add(time.Minute))
	release := make(chan struct{})
	r := &renewer{do: func(string) error {
		<-release
		claudeFile(t, home, "new", t0.Add(8*time.Hour))
		return nil
	}}
	h := hostLogins(home, nil, r)
	var wg sync.WaitGroup
	tokens := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, _ := h.Login(context.Background(), LoginAnthropic)
			tokens <- s.Token
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	close(tokens)
	for token := range tokens {
		if token != "new" {
			t.Fatalf("a request got %q", token)
		}
	}
	if r.calls.Load() != 1 {
		t.Fatalf("the CLI was asked %d times", r.calls.Load())
	}
}

// A request that gives up does not stop the CLI halfway through renewing.
func TestHostLogins_RenewalOutlivesTheRequest(t *testing.T) {
	home := t.TempDir()
	claudeFile(t, home, "old", t0)
	var ctxErr error
	r := &renewer{}
	h := hostLogins(home, nil, rFunc(func(ctx context.Context, backend string) error {
		r.calls.Add(1)
		ctxErr = ctx.Err()
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.Login(ctx, LoginAnthropic)
	if r.calls.Load() != 1 || ctxErr != nil {
		t.Fatalf("renewals %d, the renewal's context: %v", r.calls.Load(), ctxErr)
	}
}

type rFunc func(ctx context.Context, backend string) error

func (f rFunc) Renew(ctx context.Context, backend string) error { return f(ctx, backend) }

func TestHostLogins_ChatGPT(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	codexFile(t, home, chatgptAuth(fakeJWT(t0.Add(9*24*time.Hour)), "acct-1", t0.Add(-24*time.Hour)))
	h := hostLogins(home, nil, nil)
	s, err := h.Login(ctx, LoginChatGPT)
	if err != nil || s.Kind != KindToken || s.Account != "acct-1" || !strings.HasPrefix(s.Token, "eyJ") {
		t.Fatalf("Login = %+v, %v", s, err)
	}
	if h.CodexLogin() != LoginChatGPT {
		t.Fatal("Codex signed in with ChatGPT was taken for an API key")
	}

	older := t.TempDir()
	codexFile(t, older, map[string]any{"tokens": map[string]any{"access_token": "older", "account_id": "acct-3"}})
	if s, err := hostLogins(older, nil, nil).Login(ctx, LoginChatGPT); err != nil || s.Token != "older" {
		t.Fatalf("a login file with no auth_mode, as older Codex wrote it: %+v, %v", s, err)
	}

	other := t.TempDir()
	codexFile(t, other, chatgptAuth("opaque", "acct-2", t0))
	moved := hostLogins(home, map[string]string{"CODEX_HOME": filepath.Join(other, ".codex")}, nil)
	if s, _ := moved.Login(ctx, LoginChatGPT); s.Account != "acct-2" || s.Token != "opaque" {
		t.Fatalf("CODEX_HOME was not followed, or a token that is no JWT was refused: %+v", s)
	}
}

func TestHostLogins_ChatGPTRenewed(t *testing.T) {
	home := t.TempDir()
	codexFile(t, home, chatgptAuth(fakeJWT(t0.Add(-time.Hour)), "acct-1", t0.Add(-10*24*time.Hour)))
	fresh := fakeJWT(t0.Add(10 * 24 * time.Hour))
	r := &renewer{do: func(backend string) error {
		if backend != BackendCodex {
			t.Errorf("renewed %s", backend)
		}
		codexFile(t, home, chatgptAuth(fresh, "acct-1", t0))
		return nil
	}}
	s, err := hostLogins(home, nil, r).Login(context.Background(), LoginChatGPT)
	if err != nil || s.Token != fresh || r.calls.Load() != 1 {
		t.Fatalf("Login = %+v, %v; renewals %d", s, err, r.calls.Load())
	}
	stuck := t.TempDir()
	codexFile(t, stuck, chatgptAuth(fakeJWT(t0.Add(-time.Hour)), "acct-1", t0))
	if _, err := hostLogins(stuck, nil, &renewer{}).Login(context.Background(), LoginChatGPT); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "Codex") {
		t.Fatalf("an expired login Codex did not renew: %v", err)
	}
}

func TestHostLogins_CodexWithAKey(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	codexFile(t, home, map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-file"})
	h := hostLogins(home, nil, nil)
	if h.CodexLogin() != LoginOpenAI {
		t.Fatal("Codex with an API key was taken for a ChatGPT login")
	}
	if s, err := h.Login(ctx, LoginOpenAI); err != nil || s.Token != "sk-file" || s.Kind != KindAPIKey {
		t.Fatalf("Login = %+v, %v", s, err)
	}
	if _, err := h.Login(ctx, LoginChatGPT); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("a ChatGPT login of a key: %v", err)
	}
	for _, name := range []string{"CODEX_API_KEY", "OPENAI_API_KEY"} {
		e := hostLogins(t.TempDir(), map[string]string{name: "sk-" + name}, nil)
		if e.CodexLogin() != LoginOpenAI {
			t.Fatalf("%s: not an API key", name)
		}
		if s, _ := e.Login(ctx, LoginOpenAI); s.Token != "sk-"+name {
			t.Fatalf("%s: %+v", name, s)
		}
	}
}

func TestHostLogins_CodexNotSignedIn(t *testing.T) {
	h := hostLogins(t.TempDir(), nil, nil)
	for _, name := range []string{LoginChatGPT, LoginOpenAI} {
		if _, err := h.Login(context.Background(), name); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "Codex") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if h.CodexLogin() != LoginChatGPT {
		t.Fatal("no login at all is taken for an API key")
	}
	if _, err := h.Login(context.Background(), "github"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("an unknown login: %v", err)
	}
}

func TestHostLogins_Status(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	claudeFile(t, home, "secret-claude", t0.Add(3*time.Hour))
	codexFile(t, home, chatgptAuth(fakeJWT(t0.Add(9*24*time.Hour)), "acct-1", t0.Add(-24*time.Hour)))
	got := hostLogins(home, nil, nil).Status(ctx)
	if len(got) != 3 || got[2].Backend != BackendAgy {
		t.Fatalf("Status = %+v", got)
	}
	claude, codex := got[0], got[1]
	if claude.Backend != BackendClaude || claude.Kind != "subscription" || claude.Plan != "team" || !claude.Expires.Equal(t0.Add(3*time.Hour)) || !strings.HasSuffix(claude.From, ".credentials.json") {
		t.Fatalf("claude = %+v", claude)
	}
	if codex.Backend != BackendCodex || codex.Kind != "chatgpt" || !codex.Renewed.Equal(t0.Add(-24*time.Hour)) || codex.Expires.Unix() != t0.Add(9*24*time.Hour).Unix() {
		t.Fatalf("codex = %+v", codex)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "secret-claude") || strings.Contains(string(data), "acct-1") {
		t.Fatalf("the status carries a login: %s", data)
	}

	keys := hostLogins(t.TempDir(), map[string]string{"ANTHROPIC_API_KEY": "k", "OPENAI_API_KEY": "k"}, nil).Status(ctx)
	if keys[0].Kind != KindAPIKey || keys[0].From != "ANTHROPIC_API_KEY" || keys[1].Kind != KindAPIKey || keys[1].From != "OPENAI_API_KEY" {
		t.Fatalf("keys = %+v", keys)
	}
	keyed := t.TempDir()
	codexFile(t, keyed, map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-file"})
	if s := hostLogins(keyed, nil, nil).Status(ctx)[1]; s.Kind != KindAPIKey || !strings.HasSuffix(s.From, "auth.json") {
		t.Fatalf("Codex's key in its file: %+v", s)
	}
	defer func(was bool) { claudeInKeychain = was }(claudeInKeychain)
	claudeInKeychain = false
	none := hostLogins(t.TempDir(), nil, nil).Status(ctx)
	if none[0].Kind != "" || none[0].Problem == "" || strings.HasPrefix(none[0].Problem, ErrNoLogin.Error()) || none[1].Kind != "" || none[1].Problem == "" {
		t.Fatalf("none = %+v", none)
	}
}

func TestJWTExpiry(t *testing.T) {
	exp := t0.Add(time.Hour)
	if got := jwtExpiry(fakeJWT(exp)); !got.Equal(exp) {
		t.Fatalf("jwtExpiry = %v", got)
	}
	for _, bad := range []string{"", "opaque", "a.b", "a.!!!.c", "a." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"x"}`)) + ".c"} {
		if !jwtExpiry(bad).IsZero() {
			t.Errorf("jwtExpiry(%q) is not zero", bad)
		}
	}
}

func newClaudeRequest() (*http.Request, error) {
	req, err := http.NewRequest("POST", "https://api.anthropic.com/v1/messages", strings.NewReader("{}"))
	if err == nil {
		req.Header.Set("Authorization", "Bearer awkit-placeholder")
	}
	return req, err
}

// The proxy puts in the login it borrows from the CLI's file.
func TestProxy_BorrowsTheCLIsLogin(t *testing.T) {
	home := t.TempDir()
	claudeFile(t, home, "borrowed-token", time.Now().Add(time.Hour))
	h := start(t, implementerPolicy(), &HostLogins{Home: home, Getenv: env(nil)}, nil)
	c := h.client(t)
	req, _ := newClaudeRequest()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := h.up.requests(); len(got) != 1 || got[0].Header.Get("Authorization") != "Bearer borrowed-token" {
		t.Fatalf("the upstream got %+v", got)
	}
}
