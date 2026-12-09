package egress

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/util"
)

// agy in the agents' containers (design.md §5.5, "設計（5.2b）"): what a
// container's agy may reach, and the login the proxy puts in. The container
// holds a placeholder; the login is the one agy has on this computer, in the
// system's credential store, which awkit does not read: agy shows it itself
// (AgyPresenter), and it is kept in memory only.

const (
	// LoginAgy is agy's login: the Google account's token.
	LoginAgy = "agy"
	// BackendAgy is agy, as the agent runtime names it.
	BackendAgy = "agy"
	// AgyHost is where agy asks its models, and the one host its login is
	// put into.
	AgyHost = "daily-cloudcode-pa.googleapis.com"
)

// AgyRule is what a container's agy may ask of its model service (measured
// with 1.5.25 on 2026-12-07). It cannot do without the check that the
// account may use it (loadCodeAssist, fetchUserInfo), its models and the
// model itself. Its experiments are allowed because its hooks run only while
// they are read: refused, agy loads the hook that holds its tool calls to
// the command policy and never runs it. It works without its administrator's
// controls, its quota's summary, and the analytics it uploads, which it asks
// for on its own and are background: settings from elsewhere would change
// what the role allows.
func AgyRule() Rule {
	return Rule{
		Host:    AgyHost,
		Methods: []string{"POST"},
		Paths: []string{
			"/v1internal:loadCodeAssist",
			"/v1internal:fetchUserInfo",
			"/v1internal:fetchAvailableModels",
			"/v1internal:streamGenerateContent",
			"/v1internal:listExperiments",
		},
		Background: []string{
			"/v1internal:fetchAdminControls",
			"/v1internal:retrieveUserQuotaSummary",
			"/v1internal:writeTrajectoryAcls",
			"/v1internal:recordTrajectoryAnalytics",
			"/v1internal/cascadeNuxes",
		},
		Login: LoginAgy,
	}
}

// AgyProfileRule is the host agy asks its Google account's profile of, on
// its own. It gives up when that is refused ("Eligibility check failed",
// measured with 1.5.25 through this proxy) and goes on when it is not to be
// had, so the proxy answers it so itself: nothing is sent on, and no login
// is put in. Nothing else is let through on the host.
func AgyProfileRule() Rule {
	return Rule{Host: "www.googleapis.com", Unavailable: []string{"/oauth2/v2/userinfo"}, Closed: true}
}

// agyBackgroundHosts are hosts agy reaches on its own: its telemetry, its
// configuration, its updates, the other address of its model service, and
// the renewal of its login, which the agy of this computer does instead.
var agyBackgroundHosts = []string{
	"play.googleapis.com", "aicode.googleapis.com", "cloudcode-pa.googleapis.com",
	"oauth2.googleapis.com", "accounts.google.com", "antigravity-cli-auto-updater-974169037036.us-central1.run.app",
}

// agyPresentedHosts are the hosts agy sends its login to when it is asked to
// show it: this version's, and the one other versions use. Any other host is
// passed on unread (oauth2.googleapis.com, where agy renews an expired login
// first).
var agyPresentedHosts = []string{AgyHost, "cloudcode-pa.googleapis.com"}

// AgyShower has this computer's agy show its login.
type AgyShower interface {
	Present(ctx context.Context) (string, error)
}

// AgyPresenter is the AgyShower that runs the agy of this computer: through
// a proxy of this call's own, which agy trusts for this one run
// (AGY_CA_CERT), with a folder of its own for its settings (none of the
// person's), and stopped at the first request that carries its login. That
// request is answered by the proxy (a passing failure, never "your login is
// wrong": agy signs itself out when its login is refused), so nothing reaches
// the model and no usage is spent.
//
// A login that has expired agy renews first, by itself: at Google, through
// this proxy, which passes that host on unread. So agy has to go on trusting
// Google there (see env).
type AgyPresenter struct {
	// CA signs the certificates agy is shown for the hosts it sends its
	// login to; CertPath is the file of the authority's certificate.
	CA       *CA
	CertPath string
	// Program is the agy that is run; "" is agycli.Program.
	Program string
	// Root is the project the word agy is asked is recorded in, as a model
	// call (package calls); "" records it where the context says.
	Root string
	// Wait is how long agy has to show its login; 0 is presentWait.
	Wait time.Duration
	// Environ is the environment before agy's own variables; nil is
	// os.Environ.
	Environ func() []string
}

// notForAgyPresenting are the variables the agy that shows its login must
// not see: another proxy or authority, another login or address, a login
// kept in a file (the containers' way), and what would let it update itself
// in the middle.
var notForAgyPresenting = []string{
	"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "AGY_CA_CERT",
	"AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "AGY_ADC_AUTH", "GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL",
	"AGY_CLI_DISABLE_AUTO_UPDATE",
}

