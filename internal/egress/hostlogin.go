package egress

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// HostLogins lends the proxy the logins the backends' CLIs already have on
// this computer (design.md §5.8, "登入"): Claude Code's and Codex's own
// files, or an API key in the environment, where the CLIs look for one.
//
// It reads them and never writes them. A subscription's refresh token is
// good once, so awkit renewing one would sign the user's own CLI out; when
// a login is about to expire, the CLI itself is asked to renew it (Renewer)
// and the login is read again.
type HostLogins struct {
	// Getenv reads the environment; nil is os.Getenv.
	Getenv func(string) string
	// Home is the user's home folder; "" is os.UserHomeDir.
	Home string
	// Keychain reads Claude Code's login on macOS, where it keeps it in the
	// keychain; nil runs `security`.
	Keychain func(ctx context.Context) ([]byte, error)
	// Renewer asks a CLI to renew its login; nil renews none.
	Renewer Renewer
	// OnRenew hears of each renewal and how it went.
	OnRenew func(backend string, err error)
	// Presenter has Codex show a login it keeps where awkit does not read
	// it (the system keyring); nil has none shown, and such a login is not
	// found.
	Presenter Presenter
	// OnPresent hears of each time Codex was asked to show its login, and
	// how it went.
	OnPresent func(err error)
	// Agy has this computer's agy show its login, which it keeps in the
	// system's credential store (design.md §5.5, 5.2b); nil has none shown,
	// and agy's login is not found.
	Agy AgyShower
	// AgyExpiry says when a token agy showed expires; nil asks Google's
	// token service.
	AgyExpiry func(ctx context.Context, token string) (time.Time, error)
	// OnAgyPresent hears of each time agy was asked to show its login, and
	// how it went.
	OnAgyPresent func(err error)
	// AgyInstalled says whether agy is on this computer, for the status;
	// nil looks for it on the PATH.
	AgyInstalled func() bool
	// Now is the clock; nil is time.Now. Sleep waits; nil waits by the
	// clock of the system.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error

	mu    sync.Mutex
	tried map[string]time.Time
	locks map[string]*sync.Mutex
	// agyShown is the login agy last showed, kept in memory only; agyTried
	// is when it was last asked, and agyRefused the token of it a host
	// answered 401 to.
	agyShown   *agyLogin
	agyTried   time.Time
	agyRefused string
	// shown is the login Codex last showed, kept in memory only; shownAt
	// is when, and refused the token of it a host answered 401 to.
	shown   *codexLogin
	shownAt time.Time
	refused string
}

// The backends whose logins are borrowed.
const (
	BackendClaude = backendClaude
	BackendCodex  = backendCodex
)

const (
	// claudeEarly and codexEarly are how long before its token expires a
	// login is renewed. Claude Code renews within its own margin;
	// Codex renews only a token that has expired, so asking much earlier
	// would only spend a request.
	claudeEarly = 5 * time.Minute
	codexEarly  = time.Minute
	// renewGap is how long after one try at renewing a backend's login the
	// next may start: a CLI that cannot renew is not asked again and again.
	renewGap = 2 * time.Minute
)

// Renewer asks a backend's CLI on this computer to renew its own login.
type Renewer interface {
	Renew(ctx context.Context, backend string) error
}

func (h *HostLogins) getenv(name string) string {
	if h.Getenv != nil {
		return h.Getenv(name)
	}
	return os.Getenv(name)
}

func (h *HostLogins) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *HostLogins) home() string {
	if h.Home != "" {
		return h.Home
	}
	home, _ := os.UserHomeDir()
	return home
}

// Login gives the proxy the login of name.
func (h *HostLogins) Login(ctx context.Context, name string) (Secret, error) {
	switch name {
	case LoginAnthropic:
		return h.anthropic(ctx)
	case LoginChatGPT:
		return h.chatgpt(ctx)
	case LoginOpenAI:
		return h.openai()
	case LoginAgy:
		return h.agy(ctx)
	}
	return Secret{}, fmt.Errorf("%w: no login is named %q", ErrNoLogin, name)
}

