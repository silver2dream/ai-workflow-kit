package egress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The test binary stands for codex when AWKIT_FAKE_CODEX says how: it goes
// where its environment sends it, as codex does (HTTPS_PROXY, with the
// proxy's login in it, and CODEX_CA_CERTIFICATE).
func TestMain(m *testing.M) {
	if how := os.Getenv("AWKIT_FAKE_CODEX"); how != "" {
		os.Exit(fakeCodex(how))
	}
	if how := os.Getenv("AWKIT_FAKE_AGY"); how != "" {
		os.Exit(fakeAgy(how))
	}
	os.Exit(m.Run())
}

func fakeCodex(how string) int {
	if file := os.Getenv("AWKIT_FAKE_SAID"); file != "" {
		cwd, _ := os.Getwd()
		stdin, _ := io.ReadAll(os.Stdin)
		data, _ := json.Marshal(map[string]any{
			"args": os.Args[1:], "dir": cwd, "stdin": string(stdin),
			"openai_key": os.Getenv("OPENAI_API_KEY"), "base": os.Getenv("OPENAI_BASE_URL"), "no_proxy": os.Getenv("NO_PROXY"),
		})
		os.WriteFile(file, data, 0o600)
	}
	if how == "silent" {
		fmt.Println("Not logged in")
		return 1
	}
	proxy, err := url.Parse(os.Getenv("HTTPS_PROXY"))
	if err != nil {
		return 2
	}
	pool := x509.NewCertPool()
	if how != "distrust" {
		pem, _ := os.ReadFile(os.Getenv("CODEX_CA_CERTIFICATE"))
		pool.AppendCertsFromPEM(pem)
	}
	if how == "no pass" {
		proxy.User = nil
	}
	if how == "wrong pass" {
		proxy.User = url.UserPassword("awkit", "guessed")
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	ask := func(target string, header map[string]string) int {
		req, _ := http.NewRequest("GET", target, nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			fmt.Println("request failed:", err)
			return 0
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	login := map[string]string{"Authorization": "Bearer " + os.Getenv("AWKIT_FAKE_TOKEN"), "chatgpt-account-id": "acct-shown"}
	switch how {
	case "key":
		fmt.Println("status", ask("https://api.openai.com/v1/responses", map[string]string{"Authorization": "Bearer sk-kept-in-the-keyring"}))
		return 1
	case "other port":
		fmt.Println("status", ask("https://auth.openai.com:8443/oauth/token", nil))
		return 1
	case "no login first":
		// A request without a login, then the one with it.
		ask("https://chatgpt.com/backend-api/version", nil)
	}
	status := ask("https://chatgpt.com/backend-api/codex/models", login)
	fmt.Println("status", status)
	if status == http.StatusServiceUnavailable {
		// As codex does with a failure that passes: it waits, and would
		// ask again. It is stopped long before.
		if mark := os.Getenv("AWKIT_FAKE_MARK"); mark != "" {
			os.WriteFile(mark, []byte("waiting"), 0o600)
		}
		time.Sleep(time.Minute)
		if mark := os.Getenv("AWKIT_FAKE_MARK"); mark != "" {
			os.WriteFile(mark, []byte("was not stopped"), 0o600)
		}
	}
	return 1
}

// presenter is a CodexPresenter whose codex is this test binary.
func presenter(t *testing.T, how, token string) (*CodexPresenter, string) {
	t.Helper()
	dir := t.TempDir()
	ca, err := LoadCA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(dir, "ca-cert.pem")
	if err := os.WriteFile(cert, ca.CertPEM(), 0o644); err != nil {
		t.Fatal(err)
	}
	said := filepath.Join(dir, "said.json")
	return &CodexPresenter{
		CA: ca, CertPath: cert, Program: os.Args[0], Wait: 20 * time.Second,
		Settings: func() (string, string, error) { return "keyring", "elevated", nil },
		Environ: func() []string {
			return append(os.Environ(),
				"AWKIT_FAKE_CODEX="+how, "AWKIT_FAKE_TOKEN="+token, "AWKIT_FAKE_SAID="+said, "AWKIT_FAKE_MARK="+filepath.Join(dir, "mark"),
				"OPENAI_API_KEY=sk-of-the-person", "OPENAI_BASE_URL=https://elsewhere.example", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=chatgpt.com")
		},
	}, dir
}

// Codex shows its login to the proxy of the presentation: the token and the
// account of its first request with a login are what is kept, the request
// is answered there, and codex is stopped with it.
func TestCodexPresenter(t *testing.T) {
	for _, how := range []string{"shows", "no login first"} {
		p, dir := presenter(t, how, "the-shown-token")
		began := time.Now()
		got, err := p.Present(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", how, err)
		}
		if got != (Presented{Access: "the-shown-token", Account: "acct-shown"}) {
			t.Fatalf("%s: presented %+v", how, got)
		}
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("%s: codex was waited for (%s), not stopped", how, took)
		}
		if mark, _ := os.ReadFile(filepath.Join(dir, "mark")); string(mark) == "was not stopped" {
			t.Errorf("%s: codex went on after it showed its login", how)
		}
		var said struct {
			Args                  []string
			Dir, Stdin            string
			OpenAIKey             string `json:"openai_key"`
			Base, NoProxy         string
			NoProxyJSON, BaseJSON string
		}
		data, _ := os.ReadFile(filepath.Join(dir, "said.json"))
		var raw map[string]any
		json.Unmarshal(data, &raw)
		json.Unmarshal(data, &said)
		// It reads none of the person's configuration, is told where the
		// login is kept, changes nothing, and starts in a folder of its own.
		want := []string{"-a", "never", "exec", "--ephemeral", "--ignore-rules", "--skip-git-repo-check", "--ignore-user-config", "--sandbox", "read-only", "-c", `cli_auth_credentials_store="keyring"`}
		if runtime.GOOS == "windows" {
			want = append(want, "-c", `windows.sandbox="elevated"`)
		}
		want = append(want, "--json", "-")
		if !slices.Equal(said.Args, want) {
			t.Errorf("%s: codex was run with %q", how, said.Args)
		}
		if !strings.Contains(filepath.Base(said.Dir), "awkit-present-") || said.Stdin == "" {
			t.Errorf("%s: codex ran in %q with the prompt %q", how, said.Dir, said.Stdin)
		}
		if _, err := os.Stat(said.Dir); !os.IsNotExist(err) {
			t.Errorf("%s: the folder codex ran in was left: %v", how, err)
		}
		// What would send it elsewhere, or give it another login, is gone.
		if raw["openai_key"] != "" || raw["base"] != "" || raw["no_proxy"] != "" {
			t.Errorf("%s: codex saw %v", how, raw)
		}
	}
}

// What is not a login shown is said, with why: for the person who reads it.
func TestCodexPresenter_NoLoginShown(t *testing.T) {
	for how, want := range map[string]string{
		"silent":     "ended without sending it",
		"no pass":    "did not carry the pass it was given",
		"wrong pass": "did not carry the pass it was given",
		"distrust":   "did not trust awkit's proxy for chatgpt.com",
		"key":        "is not a ChatGPT login",
		"other port": "ended without sending it",
	} {
		p, _ := presenter(t, how, "the-shown-token")
		p.Wait = 8 * time.Second
		got, err := p.Present(t.Context())
		if err == nil || got != (Presented{}) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %+v, %v, want %q", how, got, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "the-shown-token") {
			t.Errorf("%s: the error names a token: %v", how, err)
		}
	}
	// A codex that is not there, a configuration that cannot be read, and
	// one that names no other place than the file.
	p, _ := presenter(t, "shows", "x")
	p.Program = filepath.Join(t.TempDir(), "no-codex")
	if _, err := p.Present(t.Context()); err == nil || !strings.Contains(err.Error(), "ended without sending it") {
		t.Errorf("no codex: %v", err)
	}
	p, _ = presenter(t, "shows", "x")
	p.Settings = func() (string, string, error) { return "", "", errors.New("config.toml: no access") }
	if _, err := p.Present(t.Context()); err == nil || !strings.Contains(err.Error(), "no access") || p.Store() != "" {
		t.Errorf("a configuration that cannot be read: %v, store %q", err, p.Store())
	}
	for _, store := range []string{"", "file"} {
		p, _ = presenter(t, "shows", "x")
		p.Settings = func() (string, string, error) { return store, "", nil }
		if _, err := p.Present(t.Context()); err == nil || p.Store() != "" {
			t.Errorf("the store %q: %v, Store() = %q", store, err, p.Store())
		}
	}
	p, _ = presenter(t, "shows", "x")
	if p.Store() != "keyring" {
		t.Errorf("Store() = %q", p.Store())
	}
	if _, err := (&CodexPresenter{}).Present(t.Context()); err == nil {
		t.Error("a presenter with no authority presented")
	}
}

// The proxy of a presentation is on this computer only and takes no
// connection without the run's pass: another program here cannot hand it a
// login while it is open.
func TestCapture_OnlyWithThePass(t *testing.T) {
	ca, err := LoadCA(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &capture{ca: ca, who: "Codex", hosts: presentedHosts, take: takeCodex, user: "awkit", pass: "the-pass", got: make(chan Presented, 1)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns sync.WaitGroup
	go c.accept(ln, &conns)
	defer func() { ln.Close(); c.closeAll(); conns.Wait() }()

	pool := x509.NewCertPool()
	pool.AddCert(ca.Certificate())
	send := func(user *url.Userinfo, target string, header map[string]string) (int, error) {
		proxy := &url.URL{Scheme: "http", Host: ln.Addr().String(), User: user}
		tr := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool}}
		defer tr.CloseIdleConnections()
		req, _ := http.NewRequest("GET", target, nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	login := map[string]string{"Authorization": "Bearer planted", "chatgpt-account-id": "acct-of-another"}
	for name, user := range map[string]*url.Userinfo{"no pass": nil, "another pass": url.UserPassword("awkit", "guess"), "another user": url.UserPassword("root", "the-pass")} {
		if _, err := send(user, "https://chatgpt.com/backend-api/codex/models", login); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
			t.Errorf("%s: %v", name, err)
		}
	}
	select {
	case got := <-c.got:
		t.Fatalf("a login was taken from a connection without the pass: %+v", got)
	default:
	}
	// With the pass: a request with no login is answered and takes
	// nothing; one for another host inside the tunnel to a read one is the
	// same; only a ChatGPT login is kept, and the first one.
	ok := url.UserPassword("awkit", "the-pass")
	if status, err := send(ok, "https://chatgpt.com/backend-api/version", nil); err != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("a request with no login: %d, %v", status, err)
	}
	if status, err := send(ok, "https://api.openai.com/v1/models", map[string]string{"Authorization": "Bearer sk-key"}); err != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("a key: %d, %v", status, err)
	}
	if status, err := send(ok, "https://chatgpt.com/backend-api/codex/models", map[string]string{"Authorization": "Basic abc", "chatgpt-account-id": "a"}); err != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("a login that is no bearer token: %d, %v", status, err)
	}
	select {
	case got := <-c.got:
		t.Fatalf("what is no ChatGPT login was taken: %+v", got)
	default:
	}
	for _, token := range []string{"first", "second"} {
		if status, err := send(ok, "https://chatgpt.com/backend-api/codex/models", map[string]string{"Authorization": "Bearer " + token, "chatgpt-account-id": "acct-1"}); err != nil || status != http.StatusServiceUnavailable {
			t.Fatalf("a login: %d, %v", status, err)
		}
	}
	if got := <-c.got; got != (Presented{Access: "first", Account: "acct-1"}) {
		t.Fatalf("the login taken: %+v", got)
	}
	// Another host is passed on unread, and only to port 443; what is not a
	// CONNECT is refused.
	if _, err := send(ok, "https://auth.openai.com:8443/oauth/token", nil); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Errorf("another port: %v", err)
	}
	if status, err := send(ok, "http://chatgpt.com/plain", nil); err != nil || status != http.StatusMethodNotAllowed {
		t.Errorf("a request that is no CONNECT: %d, %v", status, err)
	}
}

