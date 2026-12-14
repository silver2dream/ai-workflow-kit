package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// defaultsCase is a case of testdata/defaults.json: the workbench's settings
// page reads the same cases, so that the defaults it shows are the ones the
// engine gives.
type defaultsCase struct {
	Name string `json:"name"`
	// What the file sets of each role (agents.implementer, agents.reviewer,
	// agents.resolver), and what the role then runs with.
	ImplementerSet *shown `json:"implementer_set"`
	ReviewerSet    *shown `json:"reviewer_set"`
	ResolverSet    *shown `json:"resolver_set"`
	TesterSet      *shown `json:"tester_set"`
	JudgeSet       *shown `json:"judge_set"`
	TriageSet      *shown `json:"triage_set"`
	InterpreterSet *shown `json:"interpreter_set"`
	Implementer    shown  `json:"implementer"`
	Reviewer       shown  `json:"reviewer"`
	Resolver       shown  `json:"resolver"`
	Tester         shown  `json:"tester"`
	Judge          shown  `json:"judge"`
	Triage         shown  `json:"triage"`
	Interpreter    shown  `json:"interpreter"`
	// Providers are the names of the providers the file has (design.md
	// §5.5, 5.1), which the judge may run on.
	Providers []string `json:"providers"`
}

// shown is a role's settings: as a case sets them, or as it gets them.
type shown struct {
	Backend string  `json:"backend"`
	Model   string  `json:"model"`
	Effort  string  `json:"effort"`
	Minutes int     `json:"minutes"`
	USD     float64 `json:"usd"`
}

func (s shown) role() config.AgentRole {
	return config.AgentRole{Backend: s.Backend, Model: s.Model, Effort: s.Effort, Minutes: s.Minutes, USD: s.USD}
}

// configOf is the configuration a project's file of a case gives, read as a
// file is: what it leaves out gets its default.
func configOf(t *testing.T, c defaultsCase) *config.Config {
	t.Helper()
	var b strings.Builder
	b.WriteString("version: \"1.3\"\nproject: {name: p, type: single-repo}\nrepos: [{name: root, path: ./, type: root}]\ngit: {integration_branch: develop, release_branch: main}\n")
	if s := c.ImplementerSet; s != nil {
		fmt.Fprintf(&b, "agents:\n  implementer: {backend: %q, model: %q, effort: %q, minutes: %d, usd: %v}\n", s.Backend, s.Model, s.Effort, s.Minutes, s.USD)
	}
	for i, name := range c.Providers {
		if i == 0 {
			b.WriteString("providers:\n")
		}
		fmt.Fprintf(&b, "  %s: {api: openai, base_url: \"https://api.example.com/v1\", key_env: EXAMPLE_KEY, model: gpt-small}\n", name)
	}
	cfg, err := config.Parse("config.yaml", []byte(b.String()))
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	if c.ReviewerSet != nil {
		cfg.Agents.Reviewer = c.ReviewerSet.role()
	}
	if c.ResolverSet != nil {
		cfg.Agents.Resolver = c.ResolverSet.role()
	}
	if c.TesterSet != nil {
		cfg.Agents.Tester = c.TesterSet.role()
	}
	if c.JudgeSet != nil {
		cfg.Agents.Judge = c.JudgeSet.role()
	}
	if c.TriageSet != nil {
		cfg.Agents.Triage = c.TriageSet.role()
	}
	if c.InterpreterSet != nil {
		cfg.Agents.Interpreter = c.InterpreterSet.role()
	}
	return cfg
}

// The agents' settings from a configuration, for every case the settings
// page shows the defaults of.
func TestFromConfig_TheDefaultsCases(t *testing.T) {
	data, err := os.ReadFile("testdata/defaults.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []defaultsCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		a, err := FromConfig(configOf(t, c))
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		for _, got := range []struct {
			role string
			p    Profile
			want shown
		}{{"implementer", a.Implementer, c.Implementer}, {"reviewer", a.Reviewer, c.Reviewer}, {"resolver", a.Resolver, c.Resolver}, {"tester", a.Tester, c.Tester}, {"judge", a.Judge, c.Judge}, {"triage", a.Triage, c.Triage}, {"interpreter", a.Interpreter, c.Interpreter}} {
			if have := (shown{got.p.Backend, got.p.Model, got.p.Effort, got.p.Minutes, got.p.USD}); have != got.want {
				t.Errorf("%s, the %s: %+v, want %+v", c.Name, got.role, have, got.want)
			}
		}
	}
}