func (h *HostLogins) anthropic(ctx context.Context) (Secret, error) {
	if key := h.getenv("ANTHROPIC_API_KEY"); key != "" {
		return Secret{Kind: KindAPIKey, Token: key}, nil
	}
	c, err := h.readClaude(ctx)
	if err != nil {
		return Secret{}, err
	}
	if c.Expires.Before(h.now().Add(claudeEarly)) {
		h.renew(ctx, BackendClaude)
		if c, err = h.readClaude(ctx); err != nil {
			return Secret{}, err
		}
		if !c.Expires.After(h.now()) {
			return Secret{}, fmt.Errorf("%w: Claude Code's login expired at %s and asking Claude Code to renew it did not help; sign in to Claude Code on this computer", ErrNoLogin, c.Expires.Local().Format(time.DateTime))
		}
	}
	return Secret{Kind: KindToken, Token: c.Access}, nil
}

func (h *HostLogins) chatgpt(ctx context.Context) (Secret, error) {
	c, err := h.codex(ctx)
	if err != nil {
		return Secret{}, err
	}
	if c.Mode != "chatgpt" || c.Access == "" || c.Account == "" {
		return Secret{}, fmt.Errorf("%w: Codex is not signed in with ChatGPT on this computer (%s)", ErrNoLogin, c.Path)
	}
	expiring := !c.Expires.IsZero() && c.Expires.Before(h.now().Add(codexEarly))
	if expiring || (c.Shown && h.wasRefused(c.Access)) {
		h.renew(ctx, BackendCodex)
		if c.Shown {
			// The login Codex showed is in memory: it is shown again.
			c, err = h.present(ctx, c.Access)
		} else {
			c, err = h.readCodex()
		}
		if err != nil {
			return Secret{}, err
		}
		if !c.Expires.IsZero() && !c.Expires.After(h.now()) {
			return Secret{}, fmt.Errorf("%w: Codex's login expired at %s and asking Codex to renew it did not help; sign in to Codex on this computer", ErrNoLogin, c.Expires.Local().Format(time.DateTime))
		}
	}
	return Secret{Kind: KindToken, Token: c.Access, Account: c.Account}, nil
}

// codex is Codex's login on this computer: its file's, or, when it keeps no
// file and its configuration names another place for its login, the one it
// shows (Presenter).
func (h *HostLogins) codex(ctx context.Context) (codexLogin, error) {
	c, err := h.readCodex()
	if !c.Missing || h.Presenter == nil || h.Presenter.Store() == "" {
		return c, err
	}
	return h.present(ctx, "")
}

// present is the login Codex shows: the one it showed before, or, when
// there is none or it is the stale one, one it is asked for now. One
// presentation runs at a time, and whoever waited for it takes its login.
// Codex is not asked again within renewGap of the last time: a login it
// cannot show, or shows the same again, is not asked for at every request.
func (h *HostLogins) present(ctx context.Context, stale string) (codexLogin, error) {
	lock := h.lockOf("present")
	lock.Lock()
	defer lock.Unlock()
	h.mu.Lock()
	shown, at := h.shown, h.shownAt
	h.mu.Unlock()
	if shown != nil && (shown.Access != stale || h.now().Sub(at) < renewGap) {
		return *shown, nil
	}
	store := h.Presenter.Store()
	from := "Codex's own store (" + store + ")"
	got, err := h.Presenter.Present(ctx)
	if h.OnPresent != nil {
		h.OnPresent(err)
	}
	if err != nil {
		if shown != nil {
			// What it showed before is what there is.
			h.mu.Lock()
			h.shownAt = h.now()
			h.mu.Unlock()
			return *shown, nil
		}
		return codexLogin{Path: from}, fmt.Errorf("%w: %v", ErrNoLogin, err)
	}
	c := codexLogin{
		Path: from + ", shown by Codex", Mode: "chatgpt", Shown: true,
		Access: got.Access, Account: got.Account, Plan: planOf(got.Access), Expires: jwtExpiry(got.Access),
	}
	h.mu.Lock()
	h.shown, h.shownAt = &c, h.now()
	if c.Access != h.refused {
		h.refused = ""
	}
	h.mu.Unlock()
	return c, nil
}