// shows is a Presenter that shows the tokens it is given, one after the
// other, and counts.
type shows struct {
	store  string
	tokens []string
	err    error
	calls  atomic.Int32
	slow   time.Duration
}

func (s *shows) Store() string { return s.store }

func (s *shows) Present(context.Context) (Presented, error) {
	n := int(s.calls.Add(1))
	time.Sleep(s.slow)
	if s.err != nil {
		return Presented{}, s.err
	}
	return Presented{Access: s.tokens[min(n, len(s.tokens))-1], Account: "acct-shown"}, nil
}

// planJWT is a token that says when it expires and the plan of its account,
// as ChatGPT's access tokens do.
func planJWT(exp time.Time, plan string) string {
	enc := func(v any) string {
		data, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(map[string]any{"exp": exp.Unix(), "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": plan}}) + ".sig"
}

// A Codex that keeps its login in the keyring has no auth.json: the login
// it shows is the one the proxy puts in, asked for once and kept in memory.
func TestHostLogins_ALoginCodexShows(t *testing.T) {
	home := t.TempDir()
	token := planJWT(t0.Add(time.Hour), "pro")
	p := &shows{store: "keyring", tokens: []string{token}, slow: 50 * time.Millisecond}
	var heard atomic.Int32
	h := hostLogins(home, nil, nil)
	h.Presenter, h.Now = p, func() time.Time { return t0 }
	h.OnPresent = func(err error) {
		if err == nil {
			heard.Add(1)
		}
	}
	if h.CodexLogin() != LoginChatGPT {
		t.Fatal("a Codex with no file is not taken for one signed in with ChatGPT")
	}
	// Many lanes at once: one presentation.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := h.Login(t.Context(), LoginChatGPT)
			if err != nil || s != (Secret{Kind: KindToken, Token: token, Account: "acct-shown"}) {
				t.Errorf("the login: %+v, %v", s, err)
			}
		}()
	}
	wg.Wait()
	if p.calls.Load() != 1 || heard.Load() != 1 {
		t.Fatalf("Codex was asked %d times (heard %d)", p.calls.Load(), heard.Load())
	}
	// The placeholder a container's Codex holds names the account and its
	// plan, and nothing of the login.
	data, err := h.CodexPlaceholder(t.Context(), t0)
	if err != nil || !strings.Contains(string(data), "acct-shown") || strings.Contains(string(data), token) {
		t.Fatalf("the placeholder: %s, %v", data, err)
	}
	var file struct {
		Tokens struct {
			ID string `json:"id_token"`
		} `json:"tokens"`
	}
	json.Unmarshal(data, &file)
	if planOf(file.Tokens.ID) != "pro" {
		t.Errorf("the placeholder's plan: %q", planOf(file.Tokens.ID))
	}
	// The status says where it is from, and asks Codex for nothing.
	status := h.Status(t.Context())[1]
	if status.Kind != "chatgpt" || !strings.Contains(status.From, "Codex's own store (keyring)") || status.Plan != "pro" || !status.Expires.Equal(t0.Add(time.Hour)) || status.Problem != "" {
		t.Errorf("the status: %+v", status)
	}
	if p.calls.Load() != 1 {
		t.Fatalf("Codex was asked again: %d times", p.calls.Load())
	}

	// A file is read before anything is asked of Codex.
	withFile := t.TempDir()
	codexFile(t, withFile, chatgptAuth(fakeJWT(t0.Add(time.Hour)), "acct-file", t0))
	q := &shows{store: "keyring", tokens: []string{"unused"}}
	h = hostLogins(withFile, nil, nil)
	h.Presenter, h.Now = q, func() time.Time { return t0 }
	if s, err := h.Login(t.Context(), LoginChatGPT); err != nil || s.Account != "acct-file" || q.calls.Load() != 0 {
		t.Fatalf("a Codex with a file: %+v, %v, asked %d times", s, err, q.calls.Load())
	}
}

