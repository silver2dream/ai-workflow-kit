package config

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	root := t.TempDir()
	path := Path(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPath(t *testing.T) {
	if got, want := Path("proj"), layout.Config("proj"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

// A file that says nothing still gives a whole configuration: every default
// is decided here, and nowhere else.
func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, "# nothing\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := &Config{
		Git:        Git{ReleaseBranch: "main"},
		GitHub:     GitHub{Labels: DefaultLabels()},
		Rules:      Rules{Kit: []string{"git-workflow"}},
		Agents:     Agents{Builtin: []string{"pr-reviewer", "conflict-resolver"}},
		Review:     Review{ScoreThreshold: 7, MergeStrategy: "squash", JiTTest: JiTTest{TimeoutSeconds: 120, FailurePolicy: "warn", Model: "sonnet"}},
		Escalation: Escalation{MaxReviewAttempts: 3, RetryCount: 2, RetryDelaySeconds: 5},
		Timeouts:   Timeouts{GitSeconds: 120, GHSeconds: 60, CodexMinutes: 30, VerifyMinutes: 10, GHRetryCount: 3, GHRetryBaseDelay: 2},
		Worker:     Worker{Backend: "codex", ClaudeCode: ClaudeCode{Model: "sonnet", MaxTurns: 50}},
		Lessons:    Lessons{MaxActive: 30, InjectTopK: 3, InjectMaxChars: 800, Distiller: LessonsDistiller{Model: "sonnet", TimeoutSeconds: 60}},
		Engine:     Engine{MaxParallel: 1},
		Guardrails: Guardrails{HighRisk: HighRisk{DeleteThreshold: 20}, Injection: Injection{Classifier: "judge"},
			Moderation: Moderation{Action: "flag"}, PersonalData: PersonalData{Reader: DefaultPersonalReader}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("the configuration of an empty file =\n%+v\nwant\n%+v", cfg, want)
	}
	if !reflect.DeepEqual(Default(), want) {
		t.Errorf("Default() =\n%+v\nwant what an empty file gives", Default())
	}
	// Every anomaly rule is on, at its default.
	if rounds, spike, repeated := cfg.Engine.Anomalies.Thresholds(); rounds != 3 || spike != 3 || repeated != 3 {
		t.Errorf("default thresholds %d, %v, %d", rounds, spike, repeated)
	}
	// The names the workflow's labels have on GitHub when the file gives none.
	if labels, want := DefaultLabels(), (Labels{Task: "ai-task", InProgress: "in-progress", PRReady: "pr-ready", WorkerFailed: "worker-failed",
		NeedsHumanReview: "needs-human-review", ReviewFailed: "review-failed", MergeConflict: "merge-conflict", NeedsRebase: "needs-rebase", Completed: "completed"}); labels != want {
		t.Errorf("default labels = %+v, want %+v", labels, want)
	}

	// What is on unless the file turns it off, and what is off unless it turns it on.
	if !cfg.Review.SeverityCheckEnabled() || !cfg.Review.HumanFeedbackEnabled() || !cfg.Feedback.IsEnabled() || !cfg.Lessons.IsEnabled() || !cfg.Worker.Codex.IsFullAuto() {
		t.Error("a check that is on by default is off in an empty file")
	}
	if cfg.Review.JiTTest.IsEnabled() {
		t.Error("JiT tests are on in an empty file")
	}
	if got := cfg.BaseBranch(); got != "develop" {
		t.Errorf("BaseBranch of a file that names none = %q, want develop", got)
	}
}

// full names every key the configuration has, each with a value that is not
// its default.
const full = `
version: "1.2"
project: {name: demo, description: A demo, type: monorepo}
repos:
  - name: Backend
    path: backend/
    type: directory
    language: go
    package_manager: npm
    verify: {setup: make deps, build: go build ./..., test: go test ./...}
  - {name: frontend, path: frontend/, type: submodule, language: godot}
git: {integration_branch: trunk, release_branch: stable}
github:
  repo: someone/demo
  labels: {task: todo, in_progress: doing, pr_ready: ready, worker_failed: broke, needs_human_review: human, review_failed: rejected, merge_conflict: conflict, needs_rebase: rebase, completed: done}
rules: {kit: [git-workflow, extra], custom: [mine]}
agents:
  builtin: [pr-reviewer]
  custom:
    - {name: sec, description: Security, tools: Read, model: haiku, trigger: review_pr, condition: always}
  implementer: {backend: codex, model: gpt-5-codex, effort: medium, minutes: 50, usd: 3}
  reviewer: {backend: codex, model: gpt-5, effort: high, minutes: 30, usd: 2.5}
  resolver: {backend: claude-code, model: sonnet, effort: low, minutes: 15, usd: 1}
  tester: {backend: codex, model: gpt-5, effort: low, minutes: 12, usd: 0.5}
  judge: {backend: cheap, model: gpt-5-nano, effort: low, minutes: 3, usd: 0.05}
  triage: {backend: cheap, model: gpt-5-mini, effort: medium, minutes: 4, usd: 0.1}
  interpreter: {backend: cheap, model: gpt-5-micro, effort: high, minutes: 5, usd: 0.2}
review:
  score_threshold: 9
  merge_strategy: rebase
  multi_model: true
  secondary_reviewers: [{backend: codex, model: o3, focus_area: security}]
  jittest: {enabled: true, max_tests: 2, timeout_seconds: 30, failure_policy: block, model: haiku, max_redo: 2}
  severity_consistency: false
  human_feedback: false
escalation: {max_review_attempts: 5, retry_count: 4, retry_delay_seconds: 9}
timeouts: {git_seconds: 11, gh_seconds: 12, codex_minutes: 13, verify_minutes: 16, gh_retry_count: 14, gh_retry_base_delay: 15}
feedback: {enabled: false}
hooks:
  pre_dispatch: [{command: echo pre, timeout: 5s, on_failure: abort, env: {A: b}}]
  post_dispatch: [{command: echo post}]
  pre_review: [{command: echo pre-review}]
  post_review: [{command: echo post-review}]
  on_merge: [{command: echo merged}]
  on_failure: [{command: echo failed}]
worker:
  backend: claude-code
  codex: {full_auto: false}
  claude_code: {model: opus, effort: xhigh, max_turns: 80, dangerously_skip_permissions: true}
  knowledge_graph: "off"
lessons:
  enabled: false
  max_active: 7
  inject_top_k: 2
  inject_max_chars: 300
  distiller: {model: haiku, timeout_seconds: 20, provider: cheap}
providers:
  cheap: {api: openai, base_url: "https://api.example.com/v1", key_env: CHEAP_KEY, model: gpt-5-mini, usd_per_million: {input: 0.25, output: 2, cached: 0.025}}
engine: {max_parallel: 3, max_per_backend: {codex: 2, claude-code: 1}, budget: {run_usd: 20, run_minutes: 180, lane_usd: 2.5, lane_minutes: 45}, anomalies: {rounds: 5, spike: 2.5, repeated: 0}, triage: {max: 2}}
guardrails:
  high_risk: {paths: ["billing/**", "internal/payments/*.go"], delete_threshold: 8}
  egress: {sources: [packages.example.com], module_hosts: [git.example.com, go.example.org]}
  injection: {classifier: off, threshold: 0.65}
  moderation:
    paths: ["data/text/**", "web/locales/*.json"]
    action: block
    policy: |
      A game for ages twelve and up.
      No real brands.
  personal_data: {reader: judge}
isolation: container
`

// What the file says is what the configuration holds: no default writes over
// a value that is there.
func TestLoad_WhatTheFileSays(t *testing.T) {
	cfg, err := Load(writeConfig(t, full))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	no, yes, two := false, true, 2
	five, twoAndAHalf, zero := 5, 2.5, 0
	stopAt := 0.65
	want := &Config{
		Version: "1.2",
		Project: Project{Name: "demo", Description: "A demo", Type: "monorepo"},
		Repos: []Repo{
			{Name: "Backend", Path: "backend/", Type: "directory", Language: "go", PackageManager: "npm",
				Verify: Verify{Setup: "make deps", Build: "go build ./...", Test: "go test ./..."}},
			{Name: "frontend", Path: "frontend/", Type: "submodule", Language: "godot"},
		},
		Git: Git{IntegrationBranch: "trunk", ReleaseBranch: "stable"},
		GitHub: GitHub{Repo: "someone/demo", Labels: Labels{Task: "todo", InProgress: "doing", PRReady: "ready", WorkerFailed: "broke",
			NeedsHumanReview: "human", ReviewFailed: "rejected", MergeConflict: "conflict", NeedsRebase: "rebase", Completed: "done"}},
		Rules: Rules{Kit: []string{"git-workflow", "extra"}, Custom: []string{"mine"}},
		Agents: Agents{Builtin: []string{"pr-reviewer"}, Custom: []CustomAgent{{Name: "sec", Description: "Security", Tools: "Read", Model: "haiku", Trigger: "review_pr", Condition: "always"}},
			Implementer: AgentRole{Backend: "codex", Model: "gpt-5-codex", Effort: "medium", Minutes: 50, USD: 3},
			Reviewer:    AgentRole{Backend: "codex", Model: "gpt-5", Effort: "high", Minutes: 30, USD: 2.5},
			Resolver:    AgentRole{Backend: "claude-code", Model: "sonnet", Effort: "low", Minutes: 15, USD: 1},
			Tester:      AgentRole{Backend: "codex", Model: "gpt-5", Effort: "low", Minutes: 12, USD: 0.5},
			Judge:       AgentRole{Backend: "cheap", Model: "gpt-5-nano", Effort: "low", Minutes: 3, USD: 0.05},
			Triage:      AgentRole{Backend: "cheap", Model: "gpt-5-mini", Effort: "medium", Minutes: 4, USD: 0.1},
			Interpreter: AgentRole{Backend: "cheap", Model: "gpt-5-micro", Effort: "high", Minutes: 5, USD: 0.2}},
		Review: Review{ScoreThreshold: 9, MergeStrategy: "rebase", MultiModel: true,
			SecondaryReviewers:  []SecondaryReviewer{{Backend: "codex", Model: "o3", FocusArea: "security"}},
			JiTTest:             JiTTest{Enabled: &yes, MaxTests: 2, TimeoutSeconds: 30, FailurePolicy: "block", Model: "haiku", MaxRedo: &two},
			SeverityConsistency: &no, HumanFeedback: &no},
		Escalation: Escalation{MaxReviewAttempts: 5, RetryCount: 4, RetryDelaySeconds: 9},
		Timeouts:   Timeouts{GitSeconds: 11, GHSeconds: 12, CodexMinutes: 13, VerifyMinutes: 16, GHRetryCount: 14, GHRetryBaseDelay: 15},
		Feedback:   Feedback{Enabled: &no},
		Hooks: Hooks{
			PreDispatch:  []Hook{{Command: "echo pre", Timeout: "5s", OnFailure: "abort", Env: map[string]string{"A": "b"}}},
			PostDispatch: []Hook{{Command: "echo post"}}, PreReview: []Hook{{Command: "echo pre-review"}}, PostReview: []Hook{{Command: "echo post-review"}},
			OnMerge: []Hook{{Command: "echo merged"}}, OnFailure: []Hook{{Command: "echo failed"}},
		},
		Worker: Worker{Backend: "claude-code", Codex: Codex{FullAuto: &no},
			ClaudeCode: ClaudeCode{Model: "opus", Effort: "xhigh", MaxTurns: 80, DangerouslySkipPermissions: true}, KnowledgeGraph: "off"},
		Lessons: Lessons{Enabled: &no, MaxActive: 7, InjectTopK: 2, InjectMaxChars: 300, Distiller: LessonsDistiller{Model: "haiku", TimeoutSeconds: 20, Provider: "cheap"}},
		Providers: map[string]Provider{"cheap": {API: "openai", BaseURL: "https://api.example.com/v1", KeyEnv: "CHEAP_KEY", Model: "gpt-5-mini",
			USDPerMillion: &ProviderPrices{Input: 0.25, Output: 2, Cached: 0.025}}},
		Engine: Engine{MaxParallel: 3, MaxPerBackend: map[string]int{"codex": 2, "claude-code": 1}, Budget: Budget{RunUSD: 20, RunMinutes: 180, LaneUSD: 2.5, LaneMinutes: 45},
			Anomalies: Anomalies{Rounds: &five, Spike: &twoAndAHalf, Repeated: &zero},
			Triage:    Triage{Max: &two}},
		Guardrails: Guardrails{HighRisk: HighRisk{Paths: []string{"billing/**", "internal/payments/*.go"}, DeleteThreshold: 8},
			Egress:       Egress{Sources: []string{"packages.example.com"}, ModuleHosts: []string{"git.example.com", "go.example.org"}},
			Injection:    Injection{Classifier: "off", Threshold: &stopAt},
			Moderation:   Moderation{Paths: []string{"data/text/**", "web/locales/*.json"}, Action: "block", Policy: "A game for ages twelve and up.\nNo real brands.\n"},
			PersonalData: PersonalData{Reader: "judge"}},
		Isolation: "container",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("the configuration =\n%+v\nwant\n%+v", cfg, want)
	}
	// The written tests are sent back to the tester once, unless the file
	// says how often; never a negative number of times.
	none, minus := 0, -3
	for want, redo := range map[int]*int{1: nil, 0: &none, 2: &two} {
		if got := (&JiTTest{MaxRedo: redo}).Redos(); got != want {
			t.Errorf("max_redo %v: %d redos, want %d", redo, got, want)
		}
	}
	if got := (&JiTTest{MaxRedo: &minus}).Redos(); got != 0 {
		t.Errorf("a negative max_redo: %d redos", got)
	}
	// In containers, unless the file says host: a file that says nothing
	// has them (3.3e).
	for isolation, in := range map[string]bool{"container": true, "host": false, "": true} {
		if got := (&Config{Isolation: isolation}).InContainers(); got != in {
			t.Errorf("isolation %q: in containers %v, want %v", isolation, got, in)
		}
	}
	// 0 turns a rule off: it is not the default.
	if rounds, spike, repeated := cfg.Engine.Anomalies.Thresholds(); rounds != 5 || spike != 2.5 || repeated != 0 {
		t.Errorf("thresholds %d, %v, %d", rounds, spike, repeated)
	}

	if cfg.Review.SeverityCheckEnabled() || cfg.Review.HumanFeedbackEnabled() || cfg.Feedback.IsEnabled() || cfg.Lessons.IsEnabled() || cfg.Worker.Codex.IsFullAuto() {
		t.Error("something the file turns off is on")
	}
	if !cfg.Review.JiTTest.IsEnabled() {
		t.Error("JiT tests the file turns on are off")
	}
	if got := cfg.BaseBranch(); got != "trunk" {
		t.Errorf("BaseBranch = %q, want the integration branch", got)
	}
	for event, want := range map[string]string{"pre_dispatch": "echo pre", "post_dispatch": "echo post", "pre_review": "echo pre-review",
		"post_review": "echo post-review", "on_merge": "echo merged", "on_failure": "echo failed"} {
		if hooks := cfg.Hooks.GetHooks(event); len(hooks) != 1 || hooks[0].Command != want {
			t.Errorf("hooks of %s = %+v, want %q", event, hooks, want)
		}
	}
	if hooks := cfg.Hooks.GetHooks("on_holiday"); hooks != nil {
		t.Errorf("an event that does not exist has hooks: %+v", hooks)
	}
}

// Numbers that make no sense get the default; retries are the exception,
// where a negative number is how a file asks for none.
func TestLoad_NumbersOutOfRange(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
review: {score_threshold: -1, jittest: {max_tests: 0, timeout_seconds: -5}}
escalation: {max_review_attempts: -2, retry_count: -1, retry_delay_seconds: -3}
timeouts: {git_seconds: -1, gh_seconds: 0, codex_minutes: -9, verify_minutes: -2, gh_retry_count: -1, gh_retry_base_delay: 0}
worker: {claude_code: {max_turns: -4}}
lessons: {max_active: -1, inject_top_k: -1, inject_max_chars: -1, distiller: {timeout_seconds: -1}}
engine: {max_parallel: -3}
guardrails: {high_risk: {delete_threshold: -1}}
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Escalation.RetryCount != 0 {
		t.Errorf("a negative retry_count gives %d retries, want none", cfg.Escalation.RetryCount)
	}
	cfg.Escalation.RetryCount = Default().Escalation.RetryCount
	if !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("numbers out of range did not get their defaults:\n%+v", cfg)
	}

	for retries, want := range map[string]int{"0": 2, "1": 1, "6": 6} {
		cfg, err := Load(writeConfig(t, "escalation: {retry_count: "+retries+"}\n"))
		if err != nil || cfg.Escalation.RetryCount != want {
			t.Errorf("retry_count %s gives %d (err %v), want %d", retries, cfg.Escalation.RetryCount, err, want)
		}
	}
}

// The label that was called review_fail in version 1.0 of the file is still
// read, unless the file names review_failed too.
func TestLoad_TheOldNameOfALabel(t *testing.T) {
	cfg, err := Load(writeConfig(t, "github: {labels: {review_fail: old-name}}\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GitHub.Labels.ReviewFailed != "old-name" || cfg.GitHub.Labels.ReviewFail != "" {
		t.Errorf("labels = %+v, want the old key read into review_failed and cleared", cfg.GitHub.Labels)
	}
	cfg, err = Load(writeConfig(t, "github: {labels: {review_fail: old-name, review_failed: new-name}}\n"))
	if err != nil || cfg.GitHub.Labels.ReviewFailed != "new-name" || cfg.GitHub.Labels.ReviewFail != "" {
		t.Errorf("labels = %+v (err %v), want review_failed to win", cfg.GitHub.Labels, err)
	}
}

// The old name of the label is worth one warning to a command, however often
// the command reads the configuration. A file where the old name decides
// nothing is not warned about.
func TestLoad_WarnsOnceAboutTheOldNameOfALabel(t *testing.T) {
	stderrOf := func(contents ...string) string {
		t.Helper()
		warnReviewFail = sync.Once{} // what an earlier test printed does not count
		file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		orig := os.Stderr
		os.Stderr = file
		defer func() { os.Stderr = orig }()
		for _, content := range contents {
			if _, err := Load(writeConfig(t, content)); err != nil {
				t.Fatalf("Load: %v", err)
			}
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		written, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(written)
	}

	const old = "github: {labels: {review_fail: old-name}}\n"
	out := stderrOf(old, old, old)
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "'review_fail'") || !strings.Contains(out, "awkit upgrade") {
		t.Errorf("three reads of a file with the old name should warn once, and say what to do: %q", out)
	}
	if out := stderrOf("github: {labels: {review_failed: new-name}}\n", "# nothing\n"); out != "" {
		t.Errorf("a file without the old name is warned about: %q", out)
	}
	if out := stderrOf("github: {labels: {review_fail: old-name, review_failed: new-name}}\n"); out != "" {
		t.Errorf("the old name is warned about where the new one decides: %q", out)
	}
}

// A project without a configuration is told apart from one whose
// configuration is broken; a broken one is never half used.
func TestLoad_FilesThatCannotBeUsed(t *testing.T) {
	_, err := Load(t.TempDir())
	if err == nil || !os.IsNotExist(err) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a project without a configuration: err = %v, want one that says the file is not there", err)
	}
	var parse *ParseError
	if errors.As(err, &parse) {
		t.Errorf("a file that is not there is reported as one that is not valid: %v", err)
	}

	for name, content := range map[string]string{
		"not YAML":                  "project: [unclosed\n",
		"a number where a word is":  "repos: 3\n",
		"a word where a number is":  "timeouts: {gh_seconds: soon}\n",
		"a list where a section is": "review: [squash]\n",
	} {
		root := writeConfig(t, content)
		cfg, err := Load(root)
		if err == nil || cfg != nil {
			t.Errorf("%s: read as %+v, err %v; want an error and no configuration", name, cfg, err)
			continue
		}
		if !errors.As(err, &parse) || os.IsNotExist(err) {
			t.Errorf("%s: err = %v (%T), want a *ParseError", name, err, err)
			continue
		}
		if !strings.Contains(err.Error(), File+" is not valid: ") || strings.Contains(err.Error(), "yaml: ") {
			t.Errorf("%s: the error should name the file and say it is not valid: %v", name, err)
		}
		if parse.Unwrap() == nil {
			t.Errorf("%s: the error does not carry what the parser said", name)
		}
	}
}

// How pull requests are merged: what the file says when that is a way AWK
// knows, squash otherwise.
func TestReview_Strategy(t *testing.T) {
	for configured, want := range map[string]string{"": "squash", "squash": "squash", "merge": "merge", "rebase": "rebase", "fast-forward": "squash", "Merge": "squash"} {
		review := Review{MergeStrategy: configured}
		if got := review.Strategy(); got != want {
			t.Errorf("Strategy of %q = %q, want %q", configured, got, want)
		}
	}
}

// A ticket's repo is found whatever its case; the root of the repository is
// always one, whether the file names it or not.
func TestRepos(t *testing.T) {
	cfg := &Config{Repos: []Repo{
		{Name: "Backend", Verify: Verify{Build: "make", Test: "make test"}},
		{Name: "frontend", Verify: Verify{Test: "dotnet test"}},
		{Name: "docs"},
		{Name: ""},
		{Name: "ROOT"},
	}}
	if got := cfg.FindRepo("backend"); got == nil || got.Name != "Backend" {
		t.Errorf("FindRepo(backend) = %+v, want the repo named Backend", got)
	}
	if got := cfg.FindRepo("FRONTEND"); got == nil || got.Name != "frontend" {
		t.Errorf("FindRepo(FRONTEND) = %+v", got)
	}
	if got := cfg.FindRepo("web"); got != nil {
		t.Errorf("FindRepo(web) = %+v, want none", got)
	}
	// The whole name, not the start of one.
	for _, name := range []string{"back", "front", "doc", "backends"} {
		if got := cfg.FindRepo(name); got != nil {
			t.Errorf("FindRepo(%s) = %+v, want none", name, got)
		}
	}
	// What is returned is the repo of the configuration, not a copy.
	cfg.FindRepo("docs").Language = "markdown"
	if cfg.Repos[2].Language != "markdown" {
		t.Error("FindRepo returns a copy")
	}

	if got, want := cfg.TicketRepos(), []string{"root", "Backend", "frontend", "docs"}; !reflect.DeepEqual(got, want) {
		t.Errorf("TicketRepos = %v, want %v", got, want)
	}
	for name, want := range map[string]bool{"root": true, "Root": true, "backend": true, "FRONTEND": true, "web": false, "": false} {
		if got := cfg.HasTicketRepo(name); got != want {
			t.Errorf("HasTicketRepo(%q) = %v, want %v", name, got, want)
		}
	}
	if got := (&Config{}).TicketRepos(); !reflect.DeepEqual(got, []string{"root"}) {
		t.Errorf("TicketRepos of a file without repos = %v, want the root alone", got)
	}

	// A name the file writes twice is one repo, the first.
	twice := &Config{Repos: []Repo{{Name: "backend", Language: "go"}, {Name: "Backend", Language: "rust"}, {Name: "Root"}, {Name: "root"}}}
	if got, want := twice.TicketRepos(), []string{"root", "backend"}; !reflect.DeepEqual(got, want) {
		t.Errorf("TicketRepos = %v, want %v", got, want)
	}
	if got := twice.FindRepo("BACKEND"); got == nil || got.Language != "go" {
		t.Errorf("FindRepo(BACKEND) = %+v, want the first repo of that name", got)
	}

	for repo, want := range map[string][]string{"Backend": {"make", "make test"}, "backend": {"make", "make test"}, "frontend": {"dotnet test"}, "docs": nil, "web": nil} {
		if got := cfg.GetVerifyCommands(repo); !reflect.DeepEqual(got, want) {
			t.Errorf("GetVerifyCommands(%s) = %v, want %v", repo, got, want)
		}
	}
}

func valid() *Config {
	return &Config{
		Project: Project{Name: "demo", Type: "monorepo"},
		Git:     Git{IntegrationBranch: "develop"},
		Repos:   []Repo{{Name: "backend", Path: "backend/", Type: "directory"}, {Name: "root", Path: "./"}},
		Agents: Agents{Builtin: []string{"pr-reviewer"}, Custom: []CustomAgent{
			{Name: "sec-check", Description: "Security", Model: "opus", Trigger: "review_pr"},
			{Name: "perf", Description: "Performance"},
		}},
	}
}

func TestValidate(t *testing.T) {
	if errs := valid().Validate(); len(errs) != 0 {
		t.Fatalf("a valid configuration has problems: %v", errs)
	}
	tests := []struct {
		name   string
		change func(c *Config)
		want   string
	}{
		{"no project name", func(c *Config) { c.Project.Name = "" }, "project.name: required field is missing"},
		{"no project type", func(c *Config) { c.Project.Type = "" }, "project.type: required field is missing (expected: monorepo or single-repo)"},
		{"a project type that is none", func(c *Config) { c.Project.Type = "multi" }, "project.type: invalid value: multi (expected: monorepo or single-repo)"},
		{"no integration branch", func(c *Config) { c.Git.IntegrationBranch = "" }, "git.integration_branch: required field is missing"},
		{"a repo without a name", func(c *Config) { c.Repos[1].Name = "" }, "repos[1].name: required field is missing"},
		{"a repo without a path", func(c *Config) { c.Repos[0].Path = "" }, "repos[0].path: required field is missing"},
		{"a repo type that is none", func(c *Config) { c.Repos[0].Type = "folder" }, "repos[0].type: invalid value: folder (expected: root, directory, or submodule)"},
		{"an agent without a name", func(c *Config) { c.Agents.Custom[0].Name = "" }, "agents.custom[0].name: required field is missing"},
		{"an agent name that is no name", func(c *Config) { c.Agents.Custom[1].Name = "Perf Check" },
			"agents.custom[1].name: invalid name: Perf Check (expected: lowercase letters, digits, hyphens (must start with letter))"},
		{"an agent named like a built-in one", func(c *Config) { c.Agents.Custom[0].Name = "pr-reviewer" }, "agents.custom[0].name: name 'pr-reviewer' collides with built-in agent"},
		{"two agents of one name", func(c *Config) { c.Agents.Custom[1].Name = "sec-check" }, "agents.custom[1].name: duplicate agent name: sec-check"},
		{"an agent without a description", func(c *Config) { c.Agents.Custom[1].Description = "" }, "agents.custom[1].description: required field is missing"},
		{"an agent with a model that is none", func(c *Config) { c.Agents.Custom[0].Model = "gpt" }, "agents.custom[0].model: invalid model: gpt (expected: haiku, sonnet, or opus)"},
		{"an agent with a trigger that is none", func(c *Config) { c.Agents.Custom[0].Trigger = "generate_tasks" },
			"agents.custom[0].trigger: invalid trigger: generate_tasks (expected: review_pr, check_result, or dispatch_worker)"},
		{"a label under another name", func(c *Config) { c.GitHub.Labels.Task = "todo" },
			`github.labels.task: the label cannot be renamed ("todo"): the workflow writes it under its own name. Remove the key (expected: ai-task)`},
		{"a Worker effort that is no level", func(c *Config) { c.Worker.ClaudeCode.Effort = "hgih" },
			"worker.claude_code.effort: invalid effort: hgih (expected: low, medium, high, xhigh or max, or no value for the claude CLI's own default)"},
		{"a Worker effort in capitals", func(c *Config) { c.Worker.ClaudeCode.Effort = "High" },
			"worker.claude_code.effort: invalid effort: High (expected: low, medium, high, xhigh or max, or no value for the claude CLI's own default)"},
		{"a limit for a backend the engine has none of", func(c *Config) { c.Engine.MaxPerBackend = map[string]int{"codex": 1, "gemini": 2} },
			"engine.max_per_backend.gemini: unknown backend: gemini (expected: claude-code, codex, agy)"},
		{"a budget below 0", func(c *Config) { c.Engine.Budget.LaneMinutes = -5 },
			"engine.budget.lane_minutes: invalid value: -5 (expected: 0 (no bound) or more)"},
		{"an anomaly rule below 0", func(c *Config) { spike := -1.5; c.Engine.Anomalies.Spike = &spike },
			"engine.anomalies.spike: invalid value: -1.5 (expected: 0 (off) or more)"},
		{"a spike below the usual", func(c *Config) { spike := 0.5; c.Engine.Anomalies.Spike = &spike },
			"engine.anomalies.spike: invalid value: 0.5 (expected: 0 (off), or 1 or more)"},
		{"a policy of the written tests that is none", func(c *Config) { c.Review.JiTTest.FailurePolicy = "Block" },
			"review.jittest.failure_policy: invalid value: Block (expected: warn or block)"},
		{"written tests sent back less than never", func(c *Config) { n := -1; c.Review.JiTTest.MaxRedo = &n },
			"review.jittest.max_redo: invalid value: -1 (expected: 0 (never sent back) to 5)"},
		{"written tests sent back too often", func(c *Config) { n := 6; c.Review.JiTTest.MaxRedo = &n },
			"review.jittest.max_redo: invalid value: 6 (expected: 0 (never sent back) to 5)"},
		{"an isolation awkit has none of", func(c *Config) { c.Isolation = "vm" },
			"isolation: invalid value: vm (expected: container or host)"},
		{"an isolation in capitals", func(c *Config) { c.Isolation = "Container" },
			"isolation: invalid value: Container (expected: container or host)"},
		{"a backend's limit in capitals", func(c *Config) { c.Engine.MaxPerBackend = map[string]int{"Codex": 1} },
			"engine.max_per_backend.Codex: unknown backend: Codex (expected: claude-code, codex, agy)"},
		{"a backend that may run nothing", func(c *Config) { c.Engine.MaxPerBackend = map[string]int{"claude-code": 0} },
			"engine.max_per_backend.claude-code: invalid limit: 0: a backend that may run no step never runs its roles (expected: 1 or more)"},
		{"a backend that may run less than nothing", func(c *Config) { c.Engine.MaxPerBackend = map[string]int{"codex": -2} },
			"engine.max_per_backend.codex: invalid limit: -2: a backend that may run no step never runs its roles (expected: 1 or more)"},
		{"a high-risk path written another way", func(c *Config) { c.Guardrails.HighRisk.Paths = []string{"billing/**", "/etc/passwd"} },
			"guardrails.high_risk.paths[1]: the path \"/etc/passwd\" starts with /: write it from the project's root, without the / (expected: a path from the project's root, with *, ? and ** only)"},
		{"a package source written as an address", func(c *Config) {
			c.Guardrails.Egress.Sources = []string{"packages.example.com", "https://packages.example.com/simple"}
		}, "guardrails.egress.sources[1]: not a host name: \"https://packages.example.com/simple\" (expected: the name of a host, such as packages.example.com (no https://, no port, no path, no *))"},
		{"a module host with a pattern", func(c *Config) { c.Guardrails.Egress.ModuleHosts = []string{"*.example.com"} },
			"guardrails.egress.module_hosts[0]: not a host name: \"*.example.com\" (expected: the name of a host, such as packages.example.com (no https://, no port, no path, no *))"},
		{"a module host with a port", func(c *Config) { c.Guardrails.Egress.ModuleHosts = []string{"git.example.com:8443"} },
			"guardrails.egress.module_hosts[0]: not a host name: \"git.example.com:8443\" (expected: the name of a host, such as packages.example.com (no https://, no port, no path, no *))"},
		{"a package source that is nothing", func(c *Config) { c.Guardrails.Egress.Sources = []string{""} },
			"guardrails.egress.sources[0]: not a host name: \"\" (expected: the name of a host, such as packages.example.com (no https://, no port, no path, no *))"},
		{"a classifier that is none", func(c *Config) { c.Guardrails.Injection.Classifier = "prompt-guard" },
			"guardrails.injection.classifier: invalid value: prompt-guard (expected: judge, off)"},
		// The providers (design.md §5.5, 5.1).
		{"a provider's name in capitals", func(c *Config) { c.Providers = map[string]Provider{"OpenAI": goodProvider()} },
			"providers.OpenAI: not a provider's name: \"OpenAI\" (expected: lowercase letters, digits and dashes, starting with a letter, at most 32)"},
		{"a provider named as a CLI", func(c *Config) { c.Providers = map[string]Provider{"codex": goodProvider()} },
			"providers.codex: codex is the name of an agent CLI (expected: a name of the project's own, such as openai)"},
		{"a provider named claude", func(c *Config) { c.Providers = map[string]Provider{"claude": goodProvider()} },
			"providers.claude: claude is the name of an agent CLI (expected: a name of the project's own, such as openai)"},
		{"an API awkit does not speak", func(c *Config) { p := goodProvider(); p.API = "anthropic"; c.Providers = map[string]Provider{"x": p} },
			"providers.x.api: invalid value: \"anthropic\" (expected: openai)"},
		{"a provider with no address", func(c *Config) { p := goodProvider(); p.BaseURL = ""; c.Providers = map[string]Provider{"x": p} },
			"providers.x.base_url: no address (expected: an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1))"},
		{"a provider sent its key in the clear", func(c *Config) {
			p := goodProvider()
			p.BaseURL = "http://api.example.com/v1"
			c.Providers = map[string]Provider{"x": p}
		},
			"providers.x.base_url: http://api.example.com/v1 is sent the key in the clear: only an address on this computer may be http:// (expected: an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1))"},
		{"a provider's address with a query", func(c *Config) {
			p := goodProvider()
			p.BaseURL = "https://api.example.com/v1?key=x"
			c.Providers = map[string]Provider{"x": p}
		},
			"providers.x.base_url: an address with a user, a query or a fragment: \"https://api.example.com/v1?key=x\" (expected: an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1))"},
		{"a provider's address of another scheme", func(c *Config) {
			p := goodProvider()
			p.BaseURL = "ftp://api.example.com"
			c.Providers = map[string]Provider{"x": p}
		},
			"providers.x.base_url: not an http(s) address: \"ftp://api.example.com\" (expected: an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1))"},
		{"a provider's address that is none", func(c *Config) {
			p := goodProvider()
			p.BaseURL = "api.example.com"
			c.Providers = map[string]Provider{"x": p}
		},
			"providers.x.base_url: not an address: \"api.example.com\" (expected: an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1))"},
		{"a provider's key written in place of its variable", func(c *Config) {
			p := goodProvider()
			p.KeyEnv = "sk-abc123"
			c.Providers = map[string]Provider{"x": p}
		},
			"providers.x.key_env: not the name of an environment variable: \"sk-abc123\" (expected: the name of the environment variable that holds the key, such as OPENAI_API_KEY (the key itself is never written here))"},
		{"a provider's price below 0", func(c *Config) {
			p := goodProvider()
			p.USDPerMillion = &ProviderPrices{Input: 1, Output: -2}
			c.Providers = map[string]Provider{"x": p}
		}, "providers.x.usd_per_million: a price below 0 (expected: dollars a million tokens, 0 or more)"},
		{"a provider's cache price below 0", func(c *Config) {
			p := goodProvider()
			p.USDPerMillion = &ProviderPrices{Input: 1, Output: 2, Cached: -0.1}
			c.Providers = map[string]Provider{"x": p}
		}, "providers.x.usd_per_million: a price below 0 (expected: dollars a million tokens, 0 or more)"},
		{"a provider's input price below 0", func(c *Config) {
			p := goodProvider()
			p.USDPerMillion = &ProviderPrices{Input: -1, Output: 2}
			c.Providers = map[string]Provider{"x": p}
		}, "providers.x.usd_per_million: a price below 0 (expected: dollars a million tokens, 0 or more)"},
		{"a judge on a provider there is none of", func(c *Config) { c.Agents.Judge.Backend = "cheap" },
			"agents.judge.backend: invalid value: cheap (expected: claude-code, codex, agy, or the name of one of providers)"},
		{"a distiller on a provider there is none of", func(c *Config) { c.Lessons.Distiller.Provider = "cheap" },
			"lessons.distiller.provider: invalid value: cheap (expected: claude (the Claude CLI), agy (the agy CLI), or the name of one of providers)"},
		{"a triage on a provider there is none of", func(c *Config) { c.Agents.Triage.Backend = "cheap" },
			"agents.triage.backend: invalid value: cheap (expected: claude-code, codex, agy, or the name of one of providers)"},
		{"a triage on a provider with no model", func(c *Config) {
			p := goodProvider()
			p.Model = " "
			c.Providers = map[string]Provider{"cheap": p}
			c.Agents.Triage = AgentRole{Backend: "cheap"}
		}, "agents.triage.model: no model: the provider cheap names none either (expected: a model of cheap here, or providers.cheap.model)"},
		{"an interpreter on a provider there is none of", func(c *Config) { c.Agents.Interpreter.Backend = "cheap" },
			"agents.interpreter.backend: invalid value: cheap (expected: claude-code, codex, agy, or the name of one of providers)"},
		{"an interpreter on a provider with no model", func(c *Config) {
			p := goodProvider()
			p.Model = " "
			c.Providers = map[string]Provider{"cheap": p}
			c.Agents.Interpreter = AgentRole{Backend: "cheap"}
		}, "agents.interpreter.model: no model: the provider cheap names none either (expected: a model of cheap here, or providers.cheap.model)"},
		{"triages below none", func(c *Config) { n := -1; c.Engine.Triage.Max = &n },
			"engine.triage.max: invalid value: -1 (expected: 0 (no triage: a step's error waits for you) to 10)"},
		{"more triages than a ticket may have", func(c *Config) { n := 11; c.Engine.Triage.Max = &n },
			"engine.triage.max: invalid value: 11 (expected: 0 (no triage: a step's error waits for you) to 10)"},
		{"a judge on a provider with no model", func(c *Config) {
			p := goodProvider()
			p.Model = " "
			c.Providers = map[string]Provider{"cheap": p}
			c.Agents.Judge = AgentRole{Backend: "cheap", Model: " "}
		}, "agents.judge.model: no model: the provider cheap names none either (expected: a model of cheap here, or providers.cheap.model)"},
		{"a distiller on a provider with no model", func(c *Config) {
			p := goodProvider()
			p.Model = ""
			c.Providers = map[string]Provider{"cheap": p}
			c.Lessons.Distiller.Provider, c.Lessons.Distiller.Model = "cheap", ""
		}, "lessons.distiller.model: no model: the provider cheap names none either (expected: a model of cheap here, or providers.cheap.model)"},
		// Qwen3Guard (4.2) and Prompt Guard 2 (after 4.4) were classifiers
		// until they were measured: a project that names one is told why.
		{"a classifier that was removed", func(c *Config) { c.Guardrails.Injection.Classifier = "qwen3guard-0.6b" },
			"guardrails.injection.classifier: qwen3guard-0.6b was taken out of awkit: it was measured, and stopped none of awkit's attempts at its threshold (expected: judge, off)"},
		{"another classifier that was removed", func(c *Config) { c.Guardrails.Injection.Classifier = "prompt-guard-2-86m" },
			"guardrails.injection.classifier: prompt-guard-2-86m was taken out of awkit: it was measured, and stopped 3% of awkit's attempts and none of InjecAgent's (expected: judge, off)"},
		{"a threshold of nothing", func(c *Config) { c.Guardrails.Injection.Threshold = score(0) },
			"guardrails.injection.threshold: invalid value: 0 (expected: a score above 0 and at most 1 (0.8 when it is left out))"},
		{"a threshold under nothing", func(c *Config) { c.Guardrails.Injection.Threshold = score(-0.5) },
			"guardrails.injection.threshold: invalid value: -0.5 (expected: a score above 0 and at most 1 (0.8 when it is left out))"},
		{"a threshold no score reaches", func(c *Config) { c.Guardrails.Injection.Threshold = score(1.01) },
			"guardrails.injection.threshold: invalid value: 1.01 (expected: a score above 0 and at most 1 (0.8 when it is left out))"},
		{"a threshold that is no number", func(c *Config) { c.Guardrails.Injection.Threshold = score(math.NaN()) },
			"guardrails.injection.threshold: invalid value: NaN (expected: a score above 0 and at most 1 (0.8 when it is left out))"},
		{"a moderated path written another way", func(c *Config) { c.Guardrails.Moderation.Paths = []string{"data/text/**", "../elsewhere/*.csv"} },
			"guardrails.moderation.paths[1]: the path \"../elsewhere/*.csv\" has .. in it: write it from the project's root, without . or .. (expected: a path from the project's root, with *, ? and ** only)"},
		{"an action that is none", func(c *Config) { c.Guardrails.Moderation.Action = "hold" },
			"guardrails.moderation.action: invalid value: hold (expected: flag or block)"},
		{"a policy too long to give with every text", func(c *Config) { c.Guardrails.Moderation.Policy = strings.Repeat("字", MaxModerationPolicy+1) },
			"guardrails.moderation.policy: it is 4001 characters long (expected: at most 4000 characters: it is given to the moderator with every text it reads)"},
		{"a reader that is none", func(c *Config) { c.Guardrails.PersonalData.Reader = "on" },
			"guardrails.personal_data.reader: invalid value: on (expected: judge or off)"},
	}
	for _, tt := range tests {
		cfg := valid()
		tt.change(cfg)
		errs := cfg.Validate()
		if len(errs) != 1 || errs[0].Error() != tt.want {
			t.Errorf("%s: problems = %v, want exactly %q", tt.name, errs, tt.want)
		}
	}
	// Every action and every reader, and none named; a policy as long as it
	// may be, counted in characters.
	for _, action := range append([]string{""}, ModerationActions...) {
		for _, reader := range append([]string{""}, PersonalReaders...) {
			cfg := valid()
			cfg.Guardrails.Moderation = Moderation{Paths: []string{"data/**"}, Action: action, Policy: strings.Repeat("字", MaxModerationPolicy)}
			cfg.Guardrails.PersonalData.Reader = reader
			if errs := cfg.Validate(); len(errs) != 0 {
				t.Errorf("the action %q and the reader %q: problems = %v", action, reader, errs)
			}
		}
	}
	if strings.Join(ModerationActions, ",") != "flag,block" || strings.Join(PersonalReaders, ",") != "judge,off" {
		t.Errorf("the actions %v, the readers %v", ModerationActions, PersonalReaders)
	}
	// Every classifier, and none named; a threshold from just above nothing
	// to 1, and none named.
	for _, name := range append([]string{""}, Classifiers...) {
		for _, at := range []*float64{nil, score(0.01), score(0.8), score(1)} {
			cfg := valid()
			cfg.Guardrails.Injection = Injection{Classifier: name, Threshold: at}
			if errs := cfg.Validate(); len(errs) != 0 {
				t.Errorf("the classifier %q at %v: problems = %v", name, at, errs)
			}
		}
	}
	if strings.Join(Classifiers, ",") != "judge,off" {
		t.Errorf("the classifiers: %v", Classifiers)
	}
	if at := (Injection{}).BlockAt(); at != 0.8 || DefaultInjectionThreshold != 0.8 {
		t.Errorf("a threshold that is not named is %v", at)
	}
	if at := (Injection{Threshold: score(0.3)}).BlockAt(); at != 0.3 {
		t.Errorf("a threshold of 0.3 is %v", at)
	}
	// Every level the claude CLI takes, and none at all, passes.
	for _, effort := range []string{"", "low", "medium", "high", "xhigh", "max"} {
		cfg := valid()
		cfg.Worker.ClaudeCode.Effort = effort
		if errs := cfg.Validate(); len(errs) != 0 {
			t.Errorf("worker effort %q: problems = %v", effort, errs)
		}
	}

	// The names of the labels are fixed: dispatch, the result check and the
	// review write the default names whatever the file says, so a file that
	// renames one is refused before a run. Every label is held to this; the
	// default names themselves, written out as the presets used to, pass.
	renamed := valid()
	renamed.GitHub.Labels = Labels{Task: "a", InProgress: "b", PRReady: "c", WorkerFailed: "d", NeedsHumanReview: "e",
		ReviewFailed: "f", MergeConflict: "g", NeedsRebase: "h", Completed: "i"}
	var labels []string
	for _, err := range renamed.Validate() {
		labels = append(labels, err.Field+" → "+err.Expected)
	}
	if want := []string{
		"github.labels.task → ai-task", "github.labels.in_progress → in-progress", "github.labels.pr_ready → pr-ready",
		"github.labels.worker_failed → worker-failed", "github.labels.needs_human_review → needs-human-review",
		"github.labels.review_failed → review-failed", "github.labels.merge_conflict → merge-conflict",
		"github.labels.needs_rebase → needs-rebase", "github.labels.completed → completed",
	}; !reflect.DeepEqual(labels, want) {
		t.Errorf("nine renamed labels: problems = %v, want %v", labels, want)
	}
	written := valid()
	written.GitHub.Labels = DefaultLabels()
	if errs := written.Validate(); len(errs) != 0 {
		t.Errorf("the default names, written out: %v", errs)
	}

	// Every problem is reported, in the order of the file: project, git,
	// agents, repos.
	errs := (&Config{Repos: []Repo{{}}, Agents: Agents{Custom: []CustomAgent{{}}}}).Validate()
	var fields []string
	for _, err := range errs {
		fields = append(fields, err.Field)
	}
	if want := []string{"project.name", "project.type", "git.integration_branch", "agents.custom[0].name", "agents.custom[0].description", "repos[0].name", "repos[0].path"}; !reflect.DeepEqual(fields, want) {
		t.Errorf("problems of an empty configuration = %v, want %v", fields, want)
	}
	// What a custom agent may be called: lowercase letters, digits and
	// hyphens, a letter first. The name becomes a file name and a subagent
	// type.
	for name, ok := range map[string]bool{"a": true, "x9": true, "sec-check-2": true,
		"perf check": false, "perf_check": false, "9lives": false, "-perf": false, "Perf": false, "perF": false, "perf!": false, "p\u00e9rf": false} {
		cfg := valid()
		cfg.Agents.Custom[1].Name = name
		if errs := cfg.Validate(); (len(errs) == 0) != ok {
			t.Errorf("an agent called %q: problems = %v, want it accepted: %v", name, errs, ok)
		}
	}
	// A repo may leave its type out, and every known model and trigger is accepted.
	for _, model := range []string{"haiku", "sonnet", "opus"} {
		for _, trigger := range []string{"review_pr", "check_result", "dispatch_worker"} {
			cfg := valid()
			cfg.Agents.Custom[0].Model, cfg.Agents.Custom[0].Trigger = model, trigger
			if errs := cfg.Validate(); len(errs) != 0 {
				t.Errorf("model %s with trigger %s: %v", model, trigger, errs)
			}
		}
	}
	for _, kind := range []string{"", "root", "directory", "submodule"} {
		cfg := valid()
		cfg.Repos[0].Type = kind
		if errs := cfg.Validate(); len(errs) != 0 {
			t.Errorf("repo type %q: %v", kind, errs)
		}
	}
	// The written tests with the redos at their limits, and with each
	// policy. The number of test files has no limit.
	for _, policy := range []string{"warn", "block"} {
		for _, redo := range []int{0, 5} {
			cfg := valid()
			cfg.Review.JiTTest = JiTTest{MaxTests: 500, FailurePolicy: policy, MaxRedo: &redo}
			if errs := cfg.Validate(); len(errs) != 0 {
				t.Errorf("written tests with %s, %d redos: %v", policy, redo, errs)
			}
		}
	}
	// Every backend may be bounded, to one step or more; two problems are
	// both said, in the order of their names.
	cfg := valid()
	cfg.Engine.MaxPerBackend = map[string]int{"claude-code": 1, "codex": 9}
	if errs := cfg.Validate(); len(errs) != 0 {
		t.Errorf("limits for both backends: %v", errs)
	}
	cfg.Engine.MaxPerBackend = map[string]int{"zeta": 1, "codex": 0, "alpha": 1}
	fields = nil
	for _, err := range cfg.Validate() {
		fields = append(fields, err.Field)
	}
	if want := []string{"engine.max_per_backend.alpha", "engine.max_per_backend.codex", "engine.max_per_backend.zeta"}; !reflect.DeepEqual(fields, want) {
		t.Errorf("three wrong limits: problems = %v, want %v", fields, want)
	}
}

func TestValidatePaths(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Repos: []Repo{{Name: "root", Path: "./"}, {Name: "backend", Path: "backend/"}, {Name: "frontend", Path: "frontend/"}}}

	errs := cfg.ValidatePaths(base)

	if len(errs) != 1 || errs[0].Error() != "repos[2].path: path does not exist: frontend/" {
		t.Errorf("problems = %v, want the one path that is not there", errs)
	}
}