// Refused hears that a host answered 401 to a login the proxy put in. The
// login Codex showed is then asked for again, once Codex has renewed it:
// awkit holds a copy, and Codex's own may be newer.
func (h *HostLogins) Refused(name string, secret Secret) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch name {
	case LoginChatGPT:
		if h.shown != nil && h.shown.Access == secret.Token {
			h.refused = secret.Token
		}
	case LoginAgy:
		// The same for the login agy showed.
		if h.agyShown != nil && h.agyShown.Access == secret.Token {
			h.agyRefused = secret.Token
		}
	}
}

func (h *HostLogins) wasRefused(token string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.refused != "" && h.refused == token
}

func (h *HostLogins) openai() (Secret, error) {
	for _, name := range []string{"CODEX_API_KEY", "OPENAI_API_KEY"} {
		if key := h.getenv(name); key != "" {
			return Secret{Kind: KindAPIKey, Token: key}, nil
		}
	}
	c, err := h.readCodex()
	if err != nil {
		return Secret{}, err
	}
	if c.APIKey == "" {
		return Secret{}, fmt.Errorf("%w: Codex has no API key on this computer (%s)", ErrNoLogin, c.Path)
	}
	return Secret{Kind: KindAPIKey, Token: c.APIKey}, nil
}

// CodexLogin says how Codex is signed in on this computer: LoginOpenAI with
// an API key, LoginChatGPT otherwise (the login the proxy then asks for, and
// says is missing when it is).
func (h *HostLogins) CodexLogin() string {
	for _, name := range []string{"CODEX_API_KEY", "OPENAI_API_KEY"} {
		if h.getenv(name) != "" {
			return LoginOpenAI
		}
	}
	if c, err := h.readCodex(); err == nil && c.Mode != "chatgpt" && c.APIKey != "" {
		return LoginOpenAI
	}
	return LoginChatGPT
}

// renew asks the CLI of backend to renew its login, unless it was asked a
// moment ago. One renewal of a backend runs at a time; whoever waited for
// it reads the login again. The renewal outlives the request that started
// it: a CLI stopped halfway through renewing is worse than a slow request.
func (h *HostLogins) renew(ctx context.Context, backend string) {
	if h.Renewer == nil {
		return
	}
	lock := h.lockOf(backend)
	lock.Lock()
	defer lock.Unlock()
	h.mu.Lock()
	if last, ok := h.tried[backend]; ok && h.now().Sub(last) < renewGap {
		h.mu.Unlock()
		return
	}
	if h.tried == nil {
		h.tried = map[string]time.Time{}
	}
	h.tried[backend] = h.now()
	h.mu.Unlock()
	err := h.Renewer.Renew(context.WithoutCancel(ctx), backend)
	if h.OnRenew != nil {
		h.OnRenew(backend, err)
	}
}

func (h *HostLogins) lockOf(backend string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.locks == nil {
		h.locks = map[string]*sync.Mutex{}
	}
	if h.locks[backend] == nil {
		h.locks[backend] = &sync.Mutex{}
	}
	return h.locks[backend]
}

// claudeLogin is Claude Code's login as its file (or keychain) has it.
type claudeLogin struct {
	Path         string
	Access       string
	Expires      time.Time
	Subscription string
}

// ClaudeDir is where Claude Code keeps its configuration and login.
func (h *HostLogins) ClaudeDir() string {
	if dir := h.getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(h.home(), ".claude")
}

