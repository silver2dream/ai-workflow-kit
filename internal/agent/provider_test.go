package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// asking stands in for a provider: each question is kept, and answered by
// the next of its answers.
type asking struct {
	mu       sync.Mutex
	asked    []provider.Request
	answers  []provider.Answer
	errs     []error
	blocking bool
}

func (a *asking) Name() string { return "cheap" }

func (a *asking) Ask(ctx context.Context, req provider.Request) (provider.Answer, error) {
	a.mu.Lock()
	n := len(a.asked)
	a.asked = append(a.asked, req)
	a.mu.Unlock()
	if a.blocking {
		<-ctx.Done()
		return provider.Answer{}, provider.ErrStopped
	}
	var ans provider.Answer
	var err error
	if n < len(a.answers) {
		ans = a.answers[n]
	}
	if n < len(a.errs) {
		err = a.errs[n]
	}
	return ans, err
}

func providerEnvelope(t *testing.T, role Role, schema string) Envelope {
	t.Helper()
	p, err := Resolve(role, Profile{Backend: ClaudeCode}, Override{Backend: "cheap", Model: "gpt-small", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	env := Envelope{Profile: p, Prompt: "Judge this.", StateRoot: t.TempDir(), Issue: 12}
	if schema != "" {
		env.Schema = json.RawMessage(schema)
	}
	return env
}

// A role with no tools whose backend names a provider is asked through it:
// no CLI runs; its answer is checked against the schema and asked for again
// with what was wrong; what it used and cost is the run's; the run is
// recorded as any is.
func TestRun_Provider(t *testing.T) {
	r, dir := fake(t)
	p := &asking{answers: []provider.Answer{
		{Text: `{"count":"four"}`, Usage: provider.Usage{InputTokens: 100, OutputTokens: 10, USD: 0.001}},
		{Text: "```json\n{\"count\":4}\n```", Usage: provider.Usage{InputTokens: 120, CachedTokens: 80, OutputTokens: 12, USD: 0.002}},
	}}
	r.Providers = map[string]provider.Provider{"cheap": p}
	env := providerEnvelope(t, Judge, countSchema)
	res := r.Run(context.Background(), env)
	if res.Status != StatusOK || string(res.Output) != `{"count":4}` || res.Tries != 2 {
		t.Fatalf("result: %+v", res)
	}
	if res.Usage.Turns != 2 || res.Usage.InputTokens != 220 || res.Usage.CachedTokens != 80 || res.Usage.OutputTokens != 22 || res.Usage.CostUSD != 0.003 {
		t.Errorf("usage: %+v", res.Usage)
	}
	if len(p.asked) != 2 || p.asked[0].Model != "gpt-small" || p.asked[0].Effort != "low" || p.asked[0].Prompt != "Judge this." || string(p.asked[0].Schema) != countSchema {
		t.Errorf("asked: %+v", p.asked)
	}
	if !strings.Contains(p.asked[1].Prompt, "did not match the required JSON schema") || !strings.Contains(p.asked[1].Prompt, "is string, not integer") {
		t.Errorf("asked again with: %q", p.asked[1].Prompt)
	}
	if len(calls(t, dir)) != 0 {
		t.Error("a CLI ran")
	}
	if res.Expanded.Program != "provider cheap" || strings.Join(res.Expanded.Args, " ") != "--model gpt-small" {
		t.Errorf("what it was run with: %+v", res.Expanded)
	}
	events := readEvents(t, env.StateRoot)
	if !strings.Contains(events, `"backend":"cheap"`) || !strings.Contains(events, `"role":"judge"`) || strings.Contains(events, "Judge this.") {
		t.Errorf("the run on record: %s", events)
	}

	// No schema: its text is the answer.
	p = &asking{answers: []provider.Answer{{Text: "MATCH L-001"}}}
	r.Providers = map[string]provider.Provider{"cheap": p}
	if res := r.Run(context.Background(), providerEnvelope(t, Distiller, "")); res.Status != StatusOK || res.Text != "MATCH L-001" || res.Output != nil {
		t.Errorf("no schema: %+v", res)
	}
}

// How a run on a provider ends: its error, its time, its spend, a schema it
// never matches, a provider there is none of, a role with tools.
func TestRun_ProviderEnds(t *testing.T) {
	r, _ := fake(t)
	run := func(p *asking, env Envelope) Result {
		t.Helper()
		r.Providers = map[string]provider.Provider{"cheap": p}
		return r.Run(context.Background(), env)
	}
	if res := run(&asking{errs: []error{errors.New("the provider cheap answered 401: bad key")}}, providerEnvelope(t, Judge, countSchema)); res.Status != StatusFailed || res.Error != "the provider cheap answered 401: bad key" {
		t.Errorf("an error: %+v", res)
	}
	if res := run(&asking{answers: []provider.Answer{{Text: "four"}, {Text: "still four"}}}, providerEnvelope(t, Judge, countSchema)); res.Status != StatusSchema || res.Tries != 2 || !strings.Contains(res.Error, "not JSON") {
		t.Errorf("never matching: %+v", res)
	}
	env := providerEnvelope(t, Judge, "")
	env.Profile.USD = 0.01
	if res := run(&asking{answers: []provider.Answer{{Text: "x", Usage: provider.Usage{USD: 0.02}}}}, env); res.Status != StatusBudget || !strings.Contains(res.Error, "spent $0.02 of its $0.01") {
		t.Errorf("past its spend: %+v", res)
	}
	r.minute = 20 * time.Millisecond
	if res := run(&asking{blocking: true}, providerEnvelope(t, Judge, "")); res.Status != StatusTimeout || !strings.Contains(res.Error, "ran past its 2 minutes") {
		t.Errorf("past its time: %+v", res)
	}
	r.minute = 10 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.Providers = map[string]provider.Provider{"cheap": &asking{blocking: true}}
	if res := r.Run(ctx, providerEnvelope(t, Judge, "")); res.Status != StatusFailed || res.Error != "the run was stopped" {
		t.Errorf("stopped: %+v", res)
	}

	r.Providers = nil
	if res := r.Run(context.Background(), providerEnvelope(t, Judge, "")); res.Status != StatusRefused || !strings.Contains(res.Error, `no provider "cheap"`) {
		t.Errorf("a provider there is none of: %+v", res)
	}
	// A role with tools may not be asked through a provider: it is not run.
	if _, err := Resolve(Reviewer, Profile{Backend: ClaudeCode}, Override{Backend: "cheap"}); err == nil || !strings.Contains(err.Error(), "a provider answers a text, and has no tools") {
		t.Errorf("a role with tools on a provider: %v", err)
	}
	if _, err := Resolve(Judge, Profile{Backend: ClaudeCode}, Override{Backend: "Not A Name"}); err == nil || !strings.Contains(err.Error(), "or a provider of providers") {
		t.Errorf("no name of a provider: %v", err)
	}
	reviewer := Profile{Role: Reviewer, Backend: "cheap", Tools: ReadTools, Minutes: 5}
	r.Providers = map[string]provider.Provider{"cheap": &asking{}}
	if res := r.Run(context.Background(), Envelope{Profile: reviewer, Prompt: "x", Dir: t.TempDir()}); res.Status != StatusRefused {
		t.Errorf("a reviewer run on a provider: %+v", res)
	}
	// The provider's way refuses a role with tools of itself too, whatever
	// let it through: a provider has no tools to give it.
	given := &asking{answers: []provider.Answer{{Text: "x"}}}
	for _, tools := range []Tools{ReadTools, EditTools, ShellTools} {
		p := reviewer
		p.Tools = tools
		if res := r.runProvider(context.Background(), Envelope{Profile: p, Prompt: "x"}, given); res.Status != StatusRefused || !strings.Contains(res.Error, "has tools, and a provider has none") {
			t.Errorf("%s tools on the provider's way: %+v", tools, res)
		}
	}
	if len(given.asked) != 0 {
		t.Errorf("the provider was asked %d times", len(given.asked))
	}
}

// The runner is given the providers of a configuration; the judge's settings
// are agents.judge's, on the reviewer's backend where that names none, and
// one that names a provider there is none of is refused.
func TestProvidersOfTheConfiguration(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.Provider{"cheap": {API: config.ProviderOpenAI, BaseURL: "https://api.example.com/v1", KeyEnv: "CHEAP_KEY", Model: "gpt-small"}}
	r := NewRunner()
	if err := r.UseProviders(cfg); err != nil || r.Providers["cheap"] == nil || r.Providers["cheap"].Name() != "cheap" {
		t.Fatalf("providers: %v, %v", r.Providers, err)
	}
	a, err := FromConfig(cfg)
	if err != nil || a.Judge.Backend != a.Reviewer.Backend || a.Judge.Tools != NoTools {
		t.Fatalf("the judge with no agents.judge: %+v, %v", a.Judge, err)
	}
	cfg.Agents.Judge = config.AgentRole{Backend: "cheap"}
	if a, err := FromConfig(cfg); err != nil || a.Judge.Backend != "cheap" || a.Judge.Model != "" || a.Judge.Minutes != 2 {
		t.Errorf("the judge on a provider: %+v, %v", a.Judge, err)
	}
	cfg.Agents.Judge = config.AgentRole{Backend: "other"}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), `agents.judge: no provider "other"`) {
		t.Errorf("a provider there is none of: %v", err)
	}
	cfg.Providers["bad"] = config.Provider{API: "anthropic"}
	if err := NewRunner().UseProviders(cfg); err == nil || !strings.Contains(err.Error(), "providers.bad.api") {
		t.Errorf("an API awkit does not speak: %v", err)
	}
}

