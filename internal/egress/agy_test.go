package egress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeAgy is this test binary run as agy (AWKIT_FAKE_AGY): it says what it
// was run with, and sends its login as agy does, through the proxy it was
// given and trusting the authority AGY_CA_CERT names.
func fakeAgy(how string) int {
	if file := os.Getenv("AWKIT_FAKE_SAID"); file != "" {
		cwd, _ := os.Getwd()
		stdin, _ := io.ReadAll(os.Stdin)
		data, _ := json.Marshal(map[string]any{
			"args": os.Args[1:], "dir": cwd, "stdin": string(stdin),
			"ca": os.Getenv("AGY_CA_CERT"), "no_update": os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE"), "no_proxy": os.Getenv("NO_PROXY"),
			"file_login": os.Getenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE"), "api_key": os.Getenv("GEMINI_API_KEY"), "adc": os.Getenv("AGY_ADC_AUTH"),
		})
		os.WriteFile(file, data, 0o600)
	}
	if how == "silent" {
		fmt.Println("Error: authentication required. Run 'agy' to log in, then retry.")
		return 1
	}
	proxy, err := url.Parse(os.Getenv("HTTPS_PROXY"))
	if err != nil {
		return 2
	}
	pool := x509.NewCertPool()
	if how != "distrust" {
		pem, _ := os.ReadFile(os.Getenv("AGY_CA_CERT"))
		pool.AppendCertsFromPEM(pem)
	}
	if how == "no pass" {
		proxy.User = nil
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	host, token := AgyHost, os.Getenv("AWKIT_FAKE_TOKEN")
	switch how {
	case "other host":
		host = "cloudcode-pa.googleapis.com"
	case "placeholder":
		token = Placeholder
	}
	req, _ := http.NewRequest("POST", "https://"+host+"/v1internal:loadCodeAssist", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("request failed:", err)
		return 1
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	fmt.Println("status", resp.StatusCode)
	if resp.StatusCode == http.StatusServiceUnavailable && how != "placeholder" {
		// As agy does with a failure that passes: it would ask again. It is
		// stopped long before.
		mark := os.Getenv("AWKIT_FAKE_MARK")
		os.WriteFile(mark, []byte("waiting"), 0o600)
		time.Sleep(time.Minute)
		os.WriteFile(mark, []byte("was not stopped"), 0o600)
	}
	return 1
}

// agyPresenter is an AgyPresenter whose agy is this test binary.
func agyPresenter(t *testing.T, how, token string) (*AgyPresenter, string) {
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
	return &AgyPresenter{
		CA: ca, CertPath: cert, Program: os.Args[0], Wait: 20 * time.Second,
		Environ: func() []string {
			return append(os.Environ(),
				"AWKIT_FAKE_AGY="+how, "AWKIT_FAKE_TOKEN="+token, "AWKIT_FAKE_SAID="+filepath.Join(dir, "said.json"), "AWKIT_FAKE_MARK="+filepath.Join(dir, "mark"),
				"HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=googleapis.com", "AGY_CA_CERT=/of/the/person.pem",
				"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "GEMINI_API_KEY=of-the-person", "AGY_ADC_AUTH=true", "AGY_CLI_DISABLE_AUTO_UPDATE=false")
		},
	}, dir
}

// agy shows its login to the proxy of the presentation: the token of its
// first request with one is what is kept, the request is answered there as
// a passing failure, and agy is stopped with it. It is run with a folder of
// its own for its settings, in a folder of its own, trusting awkit's
// authority, and with nothing of the person's that would send it elsewhere,
// give it another login, or have it update itself.
func TestAgyPresenter(t *testing.T) {
	for _, how := range []string{"shows", "other host"} {
		p, dir := agyPresenter(t, how, "ya29.the-shown-token")
		began := time.Now()
		got, err := p.Present(t.Context())
		if err != nil || got != "ya29.the-shown-token" {
			t.Fatalf("%s: %q, %v", how, got, err)
		}
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("%s: agy was waited for (%s), not stopped", how, took)
		}
		if mark, _ := os.ReadFile(filepath.Join(dir, "mark")); string(mark) == "was not stopped" {
			t.Errorf("%s: agy went on after it showed its login", how)
		}
		var said struct {
			Args                           []string
			Dir, Stdin, CA                 string
			NoUpdate                       string `json:"no_update"`
			NoProxy                        string `json:"no_proxy"`
			FileLogin                      string `json:"file_login"`
			APIKey                         string `json:"api_key"`
			ADC                            string
			unusedA, unusedB, unusedC, pad string
		}
		data, _ := os.ReadFile(filepath.Join(dir, "said.json"))
		if err := json.Unmarshal(data, &said); err != nil {
			t.Fatalf("%s: what agy was run with: %v", how, err)
		}
		if len(said.Args) != 6 || said.Args[0] != "--gemini_dir" || filepath.Base(said.Args[1]) != "agy" ||
			!slices.Equal(said.Args[2:], []string{"--input-format", "stream-json", "--output-format", "stream-json"}) {
			t.Errorf("%s: agy was run with %q", how, said.Args)
		}
		// Its folder and the one it runs in are of the presentation alone,
		// and gone with it.
		if filepath.Base(said.Dir) != "work" || !strings.Contains(filepath.Base(filepath.Dir(said.Dir)), "awkit-present-") || filepath.Dir(said.Args[1]) != filepath.Dir(said.Dir) {
			t.Errorf("%s: agy ran in %q with the folder %q", how, said.Dir, said.Args[1])
		}
		if _, err := os.Stat(filepath.Dir(said.Dir)); !os.IsNotExist(err) {
			t.Errorf("%s: the presentation's folder was left: %v", how, err)
		}
		if !strings.Contains(said.Stdin, `"event":"user"`) || !strings.HasSuffix(said.Stdin, "\n") {
			t.Errorf("%s: the prompt: %q", how, said.Stdin)
		}
		if said.CA != p.CertPath || said.NoUpdate != "true" || said.NoProxy != "" || said.FileLogin != "" || said.APIKey != "" || said.ADC != "" {
			t.Errorf("%s: agy saw %s", how, data)
		}
	}
}

// What is not a login shown is said, with why, and never the token.
func TestAgyPresenter_NoLoginShown(t *testing.T) {
	for how, want := range map[string]string{
		"silent":      "ended without sending it",
		"no pass":     "did not carry the pass it was given (a agy that does not send a proxy's login?)",
		"distrust":    "did not trust awkit's proxy for " + AgyHost,
		"placeholder": "is awkit's placeholder, not a login of this computer",
	} {
		p, _ := agyPresenter(t, how, "ya29.the-shown-token")
		p.Wait = 8 * time.Second
		got, err := p.Present(t.Context())
		if err == nil || got != "" || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "agy was asked to show its login, and ") {
			t.Errorf("%s: %q, %v, want %q", how, got, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "the-shown-token") {
			t.Errorf("%s: the error names a token: %v", how, err)
		}
	}
	p, _ := agyPresenter(t, "shows", "x")
	p.Program = filepath.Join(t.TempDir(), "no-agy")
	if _, err := p.Present(t.Context()); err == nil || !strings.Contains(err.Error(), "ended without sending it") {
		t.Errorf("no agy: %v", err)
	}
	for _, p := range []*AgyPresenter{{}, {CertPath: "x"}} {
		if _, err := p.Present(t.Context()); err == nil || !strings.Contains(err.Error(), "no authority") {
			t.Errorf("a presenter with no authority: %v", err)
		}
	}
	// An authority agy cannot be told of (no file of its certificate) is
	// none: agy is not run.
	p, dir := agyPresenter(t, "shows", "x")
	p.CertPath = ""
	if _, err := p.Present(t.Context()); err == nil || !strings.Contains(err.Error(), "no authority") {
		t.Errorf("a presenter with no certificate file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "said.json")); !os.IsNotExist(err) {
		t.Error("agy was run with no authority to trust")
	}
}

// What a container's agy may ask (design.md §5.5, 5.2b): its model service
// by path, with its login; what it asks on its own is refused without a
// verdict; its account's profile is answered as not available; nothing else
// on that host goes through.
func TestAgyRules(t *testing.T) {
	p := PolicyFor(Spec{Role: "implementer", Backend: BackendAgy})
	if hosts := p.Hosts(); !slices.Equal(hosts, []string{AgyHost}) {
		t.Errorf("the hosts allowed: %v", hosts)
	}
	for _, host := range []string{"play.googleapis.com", "aicode.googleapis.com", "oauth2.googleapis.com", "accounts.google.com", "cloudcode-pa.googleapis.com"} {
		if !slices.Contains(p.BackgroundHosts, host) {
			t.Errorf("%s is no background host", host)
		}
	}
	if slices.Contains(p.BackgroundHosts, "www.googleapis.com") || slices.Contains(p.BackgroundHosts, AgyHost) {
		t.Errorf("a host with a rule is a background host: %v", p.BackgroundHosts)
	}
	rule, ok := p.rule(AgyHost)
	if !ok || rule.Login != LoginAgy || loginHosts[LoginAgy] != AgyHost || rule.WebSocket || rule.Closed {
		t.Fatalf("the model service's rule: %+v", rule)
	}
	req := func(method, path string) *http.Request {
		r, _ := http.NewRequest(method, "https://x"+path, nil)
		return r
	}
	for _, path := range []string{"/v1internal:loadCodeAssist", "/v1internal:fetchUserInfo", "/v1internal:fetchAvailableModels", "/v1internal:streamGenerateContent", "/v1internal:listExperiments"} {
		if ref := rule.check(req("POST", path), nil); ref != nil {
			t.Errorf("%s: %+v", path, ref)
		}
		if ref := rule.check(req("GET", path), nil); ref == nil || ref.Rule != RuleVersion+"#method" {
			t.Errorf("GET %s: %+v", path, ref)
		}
	}
	for _, path := range []string{"/v1internal:fetchAdminControls", "/v1internal:retrieveUserQuotaSummary", "/v1internal:writeTrajectoryAcls", "/v1internal:recordTrajectoryAnalytics", "/v1internal/cascadeNuxes"} {
		if ref := rule.check(req("POST", path), nil); ref == nil || !ref.Background || ref.Unavailable {
			t.Errorf("%s: %+v", path, ref)
		}
	}
	// A path of the service that is neither is the agent's doing.
	for _, path := range []string{"/v1internal:generateContent", "/v1internal:streamGenerateContentX", "/v1internal", "/v1internal:loadCodeAssist/../x"} {
		if ref := rule.check(req("POST", path), nil); ref == nil || ref.Background || ref.Rule != RuleVersion+"#path" {
			t.Errorf("%s: %+v", path, ref)
		}
	}
	profile, ok := p.rule("www.googleapis.com")
	if !ok || profile.Login != "" || !profile.Closed {
		t.Fatalf("the profile's rule: %+v", profile)
	}
	if ref := profile.check(req("GET", "/oauth2/v2/userinfo"), nil); ref == nil || !ref.Unavailable || !ref.Background {
		t.Errorf("the profile: %+v", ref)
	}
	for _, path := range []string{"/oauth2/v2/tokeninfo", "/drive/v3/files", "/oauth2/v2/userinfox"} {
		if ref := profile.check(req("GET", path), nil); ref == nil || ref.Unavailable || ref.Background || !strings.Contains(ref.Reason, "nothing is allowed on www.googleapis.com") {
			t.Errorf("%s: %+v", path, ref)
		}
	}
	// Another backend has neither.
	if _, ok := PolicyFor(Spec{Role: "implementer", Backend: "claude-code"}).rule(AgyHost); ok {
		t.Error("Claude Code may reach agy's service")
	}
	h := http.Header{}
	if err := putLogin(h, LoginAgy, Secret{Kind: KindToken, Token: "ya29.x"}); err != nil || h.Get("Authorization") != "Bearer ya29.x" || len(h) != 1 {
		t.Errorf("the login put in: %v, %v", h, err)
	}
}

// Through the proxy: the placeholder a container's agy sends is swapped for
// the login, on the model service alone; its account's profile is answered
// 503 by the proxy, with nothing sent on; another path there is refused; and
// only that last one is a verdict.
func TestProxy_Agy(t *testing.T) {
	logins := StaticLogins{LoginAgy: {Kind: KindToken, Token: "ya29.the-real-token"}}
	h := start(t, PolicyFor(Spec{Role: "implementer", Backend: BackendAgy}), logins, nil)
	c := h.client(t)
	ask := func(method, target string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, target, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+Placeholder)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(body)
	}
	if status, body := ask("POST", "https://"+AgyHost+"/v1internal:streamGenerateContent?alt=sse"); status != 200 || body != "answered /v1internal:streamGenerateContent" {
		t.Fatalf("the model: %d %q", status, body)
	}
	if status, body := ask("POST", "https://"+AgyHost+"/v1internal:recordTrajectoryAnalytics"); status != http.StatusForbidden || !strings.Contains(body, "makes on its own") {
		t.Errorf("its analytics: %d %q", status, body)
	}
	if status, body := ask("GET", "https://www.googleapis.com/oauth2/v2/userinfo"); status != http.StatusServiceUnavailable || !strings.Contains(body, "not available to the dispatch") {
		t.Errorf("its profile: %d %q", status, body)
	}
	if status, _ := ask("GET", "https://www.googleapis.com/drive/v3/files"); status != http.StatusForbidden {
		t.Errorf("another path of the profile's host: %d", status)
	}
	got := h.up.requests()
	if len(got) != 1 || got[0].Header.Get("Authorization") != "Bearer ya29.the-real-token" || got[0].Host != AgyHost || got[0].Query != "alt=sse" {
		t.Fatalf("what reached a host: %+v", got)
	}
	done(c)
	conns := h.recorder.wait(t, 2)
	for _, ev := range conns {
		switch ev.Host {
		case AgyHost:
			if ev.Login != LoginAgy || ev.LoginPut != 1 || len(ev.Refused) != 1 || !ev.Refused[0].Background {
				t.Errorf("the model service's event: %+v", ev)
			}
		case "www.googleapis.com":
			if ev.Login != "" || ev.LoginPut != 0 || len(ev.Refused) != 2 || !ev.Refused[0].Background || ev.Refused[1].Background {
				t.Errorf("the profile's event: %+v", ev)
			}
		default:
			t.Errorf("an event of %s", ev.Host)
		}
	}
	verdicts := h.recorder.verdictsSoFar()
	if len(verdicts) != 1 || !strings.Contains(verdicts[0].Reason, "nothing is allowed on www.googleapis.com") {
		t.Errorf("verdicts: %+v", verdicts)
	}
}

// shower stands for agy: it shows the tokens it is given, in order, or fails.
type shower struct {
	tokens []string
	err    error
	asked  int
}

func (s *shower) Present(context.Context) (string, error) {
	s.asked++
	if s.err != nil {
		return "", s.err
	}
	if s.asked > len(s.tokens) {
		return s.tokens[len(s.tokens)-1], nil
	}
	return s.tokens[s.asked-1], nil
}

// agyHost is a HostLogins whose agy is s, whose clock is *now, whose tokens
// expire when expires says, and which keeps how long it waited.
func agyHost(s AgyShower, now *time.Time, expires map[string]time.Time) (*HostLogins, *[]time.Duration) {
	var slept []time.Duration
	h := &HostLogins{
		Agy: s,
		Now: func() time.Time { return *now },
		Sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			*now = now.Add(d)
			return nil
		},
		AgyExpiry: func(_ context.Context, token string) (time.Time, error) {
			if at, ok := expires[token]; ok {
				return at, nil
			}
			return time.Time{}, errors.New("no answer")
		},
	}
	return h, &slept
}

// The login agy shows is kept while it is good, asked for again as it is
// about to expire (once agy itself would renew it, not before), and again
// when a host refuses it, but not at every request.
func TestHostLogins_Agy(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := &shower{tokens: []string{"first", "second", "third"}}
	h, slept := agyHost(s, &now, map[string]time.Time{"first": t0.Add(time.Hour), "second": t0.Add(2 * time.Hour), "third": t0.Add(3 * time.Hour)})
	var heard []error
	h.OnAgyPresent = func(err error) { heard = append(heard, err) }
	login := func() string {
		t.Helper()
		got, err := h.Login(ctx, LoginAgy)
		if err != nil || got.Kind != KindToken || got.Account != "" {
			t.Fatalf("Login = %+v, %v", got, err)
		}
		return got.Token
	}
	// Shown once, and lent from memory after.
	if login() != "first" || login() != "first" || s.asked != 1 || len(heard) != 1 || heard[0] != nil {
		t.Fatalf("asked %d times, heard %v", s.asked, heard)
	}
	now = t0.Add(time.Hour - 16*time.Second)
	if login() != "first" || s.asked != 1 {
		t.Fatalf("16 seconds before it expires: asked %d times", s.asked)
	}
	// Within 15 seconds of its end: agy is asked once it renews (9 seconds
	// before), so the wait is to then.
	now = t0.Add(time.Hour - 13*time.Second)
	if login() != "second" || s.asked != 2 || !slices.Equal(*slept, []time.Duration{4 * time.Second}) {
		t.Fatalf("as it expires: asked %d times, waited %v", s.asked, *slept)
	}
	// Refused by the host: asked for again, but not within two minutes of
	// the last time, while what there is still holds.
	h.Refused(LoginAgy, Secret{Token: "another"})
	if login() != "second" || s.asked != 2 {
		t.Fatal("a refusal of another token had agy asked")
	}
	h.Refused(LoginChatGPT, Secret{Token: "second"})
	if login() != "second" || s.asked != 2 {
		t.Fatal("a refusal of Codex's login had agy asked")
	}
	h.Refused(LoginAgy, Secret{Token: "second"})
	now = now.Add(time.Minute)
	if login() != "second" || s.asked != 2 {
		t.Fatal("asked again a minute after the last time")
	}
	now = now.Add(2 * time.Minute)
	if login() != "third" || s.asked != 3 || len(*slept) != 1 {
		t.Fatalf("after a refusal: asked %d times, waited %v", s.asked, *slept)
	}
	// The refusal is of the token that was refused, not of the next.
	now = now.Add(10 * time.Minute)
	if login() != "third" || s.asked != 3 {
		t.Fatal("the refusal outlived its token")
	}
}

// What cannot be had of agy: no login at all, none that is good, or none
// that anything says the end of.
func TestHostLogins_AgyFailures(t *testing.T) {
	ctx := context.Background()
	if _, err := (&HostLogins{}).Login(ctx, LoginAgy); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "nothing here has agy show it") {
		t.Errorf("no presenter: %v", err)
	}
	now := t0
	// agy shows none.
	h, _ := agyHost(&shower{err: errors.New("agy was asked to show its login, and ended without sending it")}, &now, nil)
	if _, err := h.Login(ctx, LoginAgy); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "ended without sending it") {
		t.Errorf("none shown: %v", err)
	}
	// One that has expired already.
	h, _ = agyHost(&shower{tokens: []string{"old"}}, &now, map[string]time.Time{"old": t0.Add(-time.Minute)})
	if _, err := h.Login(ctx, LoginAgy); !errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "expired at") || strings.Contains(err.Error(), "old") {
		t.Errorf("an expired login: %v", err)
	}
	// Nothing says when it expires: it is used five minutes, and asked for
	// again.
	s := &shower{tokens: []string{"unknown", "next"}}
	h, _ = agyHost(s, &now, nil)
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "unknown" {
		t.Fatalf("Login = %+v, %v", got, err)
	}
	now = t0.Add(5*time.Minute - 16*time.Second)
	if got, _ := h.Login(ctx, LoginAgy); got.Token != "unknown" || s.asked != 1 {
		t.Errorf("before five minutes: %+v, asked %d times", got, s.asked)
	}
	now = t0.Add(5 * time.Minute)
	if got, _ := h.Login(ctx, LoginAgy); got.Token != "next" || s.asked != 2 {
		t.Errorf("after five minutes: %+v, asked %d times", got, s.asked)
	}
	// agy fails to show it again while the one held still holds: that one
	// is lent. Once it has expired, there is none.
	now = t0
	s = &shower{tokens: []string{"held"}}
	h, _ = agyHost(s, &now, map[string]time.Time{"held": t0.Add(time.Hour)})
	if got, _ := h.Login(ctx, LoginAgy); got.Token != "held" {
		t.Fatal("the first login")
	}
	s.err = errors.New("agy did not send it")
	now = t0.Add(time.Hour - 5*time.Second)
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "held" {
		t.Errorf("a failure while the held one holds: %+v, %v", got, err)
	}
	now = t0.Add(time.Hour + 3*time.Minute)
	if _, err := h.Login(ctx, LoginAgy); !errors.Is(err, ErrNoLogin) {
		t.Errorf("a failure once it expired: %v", err)
	}
	// agy shows the same login again as it expires (it has not renewed
	// it): that one is lent while it holds, and once it has expired agy is
	// asked again, though it was asked a moment ago.
	now = t0
	s = &shower{tokens: []string{"same", "same", "renewed"}}
	h, _ = agyHost(s, &now, map[string]time.Time{"same": t0.Add(time.Hour), "renewed": t0.Add(2 * time.Hour)})
	h.Login(ctx, LoginAgy)
	now = t0.Add(time.Hour - 5*time.Second)
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "same" || s.asked != 2 {
		t.Errorf("the same login shown again: %+v, %v, asked %d times", got, err, s.asked)
	}
	now = t0.Add(time.Hour + 30*time.Second)
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "renewed" || s.asked != 3 {
		t.Errorf("an expired login, half a minute after agy was asked: %+v, %v, asked %d times", got, err, s.asked)
	}
	// A wait that is stopped ends the asking.
	now = t0
	s = &shower{tokens: []string{"held"}}
	h, _ = agyHost(s, &now, map[string]time.Time{"held": t0.Add(time.Hour)})
	h.Login(ctx, LoginAgy)
	h.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	now = t0.Add(time.Hour - 12*time.Second)
	if _, err := h.Login(ctx, LoginAgy); !errors.Is(err, context.Canceled) || s.asked != 1 {
		t.Errorf("a stopped wait: %v, asked %d times", err, s.asked)
	}
}

