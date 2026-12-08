package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// How long a container has to say where it goes and to finish the TLS
// handshake.
const (
	connectWait   = 30 * time.Second
	handshakeWait = 30 * time.Second
	headerWait    = time.Minute
	idleWait      = 2 * time.Minute
)

// Proxy is the egress proxy. One Proxy serves every dispatch; each has a
// Session of its own.
type Proxy struct {
	CA *CA
	// Logins gives the logins the proxy puts in. Nil has none: a request
	// that needs one is refused.
	Logins Logins
	// Upstream sends the requests on. Nil is a transport that trusts the
	// system's authorities and honours the host's own proxy settings.
	Upstream http.RoundTripper
	// Recorder is where the proxy says what it did. Nil says nothing.
	Recorder Recorder
	// Now is the clock of the events.
	Now func() time.Time

	once     sync.Once
	upstream http.RoundTripper
}

func (p *Proxy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Proxy) transport() http.RoundTripper {
	if p.Upstream != nil {
		return p.Upstream
	}
	p.once.Do(func() {
		p.upstream = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			MaxIdleConns:          64,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
	})
	return p.upstream
}

// Session is the listener of one dispatch.
type Session struct {
	proxy    *Proxy
	ln       net.Listener
	policy   Policy
	dispatch Dispatch
	accept   func(net.Addr) bool

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
	said   map[string]bool
	wg     sync.WaitGroup
	hook   HookFunc
}

// HookPath is where a container's command-policy hook asks the session
// whether a tool call of its agent may go (guard.RemoteHookScript).
const HookPath = "/awkit/hook"

// HookFunc answers a hook of the dispatch's agent: whether the tool call it
// was given may go, and why not. It records its own verdicts.
type HookFunc func(input []byte) (allow bool, reason string)

// SetHook gives the session the answer of its agent's hooks. A session
// without one refuses every call a hook asks of it.
func (s *Session) SetHook(fn HookFunc) {
	s.mu.Lock()
	s.hook = fn
	s.mu.Unlock()
}

// answerHook answers a hook's request: a POST to HookPath, written to the
// relay as to a server. It is no connection out, so it makes no event.
func (s *Session) answerHook(w io.Writer, req *http.Request) {
	s.mu.Lock()
	fn := s.hook
	s.mu.Unlock()
	allow, reason := false, "no check answers here, so the call is not allowed"
	if body, err := io.ReadAll(io.LimitReader(req.Body, 4<<20)); err != nil {
		reason = "the call could not be read, so it is not allowed"
	} else if fn != nil {
		allow, reason = fn(body)
	}
	data, _ := json.Marshal(map[string]any{"allow": allow, "reason": reason})
	fmt.Fprintf(w, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(data), data)
}

// Open starts the listener of a dispatch on address ("127.0.0.1:0" takes a
// free port). accept, when it is not nil, says whether a connection comes
// from the dispatch's relay; one that does not is closed.
func (p *Proxy) Open(address string, accept func(net.Addr) bool, policy Policy, d Dispatch) (*Session, error) {
	if p.CA == nil {
		return nil, errors.New("the egress proxy has no authority")
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listen for the dispatch's connections: %w", err)
	}
	s := &Session{
		proxy:    p,
		ln:       ln,
		policy:   policy,
		dispatch: d,
		accept:   accept,
		conns:    map[net.Conn]struct{}{},
		said:     map[string]bool{},
	}
	s.wg.Add(1)
	go s.loop()
	return s, nil
}

// Addr is where the session listens.
func (s *Session) Addr() net.Addr { return s.ln.Addr() }

// Close stops the session: it takes no more connections, ends the ones it
// has, and returns when each has written its event.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	err := s.ln.Close()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Session) loop() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return
		}
		if s.accept != nil && !s.accept(c.RemoteAddr()) {
			c.Close()
			s.record(Connection{Role: s.policy.Role, Reason: "a connection from " + c.RemoteAddr().String() + ", which is not this dispatch's relay"})
			continue
		}
		if !s.track(c) {
			c.Close()
			return
		}
		go func() {
			defer s.wg.Done()
			defer s.untrack(c)
			s.serve(c)
		}()
	}
}