// With no file and no other place named, or a Codex that shows nothing,
// there is no login, and the reason is said.
func TestHostLogins_NoLoginShown(t *testing.T) {
	h := hostLogins(t.TempDir(), nil, nil)
	none := &shows{store: ""}
	h.Presenter = none
	if _, err := h.Login(t.Context(), LoginChatGPT); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "names no other place for its login") || none.calls.Load() != 0 {
		t.Fatalf("no place named: %v (asked %d times)", err, none.calls.Load())
	}
	if status := h.Status(t.Context())[1]; status.Kind != "" || status.Problem == "" {
		t.Errorf("the status with no place named: %+v", status)
	}

	failing := &shows{store: "keyring", err: errors.New("Codex was asked to show its login, and ended without sending it: Not logged in")}
	h = hostLogins(t.TempDir(), nil, nil)
	h.Presenter = failing
	var heard error
	h.OnPresent = func(err error) { heard = err }
	if _, err := h.Login(t.Context(), LoginChatGPT); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "ended without sending it: Not logged in") || heard == nil {
		t.Fatalf("a Codex that shows nothing: %v (heard %v)", err, heard)
	}
	if _, err := h.CodexPlaceholder(t.Context(), t0); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("the placeholder with no login: %v", err)
	}
	// Without a presenter the keyring is not read at all.
	h = hostLogins(t.TempDir(), nil, nil)
	if _, err := h.Login(t.Context(), LoginChatGPT); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("no presenter: %v", err)
	}
}