// The implementer's settings as the roles that follow it read them, from
// agents.implementer and from the keys it had before; settings past a
// role's limits are refused, naming the key.
func TestFromConfig(t *testing.T) {
	cfg := config.Default()
	if p := ImplementerOf(cfg); p != (Profile{Role: Implementer, Backend: Codex, Tools: ShellTools, Minutes: 30}) {
		t.Errorf("the default implementer: %+v", p)
	}
	cfg.Worker.Backend, cfg.Worker.ClaudeCode.Model, cfg.Worker.ClaudeCode.Effort = ClaudeCode, "opus", "high"
	if p := ImplementerOf(cfg); p.Backend != ClaudeCode || p.Model != "opus" || p.Effort != "high" {
		t.Errorf("a Claude Code implementer, under the keys of before: %+v", p)
	}
	// The new key: Codex has a model and an effort of its own, and the
	// resolver works as the implementer does.
	cfg = config.Default()
	cfg.Agents.Implementer = config.AgentRole{Backend: Codex, Model: "gpt-5-codex", Effort: "low", Minutes: 45, USD: 2}
	a, err := FromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Profile{Role: Implementer, Backend: Codex, Model: "gpt-5-codex", Effort: "low", Tools: ShellTools, Minutes: 45, USD: 2}); a.Implementer != want {
		t.Errorf("the implementer of agents.implementer: %+v, want %+v", a.Implementer, want)
	}
	if a.Resolver.Backend != Codex || a.Resolver.Model != "gpt-5-codex" || a.Resolver.Effort != "low" || a.Resolver.Minutes != 20 {
		t.Errorf("the resolver of a Codex implementer with a model: %+v", a.Resolver)
	}
	// The tester: its defaults, the project's settings of it, and the
	// model the tests had before (review.jittest.model, a model of Claude
	// Code's) where agents.tester names none.
	if want := (Profile{Role: Tester, Backend: ClaudeCode, Model: "sonnet", Tools: ShellTools, Minutes: 15, SchemaRetries: 1}); a.Tester != want {
		t.Errorf("the default tester: %+v", a.Tester)
	}
	cfg.Review.JiTTest.Model = "haiku"
	if a, err := FromConfig(cfg); err != nil || a.Tester.Model != "haiku" {
		t.Errorf("the model of review.jittest.model: %+v, %v", a.Tester, err)
	}
	cfg.Agents.Tester = config.AgentRole{Model: "opus", Minutes: 40, USD: 1}
	if a, err := FromConfig(cfg); err != nil || a.Tester.Model != "opus" || a.Tester.Minutes != 40 || a.Tester.USD != 1 {
		t.Errorf("the tester of agents.tester: %+v, %v", a.Tester, err)
	}
	cfg.Agents.Tester = config.AgentRole{Backend: Codex}
	if a, err := FromConfig(cfg); err != nil || a.Tester.Backend != Codex || a.Tester.Model != "" {
		t.Errorf("a tester on Codex is given Claude Code's model: %+v, %v", a.Tester, err)
	}
	cfg.Agents.Tester = config.AgentRole{Minutes: 90}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), "agents.tester: the tester's time limit is 90 minutes: it must be 1 to 60") {
		t.Errorf("a tester past its limit: %v", err)
	}
	cfg.Agents.Tester, cfg.Review.JiTTest.Model = config.AgentRole{}, "sonnet"
	const before = " (what it leaves out is read from "
	for _, c := range []struct {
		set  func(*config.Config)
		want string
	}{
		{func(c *config.Config) { c.Agents.Implementer.Minutes = 500 }, "agents.implementer" + before + "worker.backend, worker.claude_code): the implementer's time limit is 500 minutes: it must be 1 to 240"},
		{func(c *config.Config) { c.Timeouts.CodexMinutes = 300 }, "agents.implementer" + before + "worker.backend, worker.claude_code, timeouts.codex_minutes): the implementer's time limit is 300 minutes: it must be 1 to 240"},
		{func(c *config.Config) { c.Agents.Implementer.Backend = "nobody" }, "agents.implementer" + before + "worker.claude_code, timeouts.codex_minutes): the implementer cannot run on \"nobody\""},
		{func(c *config.Config) { c.Worker.Backend = "nobody" }, "agents.implementer" + before + "worker.backend, worker.claude_code, timeouts.codex_minutes): the implementer cannot run on \"nobody\""},
		{func(c *config.Config) {
			c.Agents.Implementer = config.AgentRole{Backend: ClaudeCode, Model: "opus", Effort: "ultra", Minutes: 10}
		}, "agents.implementer: the implementer's effort \"ultra\" is not one the claude CLI takes"},
		{func(c *config.Config) {
			c.Agents.Implementer = config.AgentRole{Backend: Codex, Effort: "huge"}
		}, "agents.implementer" + before + "worker.claude_code, timeouts.codex_minutes): the implementer's effort \"huge\" is not one codex takes"},
		{func(c *config.Config) { c.Agents.Implementer.USD = -1 }, "agents.implementer" + before + "worker.backend, worker.claude_code, timeouts.codex_minutes): the implementer's spend limit is negative"},
		{func(c *config.Config) { c.Agents.Implementer.Minutes = -5 }, "agents.implementer" + before + "worker.backend, worker.claude_code): the implementer's time limit is -5 minutes: it must be 1 to 240"},
		{func(c *config.Config) { c.Agents.Reviewer.Minutes = 500 }, "agents.reviewer: the reviewer's time limit is 500 minutes: it must be 1 to 120"},
		{func(c *config.Config) { c.Agents.Resolver.Backend = "nobody" }, "agents.resolver: the resolver cannot run on \"nobody\""},
		{func(c *config.Config) { c.Agents.Reviewer.Effort = "minimal" }, "agents.reviewer: the reviewer's effort \"minimal\" is not one the claude CLI takes"},
		{func(c *config.Config) { c.Agents.Resolver.Backend, c.Agents.Resolver.Effort = Codex, "huge" }, "agents.resolver: the resolver's effort \"huge\" is not one codex takes"},
		{func(c *config.Config) { c.Agents.Reviewer.USD = -1 }, "agents.reviewer: the reviewer's spend limit is negative"},
	} {
		cfg := config.Default()
		c.set(cfg)
		if _, err := FromConfig(cfg); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("err = %v, want %q", err, c.want)
		}
	}
	// The judge on agy, a CLI of this computer as Claude Code and Codex are,
	// and not one of providers (design.md §5.5, 5.2).
	cfg = config.Default()
	cfg.Agents.Judge = config.AgentRole{Backend: Agy, Model: "gemini-4-hydrogen-low"}
	if a, err := FromConfig(cfg); err != nil || a.Judge.Backend != Agy || a.Judge.Model != "gemini-4-hydrogen-low" || a.Judge.Tools != NoTools {
		t.Errorf("a judge on agy: %+v, %v", a.Judge, err)
	}
	if !IsCLI(Agy) || !IsCLI(ClaudeCode) || !IsCLI(Codex) || IsCLI("openai") || IsCLI("claude") {
		t.Error("IsCLI")
	}
	if MaxMinutes(Reviewer) != 120 || MaxMinutes(Resolver) != 120 || MaxMinutes("nobody") != 0 {
		t.Errorf("max minutes: %d %d", MaxMinutes(Reviewer), MaxMinutes(Resolver))
	}
	if e := CodexEfforts(); len(e) == 0 || e[0] != "minimal" {
		t.Errorf("codex efforts: %v", e)
	}
}

// The configuration names the backends whose steps engine.max_per_backend
// bounds: they are the runtime's.
func TestAgentBackendsAreTheRuntimes(t *testing.T) {
	if got, want := config.AgentBackends, []string{ClaudeCode, Codex, Agy}; !slices.Equal(got, want) {
		t.Errorf("config.AgentBackends = %v, want %v", got, want)
	}
	runner := NewRunner()
	for _, backend := range config.AgentBackends {
		if runner.adapters[backend] == nil {
			t.Errorf("no adapter of %s", backend)
		}
	}
}
