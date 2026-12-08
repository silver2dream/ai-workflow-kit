package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/util"
)

// Codex keeps its login in a file awkit reads (auth.json), or, when its
// configuration says so, in the system's keyring, which awkit does not read:
// how Codex keeps it there is Codex's own, differs by system, and has
// changed before (design.md §5.8, 3.3e). So Codex is asked to show the
// login itself: it is run on this computer, sent through a proxy of awkit's
// that it trusts for this one run, and the login is read from the first
// request it makes. The proxy answers that request itself, so nothing
// reaches OpenAI and no usage is spent; the login is kept in memory only.

// Presenter has this computer's Codex show the login it keeps where awkit
// does not read it.
type Presenter interface {
	// Store is where Codex's configuration says its login is kept, when
	// that is not its file: "" when it names no such place.
	Store() string
	// Present has Codex show its login.
	Present(ctx context.Context) (Presented, error)
}

// Presented is a login Codex showed.
type Presented struct {
	// Access is the access token, and Account the ChatGPT account it is of.
	Access, Account string
}

// presentWait is how long Codex has to show its login. It makes its first
// request within a few seconds of starting (measured with 0.172).
const presentWait = 30 * time.Second

// presentedHosts are the hosts Codex sends its login to: a connection to
// one of them is opened by the proxy and read. Any other is passed on
// unread (auth.openai.com, where Codex renews an expired login first).
var presentedHosts = []string{"chatgpt.com", "api.openai.com"}

// CodexPresenter is the Presenter that runs the codex of this computer.
type CodexPresenter struct {
	// CA signs the certificates Codex is shown for the hosts it sends its
	// login to; CertPath is the file of the authority's certificate.
	CA       *CA
	CertPath string
	// Settings reads, from the person's Codex configuration, where Codex
	// keeps its login and the Windows sandbox mode: the run reads none of
	// that configuration (so that it starts nothing the person set up), and
	// is told these two.
	Settings func() (store, windowsSandbox string, err error)
	// Program is the codex that is run; "" is codex.
	Program string
	// Wait is how long Codex has to show its login; 0 is presentWait.
	Wait time.Duration
	// Environ is the environment before codex's own variables; nil is
	// os.Environ.
	Environ func() []string
}

// Store is where the person's Codex keeps its login, when not in its file.
func (p *CodexPresenter) Store() string {
	if p.Settings == nil {
		return ""
	}
	store, _, err := p.Settings()
	if err != nil || store == "file" {
		return ""
	}
	return store
}

// Present runs codex so that it shows its login to a proxy of this call's
// own, and stops it as soon as it has.
func (p *CodexPresenter) Present(ctx context.Context) (Presented, error) {
	if p.CA == nil || p.Settings == nil {
		return Presented{}, errors.New("Codex cannot be asked to show its login: no authority to show it")
	}
	store, sandbox, err := p.Settings()
	if err != nil {
		return Presented{}, fmt.Errorf("Codex's configuration: %w", err)
	}
	if store == "" || store == "file" {
		return Presented{}, errors.New("Codex's configuration names no place of its login but its file")
	}
	wait := p.Wait
	if wait <= 0 {
		wait = presentWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	// The proxy listens on this computer only, and takes only connections
	// that carry this run's pass: another program here cannot hand it a
	// login of its own in the moment it is open.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Presented{}, err
	}
	pass := make([]byte, 24)
	if _, err := rand.Read(pass); err != nil {
		ln.Close()
		return Presented{}, err
	}
	c := &capture{ca: p.CA, who: "Codex", hosts: presentedHosts, take: takeCodex, user: "awkit", pass: hex.EncodeToString(pass), got: make(chan Presented, 1)}
	var conns sync.WaitGroup
	go c.accept(ln, &conns)
	defer func() {
		ln.Close()
		c.closeAll()
		conns.Wait()
	}()

	dir, err := os.MkdirTemp("", "awkit-present-")
	if err != nil {
		return Presented{}, err
	}
	defer os.RemoveAll(dir)
	proxy := fmt.Sprintf("http://%s:%s@%s", c.user, c.pass, ln.Addr().String())
	args := []string{"-a", "never", "exec", "--ephemeral", "--ignore-rules", "--skip-git-repo-check", "--ignore-user-config",
		"--sandbox", "read-only", "-c", `cli_auth_credentials_store="` + store + `"`}
	if sandbox != "" && runtime.GOOS == "windows" {
		args = append(args, "-c", `windows.sandbox="`+sandbox+`"`)
	}
	args = append(args, "--json", "-")
	program := p.Program
	if program == "" {
		program = "codex"
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(run, program, args...)
	cmd.Dir = dir
	cmd.Env = p.env(proxy)
	cmd.Stdin = strings.NewReader("Reply with the word OK and nothing else.\n")
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	cmd.WaitDelay = 5 * time.Second
	ended := make(chan error, 1)
	go func() { ended <- util.RunWithChildren(cmd) }()

	select {
	case got := <-c.got:
		// It has shown its login: it is stopped, with what it started,
		// before it asks again.
		stop()
		<-ended
		return got, nil
	case err := <-ended:
		// It ended by itself; what it showed before it did counts.
		select {
		case got := <-c.got:
			return got, nil
		default:
		}
		why := "ended without sending it" + how(err)
		if reason := c.why(); reason != "" {
			why = reason + "; it ended" + how(err)
		}
		return Presented{}, fmt.Errorf("Codex was asked to show its login, and %s: %s", why, clip(strings.TrimSpace(said.String()), 400))
	case <-ctx.Done():
		stop()
		<-ended
		why := "it did not send it within " + wait.String()
		if reason := c.why(); reason != "" {
			why = reason
		}
		return Presented{}, fmt.Errorf("Codex was asked to show its login, and %s: %s", why, clip(strings.TrimSpace(said.String()), 400))
	}
}

func how(err error) string {
	if err == nil {
		return ""
	}
	return " (" + err.Error() + ")"
}

// notForPresenting are the variables the codex that shows its login must
// not see: another address or login, another proxy, or the session of a CLI
// awkit itself runs in.
var notForPresenting = append([]string{
	"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "CODEX_HOME_OVERRIDE",
}, notForRenewal...)

func (p *CodexPresenter) env(proxy string) []string {
	environ := os.Environ
	if p.Environ != nil {
		environ = p.Environ
	}
	var env []string
	for _, kv := range environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, no := range notForPresenting {
			if strings.EqualFold(name, no) {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	return append(env,
		"HTTPS_PROXY="+proxy, "HTTP_PROXY="+proxy, "https_proxy="+proxy, "http_proxy="+proxy,
		"NO_PROXY=", "no_proxy=",
		"CODEX_CA_CERTIFICATE="+p.CertPath, "SSL_CERT_FILE="+p.CertPath)
}

// capture is the proxy of one presentation: of who (the CLI's name, for
// what is said), reading the connections to hosts, and taking the login a
// request carries with take, which says why when it carries none it takes.
type capture struct {
	ca         *CA
	who        string
	hosts      []string
	take       func(r *http.Request) (Presented, string)
	user, pass string
	got        chan Presented

	mu     sync.Mutex
	open   map[net.Conn]bool
	reason string
}

func (c *capture) accept(ln net.Listener, conns *sync.WaitGroup) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		c.mu.Lock()
		if c.open == nil {
			c.open = map[net.Conn]bool{}
		}
		c.open[conn] = true
		c.mu.Unlock()
		conns.Add(1)
		go func() {
			defer conns.Done()
			defer func() {
				conn.Close()
				c.mu.Lock()
				delete(c.open, conn)
				c.mu.Unlock()
			}()
			c.serve(conn)
		}()
	}
}

func (c *capture) closeAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for conn := range c.open {
		conn.Close()
	}
}