// Google's token service says when a token expires: it is asked in the
// request's body, and what it answers is read whichever way it says it.
func TestGoogleTokenExpiry(t *testing.T) {
	var asked []string
	answer := `{"exp":"1796202000","expires_in":"3599"}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.String()+" "+string(body))
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	orig := tokenInfoURL
	tokenInfoURL = srv.URL + "/tokeninfo"
	t.Cleanup(func() { tokenInfoURL = orig })

	got, err := googleTokenExpiry(t.Context(), "ya29.secret")
	if err != nil || !got.Equal(time.Unix(1796202000, 0)) {
		t.Fatalf("expiry = %v, %v", got, err)
	}
	if len(asked) != 1 || asked[0] != "POST /tokeninfo access_token=ya29.secret" {
		t.Errorf("asked %q", asked)
	}
	answer = `{"expires_in":120}`
	if got, err := googleTokenExpiry(t.Context(), "t"); err != nil || time.Until(got) < 110*time.Second || time.Until(got) > 125*time.Second {
		t.Errorf("expires_in: %v, %v", got, err)
	}
	for _, bad := range []string{`{"email":"a@example.com"}`, `not json`, `{"exp":"0"}`} {
		answer = bad
		if got, err := googleTokenExpiry(t.Context(), "ya29.secret"); err == nil || !got.IsZero() || strings.Contains(err.Error(), "ya29") {
			t.Errorf("%s: %v, %v", bad, got, err)
		}
	}
	status, answer = http.StatusBadRequest, `{"error":"invalid_token"}`
	if _, err := googleTokenExpiry(t.Context(), "ya29.secret"); err == nil || !strings.Contains(err.Error(), "answered 400") {
		t.Errorf("a refusal: %v", err)
	}
	srv.Close()
	if _, err := googleTokenExpiry(t.Context(), "ya29.secret"); err == nil || strings.Contains(err.Error(), "ya29") {
		t.Errorf("no service: %v", err)
	}
}

// The status says where agy's login would come from, and asks agy nothing.
func TestHostLogins_AgyStatus(t *testing.T) {
	now := t0
	s := &shower{tokens: []string{"ya29.x"}}
	h, _ := agyHost(s, &now, map[string]time.Time{"ya29.x": t0.Add(time.Hour)})

	h.AgyInstalled = func() bool { return false }
	if st := h.AgyStatus(); st.Backend != BackendAgy || st.Kind != "" || !strings.Contains(st.Problem, "agy is not installed") {
		t.Errorf("no agy: %+v", st)
	}
	h.AgyInstalled = func() bool { return true }
	st := h.AgyStatus()
	if st.Kind != "google" || !strings.Contains(st.From, "which agy shows awkit when a container needs it") || !st.Expires.IsZero() || st.Problem != "" || s.asked != 0 {
		t.Errorf("before any was shown: %+v, asked %d times", st, s.asked)
	}
	h.Login(context.Background(), LoginAgy)
	if st := h.AgyStatus(); !st.Expires.Equal(t0.Add(time.Hour)) || s.asked != 1 {
		t.Errorf("after one was shown: %+v", st)
	}
	if strings.Contains(fmt.Sprintf("%+v", h.Status(context.Background())), "ya29") {
		t.Error("the status holds a login")
	}
}

// renews stands for the CLIs' own renewing: it keeps which backend was
// asked, and what agy had been asked to show by then.
type renews struct {
	shower *shower
	asked  []string
	err    error
}

func (r *renews) Renew(_ context.Context, backend string) error {
	r.asked = append(r.asked, fmt.Sprintf("%s before showing %d", backend, r.shower.asked+1))
	return r.err
}

// agy is asked to renew its login, by its own use of it, before it is asked
// to show it: an agy asked to show an expired login asks to be signed in
// again instead (measured 2026-12-07). It is asked once for each showing,
// and whether the renewing went well or not, it is asked to show it.
func TestHostLogins_AgyRenewsBeforeItShows(t *testing.T) {
	ctx := context.Background()
	now := t0
	s := &shower{tokens: []string{"first", "second"}}
	h, slept := agyHost(s, &now, map[string]time.Time{"first": t0.Add(time.Hour), "second": t0.Add(2 * time.Hour)})
	r := &renews{shower: s}
	h.Renewer = r
	var heard []string
	h.OnRenew = func(backend string, err error) { heard = append(heard, fmt.Sprintf("%s %v", backend, err)) }
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "first" {
		t.Fatalf("Login = %+v, %v", got, err)
	}
	h.Login(ctx, LoginAgy)
	if !slices.Equal(r.asked, []string{"agy before showing 1"}) || !slices.Equal(heard, []string{"agy <nil>"}) {
		t.Fatalf("renewals %v, heard %v", r.asked, heard)
	}
	// As it expires: the wait to when agy renews, then the renewing, then
	// the showing.
	now = t0.Add(time.Hour - 12*time.Second)
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "second" {
		t.Fatalf("as it expires: %+v, %v", got, err)
	}
	if !slices.Equal(r.asked, []string{"agy before showing 1", "agy before showing 2"}) || !slices.Equal(*slept, []time.Duration{3 * time.Second}) {
		t.Errorf("renewals %v, waited %v", r.asked, *slept)
	}
	// A renewing that fails is said, and agy is asked to show its login all
	// the same: what it has may still hold.
	now = t0
	s = &shower{tokens: []string{"held"}}
	h, _ = agyHost(s, &now, map[string]time.Time{"held": t0.Add(time.Hour)})
	h.Renewer = &renews{shower: s, err: errors.New("agy usage: exit status 1")}
	heard = nil
	h.OnRenew = func(backend string, err error) { heard = append(heard, fmt.Sprintf("%s %v", backend, err)) }
	if got, err := h.Login(ctx, LoginAgy); err != nil || got.Token != "held" || s.asked != 1 || len(heard) != 1 || !strings.Contains(heard[0], "exit status 1") {
		t.Errorf("a renewing that failed: %+v, %v, asked %d times, heard %v", got, err, s.asked, heard)
	}
	// Claude Code's and Codex's logins are not agy's to renew.
	if got := h.Renewer.(*renews).asked; len(got) != 1 || !strings.HasPrefix(got[0], "agy ") {
		t.Errorf("renewals: %v", got)
	}
}