// The budget is said to the workbench, and by awkit status --json, by the
// configuration's own names.
func TestBudget_JSON(t *testing.T) {
	data, err := json.Marshal(Budget{RunUSD: 1, RunMinutes: 30, LaneUSD: 0.5, LaneMinutes: 1})
	if err != nil || string(data) != `{"run_usd":1,"run_minutes":30,"lane_usd":0.5,"lane_minutes":1}` {
		t.Errorf("%s, %v", data, err)
	}
}

// The number of test files the tester may write is the file's; none, 0 and
// a number below 0 are no limit.
func TestLoad_TheNumberOfWrittenTests(t *testing.T) {
	for said, want := range map[string]int{"": 0, "max_tests: 0": 0, "max_tests: -3": 0, "max_tests: 1": 1, "max_tests: 40": 40} {
		cfg, err := Load(writeConfig(t, "review: {jittest: {"+said+"}}\n"))
		if err != nil {
			t.Fatalf("%q: %v", said, err)
		}
		if got := cfg.Review.JiTTest.MaxTests; got != want {
			t.Errorf("%q: at most %d test files, want %d", said, got, want)
		}
		if errs := cfg.Validate(); len(errs) != 0 {
			for _, e := range errs {
				if strings.Contains(e.Field, "jittest") {
					t.Errorf("%q: %v", said, e)
				}
			}
		}
	}
}