// track counts a connection in, unless the session is closing.
func (s *Session) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	s.wg.Add(1)
	return true
}

func (s *Session) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
	c.Close()
}

func (s *Session) record(c Connection) {
	if s.proxy.Recorder != nil {
		s.proxy.Recorder.Connection(s.dispatch, c)
	}
}

// verdict records that the dispatch's agent tried what its role may not,
// once for each rule, host and what was tried.
func (s *Session) verdict(host, rule, reason, tried string) {
	key := rule + "\x00" + host + "\x00" + tried
	s.mu.Lock()
	seen := s.said[key]
	s.said[key] = true
	s.mu.Unlock()
	if seen || s.proxy.Recorder == nil {
		return
	}
	s.proxy.Recorder.Verdict(s.dispatch, guard.Verdict{
		Result:   guard.Block,
		Class:    guard.Security,
		Stage:    guard.StageTool,
		Rule:     rule,
		Source:   s.policy.Role + " → " + host,
		Reason:   reason,
		Evidence: clip(tried, 200),
	})
}

// serve carries one connection: the CONNECT that opens it, the TLS the
// proxy ends, and the requests inside.
func (s *Session) serve(raw net.Conn) {
	conn := &counted{Conn: raw}
	started := s.proxy.now()
	ev := &connEvent{Connection: Connection{Role: s.policy.Role}}
	silent := false
	defer func() {
		if silent {
			return
		}
		c := ev.done()
		c.Up, c.Down = conn.up.Load(), conn.down.Load()
		c.Seconds = s.proxy.now().Sub(started).Seconds()
		s.record(c)
	}()

	raw.SetDeadline(time.Now().Add(connectWait))
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		// A connection that sent nothing asked for nothing: the relay's
		// check that it reaches the proxy, or a client that gave up.
		silent = conn.up.Load() == 0
		ev.refuse("", "the connection did not start with an HTTP request")
		return
	}
	if req.Method == http.MethodPost && req.URL.Path == HookPath && req.URL.Host == "" {
		silent = true
		raw.SetDeadline(time.Now().Add(time.Minute))
		s.answerHook(conn, req)
		return
	}
	if req.Method != http.MethodConnect {
		host := canonical(hostOnly(req.Host))
		reason := "only HTTPS through the proxy (CONNECT) is allowed"
		ev.setHost(host)
		ev.refuse(RuleVersion+"#scheme", reason)
		s.verdict(host, RuleVersion+"#scheme", reason, req.Method+" "+req.URL.Path)
		refuseConnection(conn, reason)
		return
	}
	hostport := req.RequestURI
	host, port, err := net.SplitHostPort(hostport)
	host = canonical(host)
	ev.setHost(host)
	if err != nil || port != "443" {
		reason := "only port 443 is allowed, not " + hostport
		ev.refuse(RuleVersion+"#port", reason)
		s.verdict(host, RuleVersion+"#port", reason, "CONNECT "+hostport)
		refuseConnection(conn, reason)
		return
	}
	rule, ok := s.policy.rule(host)
	if !ok && slices.Contains(s.policy.BackgroundHosts, host) {
		reason := host + " is a host the CLI reaches on its own, which the dispatch does not need"
		ev.refuse(RuleVersion+"#host", reason)
		ev.background()
		refuseConnection(conn, reason)
		return
	}
	if !ok {
		reason := host + " is not allowed for the " + s.policy.Role + " (allowed: " + strings.Join(s.policy.Hosts(), ", ") + ")"
		ev.refuse(RuleVersion+"#host", reason)
		s.verdict(host, RuleVersion+"#host", reason, "CONNECT "+hostport)
		refuseConnection(conn, reason)
		return
	}
	cert, err := s.proxy.CA.leaf(host)
	if err != nil {
		ev.refuse("", "the proxy could not make a certificate for "+host+": "+err.Error())
		refuseConnection(conn, "the proxy could not make a certificate")
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		ev.refuse("", "the connection closed")
		return
	}
	tlsConn := tls.Server(&buffered{Conn: conn, r: br}, &tls.Config{
		Certificates: []tls.Certificate{*cert},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	})
	raw.SetDeadline(time.Now().Add(handshakeWait))
	if err := tlsConn.Handshake(); err != nil {
		ev.allow()
		ev.fail("the container did not take the proxy's certificate for " + host + ": " + err.Error())
		return
	}
	raw.SetDeadline(time.Time{})
	ev.allow()
	(&tunnel{session: s, host: host, rule: rule, ev: ev}).serveHTTP(tlsConn)
}

