package egress

import (
	"net/http"
	"slices"
	"strings"
)

// RuleVersion names the rules of this package in a verdict: `egress/1#host`
// is a host the role may not reach.
const RuleVersion = "egress/1"

// The logins the proxy puts in. Which one a backend uses is the rule's.
const (
	// LoginAnthropic is the Claude login: an API key or a subscription's
	// token.
	LoginAnthropic = "anthropic"
	// LoginOpenAI is an OpenAI API key, for Codex.
	LoginOpenAI = "openai"
	// LoginChatGPT is Codex's ChatGPT login: a token and its account.
	LoginChatGPT = "chatgpt"
)

// Rule is what a role may do on one host.
type Rule struct {
	Host string
	// Methods are the methods a request may have.
	Methods []string
	// Paths are where a request may go: a path is allowed when it is one of
	// them or under one. None means any path.
	Paths []string
	// Background are paths a backend's CLI asks for on its own (plugins,
	// analytics): they are refused like any other, but they are not the
	// agent's doing, so they make no verdict.
	Background []string
	// Unavailable are paths a backend's CLI asks for on its own and gives
	// up when refused, but goes on without when they are not to be had: the
	// proxy answers them itself with 503, and sends nothing on. Like
	// Background, they make no verdict.
	Unavailable []string
	// Closed lets nothing through on the host: the rule is there for what
	// the proxy answers itself (Background, Unavailable).
	Closed bool
	// Login is the login put into the request; "" puts in none.
	Login string
	// WebSocket lets an allowed request be upgraded.
	WebSocket bool
	// GoModules: the path names a Go module (a module proxy, a checksum
	// database), and the module's host must be one the policy allows. A
	// module proxy fetches a module from wherever its path says, so a path
	// with any host in it is a request to that host.
	GoModules bool
}

// Policy is what one dispatch may reach.
type Policy struct {
	Role  string
	Rules []Rule
	// ModuleHosts are the hosts a Go module's path may start with.
	ModuleHosts []string
	// BackgroundHosts are hosts a backend's CLI reaches on its own
	// (experiments, telemetry): refused like any host off the list, but
	// they are not the agent's doing, so they make no verdict.
	BackgroundHosts []string
}

// rule is the rule of host.
func (p Policy) rule(host string) (Rule, bool) {
	for _, r := range p.Rules {
		if r.Host == host {
			return r, true
		}
	}
	return Rule{}, false
}

// Hosts lists the hosts the policy allows: one whose rule is closed lets
// nothing through, and is not among them.
func (p Policy) Hosts() []string {
	var hosts []string
	for _, r := range p.Rules {
		if !r.Closed {
			hosts = append(hosts, r.Host)
		}
	}
	return hosts
}

// refusal is why a request is not let through.
type refusal struct {
	Rule   string // the rule, as in a verdict: egress/1#path
	Reason string
	// Background: a request the CLI makes on its own, not the agent.
	Background bool
	// Unavailable: answered as not to be had (503), not as refused.
	Unavailable bool
}

// check says why the request may not go to the rule's host, or nil.
func (r Rule) check(req *http.Request, moduleHosts []string) *refusal {
	if underAny(req.URL.EscapedPath(), r.Background) {
		return &refusal{Rule: RuleVersion + "#path", Reason: "a request " + r.Host + "'s CLI makes on its own, which the dispatch does not need", Background: true}
	}
	if underAny(req.URL.EscapedPath(), r.Unavailable) {
		return &refusal{Rule: RuleVersion + "#path", Reason: "a request " + r.Host + "'s CLI makes on its own, which the dispatch does not need and is told is not available", Background: true, Unavailable: true}
	}
	if r.Closed {
		return &refusal{Rule: RuleVersion + "#path", Reason: "nothing is allowed on " + r.Host}
	}
	if upgrade(req) && !r.WebSocket {
		return &refusal{Rule: RuleVersion + "#websocket", Reason: "a WebSocket is not allowed on " + r.Host}
	}
	if !slices.Contains(r.Methods, req.Method) {
		return &refusal{Rule: RuleVersion + "#method", Reason: req.Method + " is not allowed on " + r.Host + "; only " + strings.Join(r.Methods, ", ")}
	}
	path := req.URL.EscapedPath()
	if len(r.Paths) > 0 {
		if !plain(path) {
			return &refusal{Rule: RuleVersion + "#path", Reason: "the path is not a plain path: it has dot segments, escaped slashes or dots"}
		}
		if !underAny(path, r.Paths) {
			return &refusal{Rule: RuleVersion + "#path", Reason: "this path is not allowed on " + r.Host}
		}
	}
	if r.GoModules {
		if host, ok := moduleHost(req.URL.Path); ok && !slices.Contains(moduleHosts, host) {
			return &refusal{Rule: RuleVersion + "#module", Reason: "Go modules from " + host + " are not allowed: a module proxy would fetch from that host. Add it to the project's module hosts if the project needs it"}
		}
	}
	return nil
}