// A provider's name, address and key variable as the configuration takes
// and refuses them, which the workbench's settings page checks too
// (testdata/providers.json): a change to either rule alone fails one of the
// two.
func TestProviders_SharedCases(t *testing.T) {
	data, err := os.ReadFile("testdata/providers.json")
	if err != nil {
		t.Fatal(err)
	}
	type takeRefuse struct {
		Take   []string `json:"take"`
		Refuse []string `json:"refuse"`
	}
	var cases struct {
		Names    takeRefuse `json:"names"`
		BaseURLs takeRefuse `json:"base_urls"`
		KeyEnvs  takeRefuse `json:"key_envs"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what  string
		cases takeRefuse
		takes func(string) bool
	}{
		{"name", cases.Names, ProviderNamed},
		{"address", cases.BaseURLs, func(s string) bool { return baseURLProblem(s) == "" }},
		{"key variable", cases.KeyEnvs, envName.MatchString},
	} {
		if len(c.cases.Take) == 0 || len(c.cases.Refuse) == 0 {
			t.Errorf("no cases of the %s", c.what)
		}
		for _, s := range c.cases.Take {
			if !c.takes(s) {
				t.Errorf("the %s %q is refused", c.what, s)
			}
		}
		for _, s := range c.cases.Refuse {
			if c.takes(s) {
				t.Errorf("the %s %q is taken", c.what, s)
			}
		}
	}
}

// The hosts the egress settings take and refuse, which the workbench's
// settings page checks too (testdata/hosts.json): a change to either rule
// alone fails one of the two.
func TestIsHostName_SharedCases(t *testing.T) {
	data, err := os.ReadFile("testdata/hosts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Take   []string `json:"take"`
		Refuse []string `json:"refuse"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Take) == 0 || len(cases.Refuse) == 0 {
		t.Fatal("no cases")
	}
	for _, host := range cases.Take {
		if !IsHostName(host) {
			t.Errorf("%q is refused", host)
		}
	}
	for _, host := range cases.Refuse {
		if IsHostName(host) {
			t.Errorf("%q is taken", host)
		}
	}
}