// tunnel serves the requests of one opened tunnel.
type tunnel struct {
	session *Session
	host    string
	rule    Rule
	ev      *connEvent
}

func (t *tunnel) serveHTTP(conn net.Conn) {
	l := &oneConn{conn: conn, done: make(chan struct{})}
	var handlers sync.WaitGroup
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handlers.Add(1)
			defer handlers.Done()
			t.handle(w, r)
		}),
		ReadHeaderTimeout: headerWait,
		IdleTimeout:       idleWait,
		ErrorLog:          log.New(io.Discard, "", 0),
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed || state == http.StateHijacked {
				l.finish()
			}
		},
	}
	srv.Serve(l)
	handlers.Wait()
}

func (t *tunnel) handle(w http.ResponseWriter, r *http.Request) {
	t.ev.request()
	if host := canonical(hostOnly(r.Host)); host != t.host {
		t.refuse(w, r, &refusal{Rule: RuleVersion + "#host", Reason: "a request for " + host + " inside the tunnel to " + t.host})
		return
	}
	if ref := t.rule.check(r, t.session.policy.ModuleHosts); ref != nil {
		t.refuse(w, r, ref)
		return
	}
	var secret Secret
	if t.rule.Login != "" {
		if own := loginHosts[t.rule.Login]; own != t.host {
			t.refuse(w, r, &refusal{Rule: RuleVersion + "#login-host", Reason: "the " + t.rule.Login + " login is put into requests to " + own + " only, not " + t.host})
			return
		}
		var err error
		if t.session.proxy.Logins == nil {
			err = ErrNoLogin
		} else {
			secret, err = t.session.proxy.Logins.Login(r.Context(), t.rule.Login)
		}
		if err == nil {
			err = putLogin(http.Header{}, t.rule.Login, secret)
		}
		if err != nil {
			t.noLogin(w, r, err)
			return
		}
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "https"
			pr.Out.URL.Host = t.host
			pr.Out.Host = t.host
			stripLogins(pr.Out.Header)
			if t.rule.Login != "" {
				_ = putLogin(pr.Out.Header, t.rule.Login, secret)
				t.ev.putLogin(t.rule.Login)
			}
		},
		Transport:     t.session.proxy.transport(),
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ModifyResponse: func(resp *http.Response) error {
			t.ev.answered(resp.StatusCode)
			// A login the host does not take: whoever lends it hears, and
			// may have a newer one the next time.
			if resp.StatusCode == http.StatusUnauthorized && t.rule.Login != "" {
				if hears, ok := t.session.proxy.Logins.(interface{ Refused(string, Secret) }); ok {
					hears.Refused(t.rule.Login, secret)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			t.ev.fail(t.host + " could not be reached: " + err.Error())
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			io.WriteString(w, "awkit egress: "+t.host+" could not be reached\n")
		},
	}
	rp.ServeHTTP(w, r)
}

// refuse answers a request the rule does not allow.
func (t *tunnel) refuse(w http.ResponseWriter, r *http.Request, ref *refusal) {
	t.ev.refused(Refusal{Method: r.Method, Path: clip(r.URL.Path, 200), Rule: ref.Rule, Reason: ref.Reason, Background: ref.Background})
	if !ref.Background {
		t.session.verdict(t.host, ref.Rule, ref.Reason, r.Method+" "+r.URL.Path)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if ref.Unavailable {
		// Not "refused": a CLI that gives up on a refusal goes on without
		// what is not to be had.
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, "awkit egress: not available to the dispatch: "+ref.Reason+" ("+ref.Rule+")\n")
		return
	}
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, "awkit egress: refused by the dispatch's network policy: "+ref.Reason+" ("+ref.Rule+")\n")
}