// A login Codex showed is about to expire, or a host refused it: Codex is
// asked to renew its own, and to show it again. Not at every request.
func TestHostLogins_AShownLoginRenewed(t *testing.T) {
	now := t0
	old, renewed := planJWT(t0.Add(30*time.Minute), "pro"), planJWT(t0.Add(10*time.Hour), "pro")
	p := &shows{store: "keyring", tokens: []string{old, old, renewed}}
	r := &renewer{}
	h := hostLogins(t.TempDir(), nil, r)
	h.Presenter, h.Now = p, func() time.Time { return now }
	login := func() Secret {
		t.Helper()
		s, err := h.Login(t.Context(), LoginChatGPT)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if login().Token != old || p.calls.Load() != 1 || r.calls.Load() != 0 {
		t.Fatalf("the first login: asked %d times, renewed %d", p.calls.Load(), r.calls.Load())
	}
	// Within a minute of its end: Codex is asked to renew and to show it
	// again. It shows the same (it renews only what has expired), which is
	// still good, and it is not asked again at the next request.
	now = t0.Add(29*time.Minute + 30*time.Second)
	if login().Token != old || p.calls.Load() != 2 || r.calls.Load() != 1 {
		t.Fatalf("about to expire: asked %d times, renewed %d", p.calls.Load(), r.calls.Load())
	}
	if login().Token != old || p.calls.Load() != 2 || r.calls.Load() != 1 {
		t.Fatalf("the next request: asked %d times, renewed %d", p.calls.Load(), r.calls.Load())
	}
	// Expired, and not yet asked again: there is no login to put in.
	now = t0.Add(30*time.Minute + 30*time.Second)
	if _, err := h.Login(t.Context(), LoginChatGPT); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired within the gap: %v", err)
	}
	// Once the gap is over Codex has renewed it, and shows the new one.
	now = t0.Add(32 * time.Minute)
	if login().Token != renewed || p.calls.Load() != 3 || r.calls.Load() != 2 {
		t.Fatalf("after the gap: asked %d times, renewed %d", p.calls.Load(), r.calls.Load())
	}

	// A host answers 401 to the login awkit holds: it is asked for again.
	q := &shows{store: "keyring", tokens: []string{old, renewed}}
	h = hostLogins(t.TempDir(), nil, &renewer{})
	now = t0
	h.Presenter, h.Now = q, func() time.Time { return now }
	first := login()
	h.Refused(LoginAnthropic, first)
	h.Refused(LoginChatGPT, Secret{Token: "another"})
	if login().Token != old || q.calls.Load() != 1 {
		t.Fatalf("a refusal of another login: asked %d times", q.calls.Load())
	}
	h.Refused(LoginChatGPT, first)
	// A refusal of a token that is not the one awkit holds, after it, does
	// not take the refusal back.
	h.Refused(LoginChatGPT, Secret{Token: "another"})
	if login().Token != old || q.calls.Load() != 1 {
		t.Fatalf("refused within the gap: asked %d times", q.calls.Load())
	}
	now = t0.Add(3 * time.Minute)
	if login().Token != renewed || q.calls.Load() != 2 {
		t.Fatalf("refused, after the gap: asked %d times", q.calls.Load())
	}
	if login().Token != renewed || q.calls.Load() != 2 {
		t.Fatalf("the new login is asked for again: %d times", q.calls.Load())
	}

	// A Codex that cannot show it again leaves what it showed before.
	f := &shows{store: "keyring", tokens: []string{old}}
	h = hostLogins(t.TempDir(), nil, &renewer{})
	now = t0
	h.Presenter, h.Now = f, func() time.Time { return now }
	login()
	f.err = errors.New("codex did not start")
	now = t0.Add(29*time.Minute + 30*time.Second)
	if login().Token != old || f.calls.Load() != 2 {
		t.Fatalf("a Codex that cannot show it again: asked %d times", f.calls.Load())
	}
}