// goodProvider is a provider the configuration takes.
func goodProvider() Provider {
	return Provider{API: ProviderOpenAI, BaseURL: "https://api.openai.com/v1", KeyEnv: "OPENAI_API_KEY", Model: "gpt-small"}
}

// The providers the configuration takes, and the roles that name one; the
// file is read as it is written (design.md §5.5, 5.1).
func TestValidate_Providers(t *testing.T) {
	cfg := Default()
	local := goodProvider()
	local.BaseURL = "http://localhost:11434/v1"
	loop := goodProvider()
	loop.BaseURL, loop.USDPerMillion = "http://127.0.0.1:8080", &ProviderPrices{Input: 0.25, Output: 2, Cached: 0}
	cfg.Providers = map[string]Provider{"openai": goodProvider(), "ollama": local, "vllm-2": loop}
	cfg.Agents.Judge.Backend = "ollama"
	cfg.Lessons.Distiller.Provider = "openai"
	for _, e := range providerProblems(cfg) {
		t.Errorf("refused: %v", e)
	}
	for _, b := range []string{"claude-code", "codex", ""} {
		cfg.Agents.Judge.Backend = b
		cfg.Lessons.Distiller.Provider = map[string]string{"claude-code": "claude", "codex": "", "": "vllm-2"}[b]
		for _, e := range providerProblems(cfg) {
			t.Errorf("%q refused: %v", b, e)
		}
	}
	if !cfg.IsProvider("openai") || cfg.IsProvider("") || cfg.IsProvider("claude") {
		t.Error("IsProvider")
	}
	for name, ok := range map[string]bool{"openai": true, "my-llm-2": true, "claude": false, "codex": false, "claude-code": false, "A": false, "2x": false, "": false} {
		if ProviderNamed(name) != ok {
			t.Errorf("ProviderNamed(%q) = %v", name, !ok)
		}
	}

	path := writeConfig(t, `providers:
  openai:
    api: openai
    base_url: https://api.openai.com/v1
    key_env: OPENAI_API_KEY
    model: gpt-5-mini
    usd_per_million: {input: 0.25, output: 2, cached: 0.025}
agents:
  judge: {backend: openai, model: gpt-5-nano}
lessons:
  distiller: {provider: openai, model: gpt-5}
`)
	loaded, err := LoadFile(Path(path))
	if err != nil {
		t.Fatal(err)
	}
	p := loaded.Providers["openai"]
	if p.API != "openai" || p.BaseURL != "https://api.openai.com/v1" || p.KeyEnv != "OPENAI_API_KEY" || p.Model != "gpt-5-mini" || p.USDPerMillion == nil || p.USDPerMillion.Cached != 0.025 {
		t.Errorf("the provider read: %+v", p)
	}
	if loaded.Agents.Judge.Backend != "openai" || loaded.Agents.Judge.Model != "gpt-5-nano" || loaded.Lessons.Distiller.Provider != "openai" || loaded.Lessons.Distiller.Model != "gpt-5" {
		t.Errorf("the roles read: %+v, %+v", loaded.Agents.Judge, loaded.Lessons.Distiller)
	}
	for _, e := range providerProblems(loaded) {
		t.Errorf("refused: %v", e)
	}

	// sonnet is the Claude CLI's: a distiller on a provider that names no
	// model asks on the provider's, and one on the CLI on sonnet.
	for provider, want := range map[string]string{"openai": "", "claude": "sonnet", "": "sonnet"} {
		path := writeConfig(t, "providers:\n  openai: {api: openai, base_url: \"https://api.openai.com/v1\", key_env: OPENAI_API_KEY, model: gpt-5-mini}\nlessons:\n  distiller: {provider: \""+provider+"\"}\n")
		loaded, err := LoadFile(Path(path))
		if err != nil {
			t.Fatal(err)
		}
		if loaded.Lessons.Distiller.Model != want {
			t.Errorf("a distiller on %q asks on %q, want %q", provider, loaded.Lessons.Distiller.Model, want)
		}
		for _, e := range providerProblems(loaded) {
			t.Errorf("%q refused: %v", provider, e)
		}
	}
}

