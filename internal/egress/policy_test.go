package egress

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func request(method, rawURL string, header ...string) *http.Request {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic(err)
	}
	r := &http.Request{Method: method, URL: u, Header: http.Header{}, Host: u.Host}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return r
}

func TestRuleCheck(t *testing.T) {
	claude := ClaudeRule()
	chatgpt := CodexChatGPTRule()
	npm := Rule{Host: "registry.npmjs.org", Methods: readOnly}
	goproxy := Rule{Host: "proxy.golang.org", Methods: readOnly, GoModules: true}
	sumdb := Rule{Host: "sum.golang.org", Methods: readOnly, GoModules: true}
	hosts := []string{"github.com", "golang.org"}

	cases := []struct {
		name       string
		rule       Rule
		req        *http.Request
		want       string // the refusal's rule, "" when allowed
		background bool
	}{
		{"claude's messages", claude, request("POST", "https://api.anthropic.com/v1/messages?beta=true"), "", false},
		{"claude's token count", claude, request("POST", "https://api.anthropic.com/v1/messages/count_tokens"), "", false},
		{"another claude API", claude, request("POST", "https://api.anthropic.com/v1/files"), "#path", false},
		{"a name that starts alike", claude, request("POST", "https://api.anthropic.com/v1/messagesx"), "#path", false},
		{"a dot segment", claude, request("POST", "https://api.anthropic.com/v1/messages/../files"), "#path", false},
		{"an escaped dot segment", claude, request("POST", "https://api.anthropic.com/v1/messages/%2e%2e/files"), "#path", false},
		{"an escaped slash", claude, request("POST", "https://api.anthropic.com/v1/messages%2f..%2ffiles"), "#path", false},
		{"an empty segment", claude, request("POST", "https://api.anthropic.com/v1//messages"), "#path", false},
		{"a GET of messages", claude, request("GET", "https://api.anthropic.com/v1/messages"), "#method", false},
		{"claude's organization settings", claude, request("GET", "https://api.anthropic.com/api/claude_code/settings"), "#path", true},
		{"claude's policy limits", claude, request("GET", "https://api.anthropic.com/api/claude_code/policy_limits"), "#path", true},
		{"claude's profile", claude, request("GET", "https://api.anthropic.com/api/oauth/profile"), "#path", true},
		{"another claude page under /api", claude, request("GET", "https://api.anthropic.com/api/organizations"), "#method", false},
		{"a WebSocket where none is allowed", claude, request("POST", "https://api.anthropic.com/v1/messages", "Upgrade", "websocket", "Connection", "Upgrade"), "#websocket", false},
		{"codex's responses over a WebSocket", chatgpt, request("GET", "https://chatgpt.com/backend-api/codex/responses", "Upgrade", "websocket"), "", false},
		{"codex's plugins", chatgpt, request("GET", "https://chatgpt.com/backend-api/ps/plugins/installed?limit=200"), "#path", true},
		{"codex's analytics", chatgpt, request("POST", "https://chatgpt.com/backend-api/codex/analytics-events/events"), "#path", true},
		{"a background path with a method off the list", chatgpt, request("DELETE", "https://chatgpt.com/backend-api/ps/plugins/x"), "#path", true},
		{"codex's user settings", chatgpt, request("GET", "https://chatgpt.com/backend-api/wham/settings/user"), "#path", true},
		{"codex's workspaces", chatgpt, request("GET", "https://chatgpt.com/backend-api/wham/accounts/check"), "", false},
		{"codex's models", chatgpt, request("GET", "https://chatgpt.com/backend-api/codex/models?client_version=0.172.0"), "", false},
		{"another chatgpt page", chatgpt, request("GET", "https://chatgpt.com/backend-api/conversation"), "#path", false},
		{"npm reads a package", npm, request("GET", "https://registry.npmjs.org/@types%2fnode"), "", false},
		{"npm publishes", npm, request("PUT", "https://registry.npmjs.org/evil-package"), "#method", false},
		{"a module from github", goproxy, request("GET", "https://proxy.golang.org/github.com/stretchr/testify/@v/list"), "", false},
		{"a module's zip", goproxy, request("GET", "https://proxy.golang.org/golang.org/x/net/@v/v0.30.0.zip"), "", false},
		{"a module's latest", goproxy, request("GET", "https://proxy.golang.org/github.com/x/y/@latest"), "", false},
		{"a module from anywhere", goproxy, request("GET", "https://proxy.golang.org/evil.example/c2VjcmV0/@v/list"), "#module", false},
		{"a checksum through the proxy", goproxy, request("GET", "https://proxy.golang.org/sumdb/sum.golang.org/lookup/evil.example/x@v1.0.0"), "#module", false},
		{"the database's tiles", goproxy, request("GET", "https://proxy.golang.org/sumdb/sum.golang.org/tile/8/0/001"), "", false},
		{"a checksum of github", sumdb, request("GET", "https://sum.golang.org/lookup/github.com/x/y@v1.2.3"), "", false},
		{"a checksum from anywhere", sumdb, request("GET", "https://sum.golang.org/lookup/evil.example/x@v1.0.0"), "#module", false},
		{"the database's head", sumdb, request("GET", "https://sum.golang.org/latest"), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.rule.check(c.req, hosts)
			if c.want == "" {
				if got != nil {
					t.Fatalf("refused: %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("allowed; want %s", c.want)
			}
			if got.Rule != RuleVersion+c.want || got.Background != c.background || got.Reason == "" {
				t.Fatalf("refusal = %+v; want rule %s, background %v", got, RuleVersion+c.want, c.background)
			}
		})
	}
}

func TestModuleHost(t *testing.T) {
	cases := map[string]string{
		"/github.com/Masterminds/semver/@v/list":   "github.com",
		"/GOLANG.org/x/net/@v/v0.1.0.mod":          "golang.org",
		"/lookup/go.uber.org/zap@v1.27.0":          "go.uber.org",
		"/sumdb/sum.golang.org/lookup/k8s.io/x@v1": "k8s.io",
		"/gopkg.in/yaml.v3/@latest":                "gopkg.in",
		"/sumdb/sum.golang.org/supported":          "",
		"/tile/8/0/001":                            "",
		"/latest":                                  "",
		"/":                                        "",
		"/@v/list":                                 "",
		"/sumdb":                                   "",
	}
	for path, want := range cases {
		got, ok := moduleHost(path)
		if ok != (want != "") || got != want {
			t.Errorf("moduleHost(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
}

func TestModuleHostsOf(t *testing.T) {
	sum := "github.com/a/b v1.0.0 h1:x=\ngithub.com/a/b v1.0.0/go.mod h1:y=\nGo.Uber.org/zap v1.27.0 h1:z=\n\nmodernc.org/sqlite v1 h1:w=\nlocalmodule v0 h1:q=\n"
	got := ModuleHostsOf([]byte(sum))
	want := []string{"github.com", "go.uber.org", "modernc.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("ModuleHostsOf = %v, want %v", got, want)
	}
}

func TestPolicyFor(t *testing.T) {
	go_ := []string{"go", "node"}
	cases := []struct {
		name string
		spec Spec
		want []string
	}{
		{"the implementer on claude", Spec{Role: "implementer", Backend: "claude-code", Toolchains: go_}, []string{"api.anthropic.com", "proxy.golang.org", "sum.golang.org", "registry.npmjs.org"}},
		{"the implementer on codex", Spec{Role: "implementer", Backend: "codex", Toolchains: []string{"python"}}, []string{"chatgpt.com", "pypi.org", "files.pythonhosted.org"}},
		{"codex with an API key", Spec{Role: "implementer", Backend: "codex", CodexLogin: LoginOpenAI, Toolchains: []string{"dotnet"}}, []string{"api.openai.com", "api.nuget.org"}},
		{"the reviewer reads no package", Spec{Role: "reviewer", Backend: "claude-code", Toolchains: go_}, []string{"api.anthropic.com"}},
		{"the tester builds and runs tests", Spec{Role: "tester", Backend: "claude-code", Toolchains: go_, Sources: []string{"npm.example.com"}}, []string{"api.anthropic.com", "proxy.golang.org", "sum.golang.org", "registry.npmjs.org", "npm.example.com"}},
		{"the resolver reads no package", Spec{Role: "resolver", Backend: "codex", Toolchains: go_}, []string{"chatgpt.com"}},
		{"the verify container reaches no model", Spec{Role: RoleVerify, Toolchains: go_}, []string{"proxy.golang.org", "sum.golang.org", "registry.npmjs.org"}},
		{"a project's own source", Spec{Role: "implementer", Backend: "claude-code", Sources: []string{" NPM.Example.com "}}, []string{"api.anthropic.com", "npm.example.com"}},
		{"a source never loosens a model API", Spec{Role: "implementer", Backend: "claude-code", Sources: []string{"api.anthropic.com"}}, []string{"api.anthropic.com"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := PolicyFor(c.spec)
			if !slices.Equal(p.Hosts(), c.want) {
				t.Fatalf("hosts = %v, want %v", p.Hosts(), c.want)
			}
			if p.Role != c.spec.Role {
				t.Fatalf("role = %q", p.Role)
			}
			for _, r := range p.Rules {
				if r.Login == "" && slices.ContainsFunc(r.Methods, func(m string) bool { return m != "GET" && m != "HEAD" }) {
					t.Fatalf("%s takes %v with no login: a package source must only be read", r.Host, r.Methods)
				}
			}
		})
	}
	if bg := PolicyFor(Spec{Role: "reviewer", Backend: "codex"}).BackgroundHosts; !slices.Equal(bg, []string{"ab.chatgpt.com", "auth.openai.com"}) {
		t.Fatalf("codex's background hosts = %v", bg)
	}
	if bg := PolicyFor(Spec{Role: "reviewer", Backend: "claude-code"}).BackgroundHosts; len(bg) != 0 {
		t.Fatalf("claude's background hosts = %v", bg)
	}
	anthropic, _ := PolicyFor(Spec{Role: "implementer", Backend: "claude-code", Sources: []string{"api.anthropic.com"}}).rule("api.anthropic.com")
	if anthropic.Login != LoginAnthropic || !slices.Equal(anthropic.Methods, []string{"POST"}) {
		t.Fatalf("a project's source changed the model API's rule: %+v", anthropic)
	}
}

func TestPolicyFor_ModuleHosts(t *testing.T) {
	p := PolicyFor(Spec{Role: "implementer", Backend: "claude-code", ModuleHosts: []string{"GitHub.com", "go.example.org", ""}})
	if !slices.Contains(p.ModuleHosts, "go.example.org") {
		t.Fatalf("the project's module host is missing: %v", p.ModuleHosts)
	}
	count := 0
	for _, h := range p.ModuleHosts {
		if h == "github.com" {
			count++
		}
		if h == "" || strings.ToLower(h) != h {
			t.Fatalf("module hosts %v has %q", p.ModuleHosts, h)
		}
	}
	if count != 1 {
		t.Fatalf("github.com is listed %d times", count)
	}
	if len(DefaultModuleHosts) != len(PolicyFor(Spec{}).ModuleHosts) {
		t.Fatal("a policy with no project hosts lost some defaults")
	}
}