// The triage's settings are agents.triage's, on the reviewer's backend where
// that names none: a small model with no tools, which may be asked through a
// provider. Settings past its limits, and a provider there is none of, are
// refused by its key.
func TestTriageOfTheConfiguration(t *testing.T) {
	cfg := config.Default()
	a, err := FromConfig(cfg)
	if err != nil || a.Triage.Role != Triage || a.Triage.Backend != a.Reviewer.Backend || a.Triage.Backend != ClaudeCode || a.Triage.Model != "haiku" ||
		a.Triage.Tools != NoTools || a.Triage.Minutes != 2 || a.Triage.SchemaRetries != 1 || a.Triage.USD != 0 {
		t.Fatalf("the triage with no agents.triage: %+v, %v", a.Triage, err)
	}
	// A reviewer on another CLI: the triage follows it, on that CLI's own
	// model.
	cfg.Agents.Reviewer = config.AgentRole{Backend: Codex}
	if a, err := FromConfig(cfg); err != nil || a.Triage.Backend != Codex || a.Triage.Model != "" || a.Triage.Tools != NoTools {
		t.Errorf("the triage of a project on codex: %+v, %v", a.Triage, err)
	}
	// Its own settings are its own.
	cfg.Agents.Triage = config.AgentRole{Backend: ClaudeCode, Model: "sonnet", Effort: "low", Minutes: 5, USD: 0.2}
	if a, err := FromConfig(cfg); err != nil || a.Triage != (Profile{Role: Triage, Backend: ClaudeCode, Model: "sonnet", Effort: "low", Tools: NoTools, Minutes: 5, USD: 0.2, SchemaRetries: 1}) {
		t.Errorf("the triage as agents.triage sets it: %+v, %v", a.Triage, err)
	}
	cfg.Providers = map[string]config.Provider{"cheap": {API: config.ProviderOpenAI, BaseURL: "https://api.example.com/v1", KeyEnv: "CHEAP_KEY", Model: "gpt-small"}}
	cfg.Agents.Triage = config.AgentRole{Backend: "cheap"}
	if a, err := FromConfig(cfg); err != nil || a.Triage.Backend != "cheap" || a.Triage.Model != "" || a.Triage.Minutes != 2 {
		t.Errorf("the triage on a provider: %+v, %v", a.Triage, err)
	}
	cfg.Agents.Triage = config.AgentRole{Backend: "other"}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), `agents.triage: no provider "other"`) {
		t.Errorf("a provider there is none of: %v", err)
	}
	cfg.Agents.Triage = config.AgentRole{Minutes: 16}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), "agents.triage: the triage's time limit is 16 minutes: it must be 1 to 15") {
		t.Errorf("past its time: %v", err)
	}
	// It is the reviewer's backend that it follows, not the judge's.
	cfg.Agents.Triage = config.AgentRole{}
	cfg.Agents.Judge = config.AgentRole{Backend: "cheap"}
	if a, err := FromConfig(cfg); err != nil || a.Triage.Backend != Codex {
		t.Errorf("with a judge on a provider: %+v, %v", a.Triage, err)
	}
}