// say keeps why no login was shown, for the person: the first reason.
func (c *capture) say(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reason == "" {
		c.reason = reason
	}
}

func (c *capture) why() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reason
}

func (c *capture) allowed(r *http.Request) bool {
	scheme, value, ok := strings.Cut(r.Header.Get("Proxy-Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return false
	}
	want := base64.StdEncoding.EncodeToString([]byte(c.user + ":" + c.pass))
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(value)), []byte(want)) == 1
}

func (c *capture) serve(conn net.Conn) {
	conn.SetDeadline(time.Now().Add(presentWait + time.Minute))
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	if !c.allowed(req) {
		c.say("its connection to awkit's proxy did not carry the pass it was given (a " + c.who + " that does not send a proxy's login?)")
		io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"awkit\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	if req.Method != http.MethodConnect {
		io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	host := canonical(hostOnly(req.Host))
	read := false
	for _, h := range c.hosts {
		read = read || host == h
	}
	if !read {
		c.passOn(conn, br, req.Host)
		return
	}
	cert, err := c.ca.leaf(host)
	if err != nil {
		io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
	tlsConn := tls.Server(&buffered{Conn: conn, r: br}, &tls.Config{
		Certificates: []tls.Certificate{*cert}, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12,
	})
	defer tlsConn.Close()
	if err := tlsConn.Handshake(); err != nil {
		c.say("it did not trust awkit's proxy for " + host + " (" + err.Error() + ")")
		return
	}
	inner := bufio.NewReader(tlsConn)
	for {
		r, err := http.ReadRequest(inner)
		if err != nil {
			return
		}
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		r.Body.Close()
		c.keep(r)
		// A passing failure, not "your login is wrong": the CLI keeps its
		// login as it is, and may ask again. (agy signs itself out when its
		// login is refused outright: design.md §5.5, 5.2b.)
		io.WriteString(tlsConn, "HTTP/1.1 503 Service Unavailable\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}")
	}
}

// keep keeps the login a request carries, when it carries one.
func (c *capture) keep(r *http.Request) {
	got, why := c.take(r)
	if why != "" {
		c.say(why)
	}
	if got.Access == "" {
		return
	}
	select {
	case c.got <- got:
	default:
	}
}

// bearer is the bearer token a request carries, or "".
func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// takeCodex takes the login a request of Codex's carries: its token and the
// ChatGPT account it is of.
func takeCodex(r *http.Request) (Presented, string) {
	token := bearer(r)
	if token == "" {
		return Presented{}, ""
	}
	account := strings.TrimSpace(r.Header.Get("chatgpt-account-id"))
	if account == "" {
		return Presented{}, "the login it sent is not a ChatGPT login (an API key kept in the keyring is not borrowed: give it in OPENAI_API_KEY, or sign Codex in with ChatGPT)"
	}
	return Presented{Access: token, Account: account}, ""
}

// passOn passes a connection to another host on, unread: where the CLI
// renews an expired login before it uses it.
func (c *capture) passOn(conn net.Conn, br *bufio.Reader, hostport string) {
	if _, port, err := net.SplitHostPort(hostport); err != nil || port != "443" {
		io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	up, err := net.DialTimeout("tcp", hostport, 15*time.Second)
	if err != nil {
		io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer up.Close()
	c.mu.Lock()
	c.open[up] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.open, up)
		c.mu.Unlock()
	}()
	io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, br); done <- struct{}{} }()
	go func() { io.Copy(conn, up); done <- struct{}{} }()
	<-done
}