// Present runs agy so that it shows its login to a proxy of this call's own,
// and stops it as soon as it has.
func (p *AgyPresenter) Present(ctx context.Context) (token string, err error) {
	if p.CA == nil || p.CertPath == "" {
		return "", errors.New("agy cannot be asked to show its login: no authority to show it")
	}
	wait := p.Wait
	if wait <= 0 {
		wait = presentWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	pass := make([]byte, 24)
	if _, err := rand.Read(pass); err != nil {
		ln.Close()
		return "", err
	}
	c := &capture{ca: p.CA, who: "agy", hosts: agyPresentedHosts, take: takeAgy, user: "awkit", pass: hex.EncodeToString(pass), got: make(chan Presented, 1)}
	var conns sync.WaitGroup
	go c.accept(ln, &conns)
	defer func() {
		ln.Close()
		c.closeAll()
		conns.Wait()
	}()

	dir, err := os.MkdirTemp("", "awkit-present-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	work, folder := filepath.Join(dir, "work"), filepath.Join(dir, "agy")
	for _, d := range []string{work, folder} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	program := p.Program
	if program == "" {
		program = agycli.Program
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	// It is a model call, recorded as every one is (package calls): agy is
	// asked a word, to show its login on the way.
	asked := "Reply with the word OK and nothing else."
	callCtx := ctx
	if p.Root != "" && calls.RootOf(callCtx) == "" {
		callCtx = calls.In(callCtx, p.Root)
	}
	call := calls.Begin(calls.Default(callCtx, calls.For{Source: calls.SourceLogin, Step: "agy shows its login"}), "agy", calls.ModeQuestion, "", "")
	call.Asked(asked)
	defer func() {
		status, message := calls.StatusOf(ctx, err)
		call.End(calls.Ended{Status: status, Error: message})
	}()
	cmd := exec.CommandContext(run, program, "--gemini_dir", folder, "--input-format", "stream-json", "--output-format", "stream-json")
	cmd.Dir = work
	cmd.Env = p.env(fmt.Sprintf("http://%s:%s@%s", c.user, c.pass, ln.Addr().String()))
	cmd.Stdin = bytes.NewReader(agycli.Message(asked))
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	cmd.WaitDelay = 5 * time.Second
	ended := make(chan error, 1)
	go func() { ended <- util.RunWithChildren(cmd) }()

	failed := func(why string) error {
		if reason := c.why(); reason != "" {
			why = reason
		}
		return fmt.Errorf("agy was asked to show its login, and %s: %s", why, clip(strings.TrimSpace(said.String()), 400))
	}
	select {
	case got := <-c.got:
		// It has shown its login: it is stopped, with what it started,
		// before it asks again.
		stop()
		<-ended
		return got.Access, nil
	case err := <-ended:
		// It ended by itself; what it showed before it did counts.
		select {
		case got := <-c.got:
			return got.Access, nil
		default:
		}
		return "", failed("ended without sending it" + how(err))
	case <-ctx.Done():
		stop()
		<-ended
		return "", failed("it did not send it within " + wait.String())
	}
}

func (p *AgyPresenter) env(proxy string) []string {
	environ := os.Environ
	if p.Environ != nil {
		environ = p.Environ
	}
	var env []string
	for _, kv := range environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, no := range notForAgyPresenting {
			if strings.EqualFold(name, no) {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	// awkit's authority is named by AGY_CA_CERT alone, which agy adds to the
	// authorities the system trusts. SSL_CERT_FILE is not set: agy takes it
	// in their place, and then trusts none of the hosts this proxy passes on
	// unread. The one it renews an expired login at is among them: it failed
	// there, asked to be signed in again, and waited (measured with the real
	// login, expired, 2026-12-08: with AGY_CA_CERT alone agy renews and
	// shows it).
	return append(env,
		"HTTPS_PROXY="+proxy, "HTTP_PROXY="+proxy, "https_proxy="+proxy, "http_proxy="+proxy,
		"NO_PROXY=", "no_proxy=",
		"AGY_CA_CERT="+p.CertPath, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
}

// takeAgy takes the login a request of agy's carries: its bearer token. A
// placeholder is no login (an agy of a container, were one ever asked).
func takeAgy(r *http.Request) (Presented, string) {
	token := bearer(r)
	if token == "" {
		return Presented{}, ""
	}
	if token == Placeholder {
		return Presented{}, "the login it sent is awkit's placeholder, not a login of this computer"
	}
	return Presented{Access: token}, ""
}

// agyLogin is the login agy last showed.
type agyLogin struct {
	Access  string
	Expires time.Time
}

const (
	// agyEarly is how long before its token expires a login agy showed is
	// asked for again; agyRenews how long before it agy itself renews it
	// (the oauth2 library's margin is ten seconds): asked for any earlier,
	// agy shows the same token again.
	agyEarly  = 15 * time.Second
	agyRenews = 9 * time.Second
	// agyUnknown is how long a login is used when nothing says when it
	// expires.
	agyUnknown = 5 * time.Minute
)

// agy is the login agy shows: the one it showed before while it is good, or
// one it is asked for now. One presentation runs at a time, and whoever
// waited for it takes its login. agy is not asked again within renewGap of
// the last time while what it showed still holds.
//
// Nothing renews agy's login before it is asked (as Renewer does for the
// logins read from files): agy renews an expired one as it shows it.
func (h *HostLogins) agy(ctx context.Context) (Secret, error) {
	if h.Agy == nil {
		return Secret{}, fmt.Errorf("%w: agy's login is in the system's credential store, and nothing here has agy show it", ErrNoLogin)
	}
	lock := h.lockOf("present-agy")
	lock.Lock()
	defer lock.Unlock()
	h.mu.Lock()
	shown, refused, tried := h.agyShown, h.agyRefused, h.agyTried
	h.mu.Unlock()
	now := h.now()
	if shown != nil {
		stale := shown.Access == refused || !now.Before(shown.Expires.Add(-agyEarly))
		if !stale {
			return Secret{Kind: KindToken, Token: shown.Access}, nil
		}
		if now.Sub(tried) < renewGap && now.Before(shown.Expires) {
			// Asked a moment ago: what it showed is what there is.
			return Secret{Kind: KindToken, Token: shown.Access}, nil
		}
		if shown.Access != refused {
			// agy renews its token only once it is about to expire: it is
			// asked then, not before.
			if wait := shown.Expires.Add(-agyRenews).Sub(now); wait > 0 {
				if err := h.sleep(ctx, wait); err != nil {
					return Secret{}, err
				}
			}
		}
	}
	token, err := h.Agy.Present(context.WithoutCancel(ctx))
	if h.OnAgyPresent != nil {
		h.OnAgyPresent(err)
	}
	now = h.now()
	h.mu.Lock()
	h.agyTried = now
	h.mu.Unlock()
	if err != nil {
		if shown != nil && shown.Access != refused && now.Before(shown.Expires) {
			return Secret{Kind: KindToken, Token: shown.Access}, nil
		}
		return Secret{}, fmt.Errorf("%w: %v", ErrNoLogin, err)
	}
	expiry := h.AgyExpiry
	if expiry == nil {
		expiry = googleTokenExpiry
	}
	expires, err := expiry(ctx, token)
	if err != nil || expires.IsZero() {
		expires = now.Add(agyUnknown)
	}
	if !expires.After(now) {
		return Secret{}, fmt.Errorf("%w: the login agy showed expired at %s; sign in to agy on this computer (run agy)", ErrNoLogin, expires.Local().Format(time.DateTime))
	}
	h.mu.Lock()
	h.agyShown = &agyLogin{Access: token, Expires: expires}
	if token != h.agyRefused {
		h.agyRefused = ""
	}
	h.mu.Unlock()
	return Secret{Kind: KindToken, Token: token}, nil
}

func (h *HostLogins) sleep(ctx context.Context, d time.Duration) error {
	if h.Sleep != nil {
		return h.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// tokenInfoURL is where Google says of a token of its own when it expires.
// A variable for tests.
var tokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"

// googleTokenExpiry asks Google when a token of its own expires: the token
// says nothing of it by itself. It is asked of Google's token service alone,
// in the request's body, and spends no usage.
func googleTokenExpiry(ctx context.Context, token string) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenInfoURL, strings.NewReader(url.Values{"access_token": {token}}.Encode()))
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// What failed names the address, never the token (it is in the body).
		return time.Time{}, errors.New("Google's token service could not be asked when the login expires")
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("Google's token service answered %d", resp.StatusCode)
	}
	// The times come as numbers in text.
	var info struct {
		Exp       json.Number `json:"exp"`
		ExpiresIn json.Number `json:"expires_in"`
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return time.Time{}, errors.New("Google's token service's answer cannot be read")
	}
	if exp, err := strconv.ParseInt(info.Exp.String(), 10, 64); err == nil && exp > 0 {
		return time.Unix(exp, 0), nil
	}
	if in, err := strconv.ParseInt(info.ExpiresIn.String(), 10, 64); err == nil && in > 0 {
		return time.Now().Add(time.Duration(in) * time.Second), nil
	}
	return time.Time{}, errors.New("Google's token service did not say when the login expires")
}

// agyInstalled says whether agy is on this computer.
func (h *HostLogins) agyInstalled() bool {
	if h.AgyInstalled != nil {
		return h.AgyInstalled()
	}
	_, err := exec.LookPath(agycli.Program)
	return err == nil
}

// AgyStatus says where the proxy would take agy's login from. Nothing is
// asked of agy for it: what it last showed, when it has, says how long that
// is good for.
func (h *HostLogins) AgyStatus() LoginStatus {
	s := LoginStatus{Backend: BackendAgy}
	if !h.agyInstalled() {
		s.Problem = "agy is not installed on this computer (https://antigravity.google/download), so it has no login to show"
		return s
	}
	s.Kind, s.From = "google", "agy's own store (the system's credential store), which agy shows awkit when a container needs it"
	h.mu.Lock()
	if h.agyShown != nil {
		s.Expires = h.agyShown.Expires
	}
	h.mu.Unlock()
	return s
}