// claudeInKeychain: Claude Code keeps its login in the keychain here.
var claudeInKeychain = runtime.GOOS == "darwin"

func (h *HostLogins) readClaude(ctx context.Context) (claudeLogin, error) {
	path := filepath.Join(h.ClaudeDir(), ".credentials.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && claudeInKeychain {
		path = "the macOS keychain (Claude Code-credentials)"
		data, err = h.keychain(ctx)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return claudeLogin{Path: path}, fmt.Errorf("%w: Claude Code is not signed in on this computer (no %s)", ErrNoLogin, path)
		}
		return claudeLogin{Path: path}, fmt.Errorf("%w: Claude Code's login cannot be read: %v", ErrNoLogin, err)
	}
	var file struct {
		OAuth struct {
			AccessToken      string `json:"accessToken"`
			ExpiresAt        int64  `json:"expiresAt"`
			SubscriptionType string `json:"subscriptionType"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return claudeLogin{Path: path}, fmt.Errorf("%w: Claude Code's login cannot be read (%s): %v", ErrNoLogin, path, err)
	}
	if file.OAuth.AccessToken == "" {
		return claudeLogin{Path: path}, fmt.Errorf("%w: Claude Code is not signed in to a Claude account on this computer (%s)", ErrNoLogin, path)
	}
	return claudeLogin{
		Path:         path,
		Access:       file.OAuth.AccessToken,
		Expires:      time.UnixMilli(file.OAuth.ExpiresAt),
		Subscription: file.OAuth.SubscriptionType,
	}, nil
}

func (h *HostLogins) keychain(ctx context.Context) ([]byte, error) {
	if h.Keychain != nil {
		return h.Keychain(ctx)
	}
	out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", "Claude Code-credentials", "-w").Output()
	if err != nil {
		return nil, os.ErrNotExist
	}
	return out, nil
}

// codexLogin is Codex's login as its auth.json has it.
type codexLogin struct {
	Path    string
	Mode    string
	APIKey  string
	Access  string
	Account string
	Plan    string
	Expires time.Time
	Renewed time.Time
	// Missing says Codex has no auth.json; Shown that the login is one
	// Codex showed, not one read from that file.
	Missing, Shown bool
}

// CodexDir is where Codex keeps its configuration and login.
func (h *HostLogins) CodexDir() string {
	if dir := h.getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(h.home(), ".codex")
}

func (h *HostLogins) readCodex() (codexLogin, error) {
	path := filepath.Join(h.CodexDir(), "auth.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return codexLogin{Path: path, Missing: true}, fmt.Errorf("%w: Codex is not signed in on this computer (no %s, and its configuration names no other place for its login)", ErrNoLogin, path)
		}
		return codexLogin{Path: path}, fmt.Errorf("%w: Codex's login cannot be read: %v", ErrNoLogin, err)
	}
	var file struct {
		Mode   string  `json:"auth_mode"`
		APIKey *string `json:"OPENAI_API_KEY"`
		Tokens struct {
			Access  string `json:"access_token"`
			ID      string `json:"id_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
		LastRefresh string `json:"last_refresh"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return codexLogin{Path: path}, fmt.Errorf("%w: Codex's login cannot be read (%s): %v", ErrNoLogin, path, err)
	}
	c := codexLogin{Path: path, Mode: file.Mode, Access: file.Tokens.Access, Account: file.Tokens.Account, Plan: planOf(file.Tokens.ID)}
	if file.APIKey != nil {
		c.APIKey = *file.APIKey
	}
	if c.Mode == "" && c.Access != "" {
		c.Mode = "chatgpt"
	}
	c.Expires = jwtExpiry(c.Access)
	if t, err := time.Parse(time.RFC3339Nano, file.LastRefresh); err == nil {
		c.Renewed = t
	}
	return c, nil
}

// jwtExpiry reads when a JWT expires, without checking it: the token is the
// CLI's, and only its time matters here. Zero when it is no JWT.
func jwtExpiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}