// The interpreter's settings are agents.interpreter's, on the reviewer's
// backend where that names none: a small model with no tools, which may be
// asked through a provider. Settings past its limits, and a provider there
// is none of, are refused by its key.
func TestInterpreterOfTheConfiguration(t *testing.T) {
	cfg := config.Default()
	a, err := FromConfig(cfg)
	if err != nil || a.Interpreter.Role != Interpreter || a.Interpreter.Backend != a.Reviewer.Backend || a.Interpreter.Backend != ClaudeCode || a.Interpreter.Model != "haiku" ||
		a.Interpreter.Tools != NoTools || a.Interpreter.Minutes != 2 || a.Interpreter.SchemaRetries != 1 || a.Interpreter.USD != 0 {
		t.Fatalf("the interpreter with no agents.interpreter: %+v, %v", a.Interpreter, err)
	}
	// A reviewer on another CLI: the interpreter follows it, on that CLI's
	// own model.
	cfg.Agents.Reviewer = config.AgentRole{Backend: Codex}
	if a, err := FromConfig(cfg); err != nil || a.Interpreter.Backend != Codex || a.Interpreter.Model != "" || a.Interpreter.Tools != NoTools {
		t.Errorf("the interpreter of a project on codex: %+v, %v", a.Interpreter, err)
	}
	// Its own settings are its own, and no other helper's.
	cfg.Agents.Interpreter = config.AgentRole{Backend: ClaudeCode, Model: "sonnet", Effort: "low", Minutes: 5, USD: 0.2}
	a, err = FromConfig(cfg)
	if err != nil || a.Interpreter != (Profile{Role: Interpreter, Backend: ClaudeCode, Model: "sonnet", Effort: "low", Tools: NoTools, Minutes: 5, USD: 0.2, SchemaRetries: 1}) {
		t.Errorf("the interpreter as agents.interpreter sets it: %+v, %v", a.Interpreter, err)
	}
	if a.Triage.Backend != Codex || a.Triage.Minutes != 2 || a.Judge.Backend != Codex {
		t.Errorf("the interpreter's settings changed another helper's: %+v, %+v", a.Triage, a.Judge)
	}
	cfg.Providers = map[string]config.Provider{"cheap": {API: config.ProviderOpenAI, BaseURL: "https://api.example.com/v1", KeyEnv: "CHEAP_KEY", Model: "gpt-small"}}
	cfg.Agents.Interpreter = config.AgentRole{Backend: "cheap"}
	if a, err := FromConfig(cfg); err != nil || a.Interpreter.Backend != "cheap" || a.Interpreter.Model != "" || a.Interpreter.Minutes != 2 {
		t.Errorf("the interpreter on a provider: %+v, %v", a.Interpreter, err)
	}
	cfg.Agents.Interpreter = config.AgentRole{Backend: "other"}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), `agents.interpreter: no provider "other"`) {
		t.Errorf("a provider there is none of: %v", err)
	}
	cfg.Agents.Interpreter = config.AgentRole{Minutes: 16}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), "agents.interpreter: the interpreter's time limit is 16 minutes: it must be 1 to 15") {
		t.Errorf("past its time: %v", err)
	}
	// It is the reviewer's backend that it follows, not the triage's.
	cfg.Agents.Interpreter = config.AgentRole{}
	cfg.Agents.Triage = config.AgentRole{Backend: "cheap"}
	if a, err := FromConfig(cfg); err != nil || a.Interpreter.Backend != Codex {
		t.Errorf("with a triage on a provider: %+v, %v", a.Interpreter, err)
	}
}