// upgrade reports whether the request asks to become a WebSocket.
func upgrade(req *http.Request) bool {
	return strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
}

// plain reports whether an escaped path is plain: no dot segments, no empty
// segments, and nothing escaped that the server would read as a slash, a
// backslash or a dot. A rule that allows a path must not be passed by one
// the server reads as another.
func plain(escaped string) bool {
	if !strings.HasPrefix(escaped, "/") || strings.Contains(escaped, "\\") || strings.Contains(escaped, "//") {
		return false
	}
	lower := strings.ToLower(escaped)
	for _, bad := range []string{"%2f", "%5c", "%2e", "%00"} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	for _, seg := range strings.Split(escaped, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// underAny reports whether a path is one of the prefixes or under one: a
// prefix is a whole segment, so /v1/messages takes in /v1/messages/x and not
// /v1/messagesx.
func underAny(path string, prefixes []string) bool {
	for _, p := range prefixes {
		p = strings.TrimSuffix(p, "/")
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// moduleHost is the host of the Go module a module proxy's or a checksum
// database's path names, when it names one:
//
//	/<module>/@v/list, /<module>/@v/<version>.zip, /<module>/@latest
//	/lookup/<module>@<version>                       (a checksum database)
//	/sumdb/<database>/lookup/<module>@<version>      (one through a proxy)
//
// The tiles of a checksum database name no module.
func moduleHost(path string) (string, bool) {
	path = strings.TrimPrefix(path, "/")
	if rest, ok := strings.CutPrefix(path, "sumdb/"); ok {
		_, after, found := strings.Cut(rest, "/")
		if !found {
			return "", false
		}
		path = after
	}
	var module string
	if rest, ok := strings.CutPrefix(path, "lookup/"); ok {
		module, _, _ = strings.Cut(rest, "@")
	} else if i := strings.Index(path, "/@v/"); i > 0 {
		module = path[:i]
	} else if before, ok := strings.CutSuffix(path, "/@latest"); ok {
		module = before
	} else {
		return "", false
	}
	host, _, _ := strings.Cut(module, "/")
	if host == "" {
		return "", false
	}
	return strings.ToLower(host), true
}

// The hosts a Go module's path may start with in every project. A
// project's own (the hosts of its go.sum, ones its configuration adds) are
// added to these.
var DefaultModuleHosts = []string{
	"github.com", "gitlab.com", "bitbucket.org",
	"golang.org", "google.golang.org", "cloud.google.com", "go.googlesource.com",
	"gopkg.in", "go.uber.org", "go.opentelemetry.io", "go.etcd.io",
	"k8s.io", "sigs.k8s.io", "honnef.co", "mvdan.cc", "modernc.org", "gotest.tools",
}

// ModuleHostsOf lists the hosts of the modules a go.sum names.
func ModuleHostsOf(goSum []byte) []string {
	var hosts []string
	for _, line := range strings.Split(string(goSum), "\n") {
		module, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		host, _, found := strings.Cut(module, "/")
		if !found || !strings.Contains(host, ".") {
			continue
		}
		host = strings.ToLower(host)
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts
}