// providerProblems are what the configuration's check says of its providers
// and the roles that name one.
func providerProblems(c *Config) []ValidationError {
	var out []ValidationError
	for _, e := range c.Validate() {
		if strings.HasPrefix(e.Field, "providers") || strings.HasPrefix(e.Field, "agents.judge") || strings.HasPrefix(e.Field, "lessons.distiller") {
			out = append(out, e)
		}
	}
	return out
}

// agy (design.md §5.5, 5.2): a role with tools runs on it on this computer
// only, for now; the roles with no tools run on this computer in either
// mode. The distiller and the council may name it as they name the Claude
// CLI, and sonnet, the Claude CLI's model, is not laid on it.
func TestValidate_Agy(t *testing.T) {
	agyProblems := func(c *Config) []string {
		var out []string
		for _, e := range c.Validate() {
			if strings.Contains(e.Error(), "agy") {
				out = append(out, e.Error())
			}
		}
		return out
	}
	// A role with tools runs on agy in the agents' containers and on this
	// computer alike (design.md §5.5, 5.2b): the image then holds agy.
	cfg := Default()
	if cfg.AgyWithTools() {
		t.Error("a project that names no agy has agy in its image")
	}
	cfg.Agents.Implementer.Backend = BackendAgy
	cfg.Agents.Tester.Backend = BackendAgy
	for _, isolation := range []string{"", IsolationHost} {
		cfg.Isolation = isolation
		if got := agyProblems(cfg); len(got) != 0 || !cfg.AgyWithTools() {
			t.Errorf("isolation %q: %v, in the image: %v", isolation, got, cfg.AgyWithTools())
		}
	}
	// Each role with tools, as it is named: the implementer by the key of
	// before too, the reviewer, the resolver, the tester.
	for name, set := range map[string]func(*Config){
		"worker.backend": func(c *Config) { c.Worker.Backend = BackendAgy },
		"the reviewer":   func(c *Config) { c.Agents.Reviewer.Backend = BackendAgy },
		"the resolver":   func(c *Config) { c.Agents.Resolver.Backend = BackendAgy },
		"the tester":     func(c *Config) { c.Agents.Tester.Backend = BackendAgy },
	} {
		cfg = Default()
		set(cfg)
		if got := agyProblems(cfg); len(got) != 0 || !cfg.AgyWithTools() {
			t.Errorf("%s: %v, in the image: %v", name, got, cfg.AgyWithTools())
		}
	}
	// The judge, the distiller: no tools, so no agy in the image for them
	// (they run on this computer).
	cfg = Default()
	cfg.Agents.Judge.Backend = BackendAgy
	cfg.Lessons.Distiller.Provider = AgyProvider
	if got := agyProblems(cfg); len(got) != 0 || cfg.AgyWithTools() {
		t.Errorf("the judge and the distiller: %v, in the image: %v", got, cfg.AgyWithTools())
	}
	if !OnCLI("") || !OnCLI("claude") || !OnCLI("agy") || OnCLI("openai") {
		t.Error("OnCLI")
	}
	for provider, model := range map[string]string{"agy": "", "": "sonnet"} {
		loaded, err := LoadFile(Path(writeConfig(t, "lessons:\n  distiller: {provider: \""+provider+"\"}\n")))
		if err != nil || loaded.Lessons.Distiller.Model != model {
			t.Errorf("a distiller on %q asks on %q (%v), want %q", provider, loaded.Lessons.Distiller.Model, err, model)
		}
	}
}