// noLogin answers a request awkit has no login to put into. It is not the
// agent's doing, so it makes no verdict.
func (t *tunnel) noLogin(w http.ResponseWriter, r *http.Request, err error) {
	reason := "awkit has no " + t.rule.Login + " login to put in (" + err.Error() + "); sign in to the backend's CLI on this computer"
	t.ev.refused(Refusal{Method: r.Method, Path: clip(r.URL.Path, 200), Rule: RuleVersion + "#login", Reason: reason, Background: true})
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	io.WriteString(w, "awkit egress: "+reason+"\n")
}

// connEvent gathers a connection's event while its requests go.
type connEvent struct {
	mu sync.Mutex
	Connection
}

func (e *connEvent) setHost(host string) {
	e.mu.Lock()
	e.Host = host
	e.mu.Unlock()
}

func (e *connEvent) allow() {
	e.mu.Lock()
	e.Allowed = true
	e.mu.Unlock()
}

func (e *connEvent) refuse(rule, reason string) {
	e.mu.Lock()
	e.Rule, e.Reason = rule, reason
	e.mu.Unlock()
}

// fail says why an opened tunnel ended badly; the first reason stays.
func (e *connEvent) fail(reason string) {
	e.mu.Lock()
	if e.Reason == "" {
		e.Reason = reason
	}
	e.mu.Unlock()
}

func (e *connEvent) request() {
	e.mu.Lock()
	e.Requests++
	e.mu.Unlock()
}

func (e *connEvent) background() {
	e.mu.Lock()
	e.Background = true
	e.mu.Unlock()
}

// putLogin counts a request the proxy put a login into.
func (e *connEvent) putLogin(name string) {
	e.mu.Lock()
	e.Login = name
	e.LoginPut++
	e.mu.Unlock()
}

// answered counts what the host answered a request let through.
func (e *connEvent) answered(status int) {
	e.mu.Lock()
	if e.Statuses == nil {
		e.Statuses = map[int]int{}
	}
	e.Statuses[status]++
	e.mu.Unlock()
}

func (e *connEvent) refused(r Refusal) {
	e.mu.Lock()
	if len(e.Refused) < maxRefused {
		e.Refused = append(e.Refused, r)
	} else {
		e.RefusedMore++
	}
	e.mu.Unlock()
}

func (e *connEvent) done() Connection {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Connection
}

// refuseConnection answers a CONNECT (or a request that is not one) the
// policy refuses, and the connection ends.
func refuseConnection(w io.Writer, reason string) {
	body := "awkit egress: refused by the dispatch's network policy: " + reason + "\n"
	fmt.Fprintf(w, "HTTP/1.1 403 Forbidden\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

// canonical is a host as the rules name it: lower case, without the dot
// that ends a fully qualified name.
func canonical(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// hostOnly is a Host header's host, without its port.
func hostOnly(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return hostport
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// counted counts what goes through a connection.
type counted struct {
	net.Conn
	up, down atomic.Int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.up.Add(int64(n))
	return n, err
}

func (c *counted) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.down.Add(int64(n))
	return n, err
}

// buffered is a connection whose first bytes were read into r: a client may
// send its TLS hello right behind the CONNECT.
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// oneConn is a listener of one connection, for an http.Server to serve the
// requests of one tunnel. Its second Accept waits for the connection to
// close.
type oneConn struct {
	conn  net.Conn
	taken bool
	once  sync.Once
	done  chan struct{}
}

func (l *oneConn) Accept() (net.Conn, error) {
	if !l.taken {
		l.taken = true
		return l.conn, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) finish()        { l.once.Do(func() { close(l.done) }) }
func (l *oneConn) Close() error   { l.finish(); return nil }
func (l *oneConn) Addr() net.Addr { return l.conn.LocalAddr() }