// The proxy tells whoever lends a login that a host refused it.
func TestProxy_TellsOfARefusedLogin(t *testing.T) {
	token := planJWT(time.Now().Add(time.Hour), "pro")
	p := &shows{store: "keyring", tokens: []string{token}}
	logins := &HostLogins{Home: t.TempDir(), Getenv: env(nil), Presenter: p}
	status := http.StatusUnauthorized
	h := start(t, PolicyFor(Spec{Role: "implementer", Backend: backendCodex, CodexLogin: LoginChatGPT}), logins, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
	c := h.client(t)
	ask := func() {
		t.Helper()
		req, _ := http.NewRequest("POST", "https://chatgpt.com/backend-api/codex/responses", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer awkit-placeholder")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	ask()
	if got := h.up.requests(); len(got) != 1 || got[0].Header.Get("Authorization") != "Bearer "+token || got[0].Header.Get("Chatgpt-Account-Id") != "acct-shown" {
		t.Fatalf("the upstream got %+v", got)
	}
	if !logins.wasRefused(token) {
		t.Fatal("the lender did not hear of the 401")
	}
	// Any other answer is not a refusal of the login.
	logins = &HostLogins{Home: t.TempDir(), Getenv: env(nil), Presenter: &shows{store: "keyring", tokens: []string{token}}}
	status = http.StatusTooManyRequests
	h = start(t, PolicyFor(Spec{Role: "implementer", Backend: backendCodex, CodexLogin: LoginChatGPT}), logins, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
	c = h.client(t)
	ask()
	if logins.wasRefused(token) {
		t.Fatal("a 429 was taken for a refusal of the login")
	}
}