// How often a ticket's errors are triaged: three times where the file does
// not say, as often as it says, and none at 0. The least and the most a file
// may say are valid.
func TestTriage_Limit(t *testing.T) {
	if got := (Triage{}).Limit(); got != DefaultTriages || DefaultTriages != 3 {
		t.Errorf("no key: %d", got)
	}
	for _, n := range []int{0, 1, MaxTriages} {
		c := Default()
		c.Engine.Triage.Max = &n
		if got := c.Engine.Triage.Limit(); got != n {
			t.Errorf("max %d: %d", n, got)
		}
		for _, e := range c.Validate() {
			if strings.HasPrefix(e.Field, "engine.triage") {
				t.Errorf("max %d is refused: %s", n, e.Error())
			}
		}
	}
	loaded, err := Parse("config.yaml", []byte("project: {name: p, type: monorepo}\nrepos: [{name: root, path: ./, language: go}]\nengine: {triage: {max: 0}}\nagents: {triage: {backend: codex, effort: low}}\n"))
	if err != nil || loaded.Engine.Triage.Limit() != 0 || loaded.Agents.Triage != (AgentRole{Backend: "codex", Effort: "low"}) {
		t.Errorf("read from a file: %+v, %+v, %v", loaded.Engine.Triage, loaded.Agents.Triage, err)
	}
}
