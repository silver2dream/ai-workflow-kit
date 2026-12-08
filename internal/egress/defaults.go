package egress

import (
	"slices"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// RoleVerify is the container the engine runs a ticket's build and tests
// in: the code the agent wrote, with the package sources and nothing else.
const RoleVerify = "verify"

// The agent backends, as the agent runtime names them.
const (
	backendClaude = "claude-code"
	backendCodex  = "codex"
)

var readOnly = []string{"GET", "HEAD"}

// ClaudeRule is Claude Code's model API. Besides messages, Claude Code
// signed in with a subscription asks on its own for its organization's
// settings and policy limits, and for its account's profile (measured with
// 2.1.332): those are refused, since settings from elsewhere would change
// what the role allows, and the profile is not the dispatch's business.
func ClaudeRule() Rule {
	return Rule{
		Host:       "api.anthropic.com",
		Methods:    []string{"POST"},
		Paths:      []string{"/v1/messages"},
		Background: []string{"/api/claude_code", "/api/oauth"},
		Login:      LoginAnthropic,
	}
}

// CodexChatGPTRule is Codex signed in with ChatGPT. Measured with 0.172 and
// a real login on 2026-12-02: Codex answers over a WebSocket on responses;
// it cannot do without the check of its account's workspaces; it asks for
// its models and retries when refused, so they are allowed (they are only
// read); it works without its user settings, plugins, MCP and analytics,
// which it asks for on its own and are background.
func CodexChatGPTRule() Rule {
	return Rule{
		Host:    "chatgpt.com",
		Methods: []string{"GET", "POST"},
		Paths: []string{
			"/backend-api/codex/responses",
			"/backend-api/codex/models",
			"/backend-api/wham/accounts/check",
		},
		Background: []string{
			"/backend-api/ps",
			"/backend-api/plugins",
			"/backend-api/codex/analytics-events",
			"/backend-api/wham/settings",
		},
		Login:     LoginChatGPT,
		WebSocket: true,
	}
}

// codexBackgroundHosts are hosts Codex reaches on its own: its experiments
// (measured with 0.172), and the renewal of its login, which the CLI on the
// host does instead.
var codexBackgroundHosts = []string{"ab.chatgpt.com", "auth.openai.com"}

// CodexAPIKeyRule is Codex with an OpenAI API key.
func CodexAPIKeyRule() Rule {
	return Rule{
		Host:    "api.openai.com",
		Methods: []string{"GET", "POST"},
		Paths:   []string{"/v1/responses", "/v1/models"},
		Login:   LoginOpenAI,
	}
}

// registries are the package sources of each toolchain. Each only reads: a
// GET to them makes none of them fetch from another host, except Go's
// module proxy and checksum database, whose module paths are checked.
var registries = map[string][]Rule{
	repo.ToolchainGo: {
		{Host: "proxy.golang.org", Methods: readOnly, GoModules: true},
		{Host: "sum.golang.org", Methods: readOnly, GoModules: true},
	},
	repo.ToolchainNode:   {{Host: "registry.npmjs.org", Methods: readOnly}},
	repo.ToolchainPython: {{Host: "pypi.org", Methods: readOnly}, {Host: "files.pythonhosted.org", Methods: readOnly}},
	repo.ToolchainDotnet: {{Host: "api.nuget.org", Methods: readOnly}},
}

// Spec is what a dispatch's policy is made from.
type Spec struct {
	// Role is the agent's role, or RoleVerify.
	Role string
	// Backend is the agent's CLI: claude-code, codex or agy. None for verify.
	Backend string
	// CodexLogin is how Codex is signed in: LoginChatGPT or LoginOpenAI.
	CodexLogin string
	// Toolchains are the project's languages, whose package sources the
	// implementer and the verify container may read.
	Toolchains []string
	// ModuleHosts are the project's own Go module hosts (its go.sum, its
	// configuration), added to DefaultModuleHosts.
	ModuleHosts []string
	// Sources are the project's own package sources (a private registry):
	// read only, with no login.
	Sources []string
}

// PolicyFor is the policy of a dispatch: its backend's model API, and for
// the implementer and the verify container the project's package sources.
func PolicyFor(s Spec) Policy {
	p := Policy{Role: s.Role}
	switch s.Backend {
	case backendClaude:
		p.Rules = append(p.Rules, ClaudeRule())
	case backendCodex:
		if s.CodexLogin == LoginOpenAI {
			p.Rules = append(p.Rules, CodexAPIKeyRule())
		} else {
			p.Rules = append(p.Rules, CodexChatGPTRule())
		}
		p.BackgroundHosts = append(p.BackgroundHosts, codexBackgroundHosts...)
	case BackendAgy:
		p.Rules = append(p.Rules, AgyRule(), AgyProfileRule())
		p.BackgroundHosts = append(p.BackgroundHosts, agyBackgroundHosts...)
	}
	// The roles that build and test what a ticket needs reach the package
	// sources: the implementer, the tester, and the verify container.
	if s.Role == "implementer" || s.Role == "tester" || s.Role == RoleVerify {
		for _, toolchain := range s.Toolchains {
			for _, r := range registries[toolchain] {
				p = p.with(r)
			}
		}
		for _, host := range s.Sources {
			p = p.with(Rule{Host: strings.ToLower(strings.TrimSpace(host)), Methods: readOnly})
		}
	}
	p.ModuleHosts = append([]string(nil), DefaultModuleHosts...)
	for _, host := range s.ModuleHosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host != "" && !slices.Contains(p.ModuleHosts, host) {
			p.ModuleHosts = append(p.ModuleHosts, host)
		}
	}
	return p
}

// with adds a rule for a host the policy does not have yet. A host has one
// rule: a project's own source never loosens a model API's.
func (p Policy) with(r Rule) Policy {
	if r.Host == "" {
		return p
	}
	if _, ok := p.rule(r.Host); ok {
		return p
	}
	p.Rules = append(p.Rules, r)
	return p
}
