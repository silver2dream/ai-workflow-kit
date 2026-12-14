package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// configFile is a configuration as awkit init writes it.
const configFile = `# The configuration of this project for AWK. A key that is left out takes its
# default.
version: "1.3"

project:
  name: "tennis"
  type: "single-repo"

repos:
  - name: root
    path: ./
    type: root
    language: go
    verify:
      # The commands that build and test this project.
      build: ""
      test: ""

git:
  # Pull requests are merged into the integration branch.
  integration_branch: "develop"
  release_branch: "main"

agents:
  implementer:
    # Who writes the code: codex or claude-code.
    backend: codex

review:
  # The score out of 10 a review has to give.
  score_threshold: 7
  merge_strategy: squash
`

func readConfig(t *testing.T, data string) *Config {
	t.Helper()
	cfg, err := ReadConfig([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestReadConfig_ReadsWhatTheFileSays(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Name != "tennis" || cfg.Integration != "develop" || cfg.Release != "main" || cfg.Agents.Implementer.Backend != "codex" || cfg.Agents.Implementer.Model != "" || cfg.Agents.Implementer.Minutes != nil {
		t.Errorf("config = %+v", cfg)
	}
	if len(cfg.Repos) != 1 || cfg.Repos[0].Name != "root" || cfg.Repos[0].Language != "go" || cfg.Repos[0].Build != "" {
		t.Errorf("repos = %+v", cfg.Repos)
	}
	if cfg.Review.ScoreThreshold == nil || *cfg.Review.ScoreThreshold != 7 || cfg.Retries.ReviewAttempts != nil || cfg.Retries.Worker != nil || cfg.VerifyMinutes != nil {
		t.Errorf("numbers = %+v %+v %v", cfg.Review, cfg.Retries, cfg.VerifyMinutes)
	}
	// No retries are written -1, and read as none.
	if cfg := readConfig(t, "escalation:\n  retry_count: -1\n"); cfg.Retries.Worker == nil || *cfg.Retries.Worker != 0 {
		t.Errorf("retries = %+v", cfg.Retries)
	}
}

func TestApplyConfig_WhatWasReadWritesTheSameFile(t *testing.T) {
	out, err := ApplyConfig([]byte(configFile), *readConfig(t, configFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != configFile {
		t.Errorf("the file changed:\n%s", out)
	}
}

func TestApplyConfig_ChangesInPlaceAndKeepsTheRest(t *testing.T) {
	cfg := readConfig(t, configFile)
	cfg.Name = "Tennis Arena"
	cfg.Description = "A tennis game"
	cfg.Repos[0].Build = "go build ./..."
	cfg.Repos[0].Test = "go test ./..."
	cfg.Agents.Implementer = AgentRole{Backend: "claude-code", Model: "opus", Effort: "high", Minutes: intOf(45)}
	cfg.Review.ScoreThreshold = intOf(8)
	cfg.Retries.Worker = intOf(0)
	cfg.VerifyMinutes = intOf(20)
	// Shown, not changed: the branches stay as the file has them.
	cfg.Integration, cfg.Release = "trunk", "trunk"

	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := `# The configuration of this project for AWK. A key that is left out takes its
# default.
version: "1.3"

project:
  name: "Tennis Arena"
  type: "single-repo"
  description: A tennis game

repos:
  - name: root
    path: ./
    type: root
    language: go
    verify:
      # The commands that build and test this project.
      build: go build ./...
      test: go test ./...

git:
  # Pull requests are merged into the integration branch.
  integration_branch: "develop"
  release_branch: "main"

agents:
  implementer:
    # Who writes the code: codex or claude-code.
    backend: claude-code
    model: opus
    effort: high
    minutes: 45

review:
  # The score out of 10 a review has to give.
  score_threshold: 8
  merge_strategy: squash

escalation:
  retry_count: -1

timeouts:
  verify_minutes: 20
`
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	parsed, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Escalation.RetryCount != 0 || parsed.Timeouts.VerifyMinutes != 20 ||
		parsed.Implementer() != (config.AgentRole{Backend: "claude-code", Model: "opus", Effort: "high", Minutes: 45}) {
		t.Errorf("parsed = %+v %+v %+v", parsed.Escalation, parsed.Implementer(), parsed.Timeouts)
	}
}

// A value set back to the default is taken out, and a section left empty
// with it.
func TestApplyConfig_TheDefaultIsNotWrittenDown(t *testing.T) {
	cfg := readConfig(t, configFile)
	cfg.Agents.Implementer = AgentRole{Backend: "claude-code", Model: "opus", Minutes: intOf(60), USD: floatOf(2)}
	cfg.VerifyMinutes = intOf(20)
	changed, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	back := readConfig(t, string(changed))
	if got := back.Agents.Implementer; got.Backend != "claude-code" || got.Model != "opus" || got.Minutes == nil || *got.Minutes != 60 || got.USD == nil || *got.USD != 2 {
		t.Errorf("the implementer read back = %+v", got)
	}
	back.Agents.Implementer = AgentRole{Backend: "codex", Minutes: intOf(0), USD: floatOf(0)}
	back.VerifyMinutes = nil
	out, err := ApplyConfig(changed, *back)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != configFile {
		t.Errorf("got:\n%s", out)
	}
}

func TestApplyConfig_RefusesWhatARunCannotUse(t *testing.T) {
	for name, change := range map[string]func(c *Config){
		"no name":      func(c *Config) { c.Name = " " },
		"bad effort":   func(c *Config) { c.Agents.Implementer.Effort = "huge" },
		"too long":     func(c *Config) { c.Agents.Implementer.Minutes = intOf(500) },
		"no backend":   func(c *Config) { c.Agents.Implementer.Backend = "cursor" },
		"unknown repo": func(c *Config) { c.Repos[0].Name = "client" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := readConfig(t, configFile)
			change(cfg)
			if out, err := ApplyConfig([]byte(configFile), *cfg); err == nil {
				t.Errorf("accepted:\n%s", out)
			}
		})
	}
	if err := CheckConfig([]byte("project:\n  name: x\n")); err == nil || !strings.Contains(err.Error(), "project.type") {
		t.Errorf("check = %v", err)
	}
}

func TestDefaultsOfConfig(t *testing.T) {
	defaults := DefaultsOfConfig()
	if defaults.Backend != "codex" || defaults.ScoreThreshold != 7 || defaults.WorkerRetries != 2 || defaults.VerifyMinutes != 10 || defaults.MaxParallel != 1 || defaults.DeleteThreshold != 20 || len(defaults.Strategies) != 3 {
		t.Errorf("defaults = %+v", defaults)
	}
	if defaults.Anomalies != (AnomalyDefaults{Rounds: 3, Spike: 3, Repeated: 3}) {
		t.Errorf("anomaly defaults = %+v", defaults.Anomalies)
	}
}

// What the agents may spend and the anomaly rules: read as the file has
// them, written under engine beside what else is there. A bound of 0 is
// none and is taken out; an anomaly rule of 0 is off, and kept; one left
// empty is its default, and taken out. What a run would refuse is refused.
func TestApplyConfig_TheBudgetAndTheAnomalies(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Engine.Budget != (Budget{}) || cfg.Engine.Anomalies != (Anomalies{}) {
		t.Errorf("a file without them: %+v", cfg.Engine)
	}
	usd, minutes, run := 2.5, 45.0, 90.0
	cfg.Engine.Budget = Budget{LaneUSD: &usd, LaneMinutes: &minutes, RunMinutes: &run}
	off, spike := 0, 4.5
	cfg.Engine.Anomalies = Anomalies{Rounds: &off, Spike: &spike}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := "engine:\n  budget:\n    lane_usd: 2.5\n    lane_minutes: 45\n    run_minutes: 90\n  anomalies:\n    rounds: 0\n    spike: 4.5\n\nreview:\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Engine.Budget != (config.Budget{LaneUSD: 2.5, LaneMinutes: 45, RunMinutes: 90}) {
		t.Errorf("the engine's budget %+v", loaded.Engine.Budget)
	}
	if rounds, s, repeated := loaded.Engine.Anomalies.Thresholds(); rounds != 0 || s != 4.5 || repeated != 3 {
		t.Errorf("the engine's thresholds %d, %v, %d", rounds, s, repeated)
	}
	back := readConfig(t, string(out))
	if *back.Engine.Budget.LaneUSD != 2.5 || back.Engine.Budget.RunUSD != nil || *back.Engine.Anomalies.Rounds != 0 || back.Engine.Anomalies.Repeated != nil {
		t.Errorf("read back %+v %+v", back.Engine.Budget, back.Engine.Anomalies)
	}

	// A bound of 0 goes, as an anomaly rule left empty does; the rest stays.
	zero := 0.0
	back.Engine.Budget.LaneUSD = &zero
	back.Engine.Anomalies.Spike = nil
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if want := "engine:\n  budget:\n    lane_minutes: 45\n    run_minutes: 90\n  anomalies:\n    rounds: 0\n"; !strings.Contains(string(out), want) || strings.Contains(string(out), "lane_usd") || strings.Contains(string(out), "spike") {
		t.Errorf("taken out:\n%s", out)
	}
	// All back to the defaults: engine goes.
	back = readConfig(t, string(out))
	back.Engine.Budget, back.Engine.Anomalies = Budget{}, Anomalies{}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "engine:") {
		t.Errorf("defaults are written down:\n%s", out)
	}

	// Below 0 is refused before it is saved.
	cfg = readConfig(t, configFile)
	below, belowInt := -1.0, -2
	cfg.Engine.Budget.RunUSD = &below
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "engine.budget.run_usd: invalid value: -1") {
		t.Errorf("a budget below 0: %v", err)
	}
	cfg = readConfig(t, configFile)
	cfg.Engine.Anomalies.Repeated = &belowInt
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "engine.anomalies.repeated: invalid value: -2") {
		t.Errorf("an anomaly rule below 0: %v", err)
	}
}

// noAgents is configFile without its agents section.
var noAgents = strings.Replace(configFile, "agents:\n  implementer:\n    # Who writes the code: codex or claude-code.\n    backend: codex\n\n", "", 1)

// The engine's reviewer and resolver: read as the file has them, written
// under agents beside what else is there, and taken out again when set back
// to the defaults.
func TestApplyConfig_TheAgents(t *testing.T) {
	file := strings.Replace(configFile, "agents:\n", "agents:\n  # The subagents the Principal starts.\n  builtin: [pr-reviewer, conflict-resolver]\n  reviewer:\n    model: sonnet\n", 1)
	if file == configFile || noAgents == configFile || strings.Contains(noAgents, "agents:") {
		t.Fatal("the fixtures are not what the test takes them to be")
	}
	cfg := readConfig(t, file)
	if cfg.Agents.Reviewer.Model != "sonnet" || cfg.Agents.Reviewer.Minutes != nil || cfg.Agents.Resolver != (AgentRole{}) {
		t.Errorf("agents = %+v", cfg.Agents)
	}
	usd := 1.5
	cfg.Agents.Reviewer = AgentRole{Backend: "claude-code", Model: "opus", Effort: "high", Minutes: intOf(45), USD: &usd}
	whole := 2.0
	cfg.Agents.Resolver = AgentRole{Backend: "codex", Effort: "xhigh", USD: &whole}
	out, err := ApplyConfig([]byte(file), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"agents:\n  # The subagents the Principal starts.\n  builtin: [pr-reviewer, conflict-resolver]\n",
		"  reviewer:\n    backend: claude-code\n    model: opus\n    effort: high\n    minutes: 45\n    usd: 1.5\n",
		"  resolver:\n    backend: codex\n    effort: xhigh\n    usd: 2\n",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the file has no %q:\n%s", want, out)
		}
	}
	back := readConfig(t, string(out))
	if back.Agents.Reviewer.USD == nil || *back.Agents.Reviewer.USD != 1.5 || *back.Agents.Reviewer.Minutes != 45 || back.Agents.Resolver.Effort != "xhigh" {
		t.Errorf("read back = %+v", back.Agents)
	}
	// Back to the defaults: the roles go, and what else is under agents
	// stays. Zero is the default too.
	zero, none := 0, 0.0
	back.Agents = Agents{Reviewer: AgentRole{Minutes: &zero, USD: &none}}
	out, err = ApplyConfig(out, *back)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "reviewer:") || strings.Contains(string(out), "resolver:") || strings.Contains(string(out), "implementer:") || !strings.Contains(string(out), "builtin: [pr-reviewer, conflict-resolver]") {
		t.Errorf("defaults are written down:\n%s", out)
	}
	// A file with no agents gets none written when none are set.
	if out, err := ApplyConfig([]byte(noAgents), *readConfig(t, noAgents)); err != nil || string(out) != noAgents {
		t.Errorf("agents written (err %v):\n%s", err, out)
	}
	// The implementer is the first of the roles a file gains.
	set := readConfig(t, noAgents)
	set.Agents = Agents{Resolver: AgentRole{Model: "opus"}, Implementer: AgentRole{Backend: "claude-code", USD: floatOf(1.5)}, Reviewer: AgentRole{Minutes: intOf(30)}}
	out, err = ApplyConfig([]byte(noAgents), *set)
	if err != nil {
		t.Fatal(err)
	}
	if want := "agents:\n  implementer:\n    backend: claude-code\n    usd: 1.5\n  reviewer:\n    minutes: 30\n  resolver:\n    model: opus\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
	// The tester, which writes the tests of a change where the project has
	// them written: read, written after the others, and taken out again
	// when set back to its defaults.
	set = readConfig(t, string(out))
	if set.Agents.Tester != (AgentRole{}) {
		t.Errorf("a tester no file names: %+v", set.Agents.Tester)
	}
	set.Agents.Tester = AgentRole{Backend: "codex", Effort: "low", Minutes: intOf(25), USD: floatOf(1)}
	withTester, err := ApplyConfig(out, *set)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  resolver:\n    model: opus\n  tester:\n    backend: codex\n    effort: low\n    minutes: 25\n    usd: 1\n"; !strings.Contains(string(withTester), want) {
		t.Errorf("the file has no %q:\n%s", want, withTester)
	}
	back = readConfig(t, string(withTester))
	if got := back.Agents.Tester; got.Backend != "codex" || got.Effort != "low" || got.Minutes == nil || *got.Minutes != 25 || got.USD == nil || *got.USD != 1 {
		t.Errorf("the tester read back: %+v", got)
	}
	back.Agents.Tester = AgentRole{}
	if again, err := ApplyConfig(withTester, *back); err != nil || string(again) != string(out) {
		t.Errorf("the tester set back to its defaults (err %v):\n%s", err, again)
	}
	// Past its limit, it is refused before the file is written.
	back.Agents.Tester = AgentRole{Minutes: intOf(61)}
	if _, err := ApplyConfig(withTester, *back); err == nil || !strings.Contains(err.Error(), "agents.tester") {
		t.Errorf("a tester past its limit: %v", err)
	}
	// A role a file gains goes where the order of the roles puts it, beside
	// the ones it has: the implementer before a resolver that was there, the
	// reviewer between them.
	some := noAgents + "\nagents:\n  resolver:\n    model: opus\n"
	gains := readConfig(t, some)
	gains.Agents.Implementer = AgentRole{Backend: "claude-code"}
	gains.Agents.Reviewer = AgentRole{Minutes: intOf(30)}
	out, err = ApplyConfig([]byte(some), *gains)
	if err != nil {
		t.Fatal(err)
	}
	if want := "agents:\n  implementer:\n    backend: claude-code\n  reviewer:\n    minutes: 30\n  resolver:\n    model: opus\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
}

// What the engine would refuse to start with is refused before it is saved,
// naming the key.
func TestApplyConfig_RefusesAgentsTheEngineWouldNot(t *testing.T) {
	negative := -1.0
	for want, role := range map[string]AgentRole{
		"agents.reviewer: the reviewer's time limit is 500 minutes": {Minutes: intOf(500)},
		"agents.reviewer: the reviewer cannot run on \"gpt\"":       {Backend: "gpt"},
		"agents.reviewer: the reviewer's effort \"minimal\"":        {Effort: "minimal"},
		"agents.reviewer: the reviewer's spend limit is negative":   {USD: &negative},
	} {
		cfg := readConfig(t, configFile)
		cfg.Agents.Reviewer = role
		if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", role, err, want)
		}
	}
	cfg := readConfig(t, configFile)
	cfg.Agents.Resolver = AgentRole{Backend: "codex", Effort: "huge"}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "agents.resolver") {
		t.Errorf("a resolver on codex thinking at huge: %v", err)
	}
	// What the models of codex 0.177 take: max and ultra.
	cfg = readConfig(t, configFile)
	cfg.Agents.Resolver, cfg.Agents.Implementer = AgentRole{Backend: "codex", Effort: "ultra"}, AgentRole{Backend: "codex", Effort: "max"}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err != nil {
		t.Errorf("codex at ultra and max: %v", err)
	}
	if err := CheckConfig([]byte(noAgents + "agents:\n  resolver: {minutes: 121}\n")); err == nil || !strings.Contains(err.Error(), "agents.resolver") {
		t.Errorf("check = %v", err)
	}
	// The implementer is held to its role's limits like the others.
	for want, role := range map[string]AgentRole{
		"the implementer's time limit is 500 minutes: it must be 1 to 240": {Backend: "codex", Minutes: intOf(500)},
		"the implementer cannot run on \"gpt\"":                            {Backend: "gpt"},
		"the implementer's effort \"huge\" is not one codex takes":         {Backend: "codex", Effort: "huge"},
		"the implementer's effort \"minimal\" is not one the claude CLI":   {Backend: "claude-code", Effort: "minimal"},
		"the implementer's spend limit is negative":                        {Backend: "codex", USD: &negative},
	} {
		cfg := readConfig(t, configFile)
		cfg.Agents.Implementer = role
		if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "agents.implementer") || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", role, err, want)
		}
	}
}

// What the page is told the agents' settings may be: their default minutes,
// their limits and codex's efforts, from the roles themselves.
func TestDefaultsOfConfig_TheAgents(t *testing.T) {
	a := DefaultsOfConfig().Agents
	if a.Minutes["tester"] != 15 || a.MaxMinutes["tester"] != 60 || len(a.Minutes) != 7 {
		t.Errorf("the tester's minutes = %v, max %v", a.Minutes, a.MaxMinutes)
	}
	if a.Minutes["judge"] != 2 || a.MaxMinutes["judge"] != 15 {
		t.Errorf("the judge's minutes = %v, max %v", a.Minutes, a.MaxMinutes)
	}
	if a.Minutes["triage"] != 2 || a.MaxMinutes["triage"] != 15 {
		t.Errorf("the triage's minutes = %v, max %v", a.Minutes, a.MaxMinutes)
	}
	if a.Minutes["interpreter"] != 2 || a.MaxMinutes["interpreter"] != 15 {
		t.Errorf("the interpreter's minutes = %v, max %v", a.Minutes, a.MaxMinutes)
	}
	if a.Minutes["implementer"] != 30 || a.MaxMinutes["implementer"] != 240 || a.Minutes["reviewer"] != 20 || a.Minutes["resolver"] != 20 || a.MaxMinutes["reviewer"] != 120 || a.MaxMinutes["resolver"] != 120 {
		t.Errorf("minutes = %v, max %v", a.Minutes, a.MaxMinutes)
	}
	if len(a.CodexEfforts) == 0 || a.CodexEfforts[0] != "minimal" {
		t.Errorf("codex efforts = %v", a.CodexEfforts)
	}
}

// What the project adds to the high-risk rules: read as the file has it,
// written under guardrails.high_risk after engine (each path trimmed, the
// empty and the repeated left out), beside what else the guardrails have,
// and taken out again when set back to the defaults. A path that is no glob
// is refused before it is saved.
func TestApplyConfig_HighRisk(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.HighRisk.Paths == nil || len(cfg.HighRisk.Paths) != 0 || cfg.HighRisk.DeleteThreshold != nil {
		t.Errorf("high risk of a file without it = %+v", cfg.HighRisk)
	}
	cfg.HighRisk = HighRisk{Paths: []string{" billing/** ", "", "infra/*.tf", "billing/**"}, DeleteThreshold: intOf(5)}
	cfg.Engine.MaxParallel = intOf(2)
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := "engine:\n  max_parallel: 2\n\nguardrails:\n  high_risk:\n    paths:\n      - billing/**\n      - infra/*.tf\n    delete_threshold: 5\n\nreview:\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
	back := readConfig(t, string(out))
	if len(back.HighRisk.Paths) != 2 || back.HighRisk.Paths[0] != "billing/**" || back.HighRisk.Paths[1] != "infra/*.tf" || *back.HighRisk.DeleteThreshold != 5 {
		t.Errorf("read back = %+v", back.HighRisk)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil || len(loaded.Guardrails.HighRisk.Paths) != 2 || loaded.Guardrails.HighRisk.DeleteThreshold != 5 {
		t.Errorf("the engine reads %+v, %v", loaded.Guardrails.HighRisk, err)
	}

	// What else the guardrails have stays, with its comment; the threshold
	// back to the default goes.
	file := strings.Replace(string(out), "guardrails:\n  high_risk:\n", "guardrails:\n  # Ours.\n  later: {on: true}\n  high_risk:\n    # The money.\n", 1)
	back = readConfig(t, file)
	back.HighRisk.DeleteThreshold = intOf(0)
	if out, err = ApplyConfig([]byte(file), *back); err != nil {
		t.Fatal(err)
	}
	if want := "guardrails:\n  # Ours.\n  later: {on: true}\n  high_risk:\n    # The money.\n    paths:\n      - billing/**\n      - infra/*.tf\n\nreview:\n"; !strings.Contains(string(out), want) {
		t.Errorf("the rest kept:\n%s", out)
	}

	// Back to the defaults: high_risk goes, and guardrails with it when
	// nothing else is under it.
	back = readConfig(t, string(out))
	back.HighRisk = HighRisk{Paths: []string{" "}}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "high_risk") || !strings.Contains(string(out), "  later: {on: true}\n") {
		t.Errorf("defaults are written down, or the rest is gone:\n%s", out)
	}
	cfg = readConfig(t, configFile)
	cfg.HighRisk = HighRisk{Paths: []string{"a/**"}}
	out, _ = ApplyConfig([]byte(configFile), *cfg)
	back = readConfig(t, string(out))
	back.HighRisk = HighRisk{}
	if out, err = ApplyConfig(out, *back); err != nil || strings.Contains(string(out), "guardrails") {
		t.Errorf("guardrails left empty: %v\n%s", err, out)
	}

	// A path that is no glob, or outside the project, is refused, and said.
	cfg = readConfig(t, configFile)
	cfg.HighRisk = HighRisk{Paths: []string{"billing/[a-z]"}}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "guardrails.high_risk.paths[0]") {
		t.Errorf("no glob: %v", err)
	}
	cfg.HighRisk = HighRisk{Paths: []string{"../elsewhere/**"}}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "guardrails.high_risk.paths[0]") {
		t.Errorf("outside: %v", err)
	}
}

// The rest of the guardrails (design.md §9.8, "設計（4.5）"): read as the file
// has them, written under guardrails in the order of its keys beside what
// else it has, the policy as a block; taken out again at the defaults; and
// what a run could not use is refused before it is saved, by its key.
func TestApplyConfig_Guardrails(t *testing.T) {
	cfg := readConfig(t, configFile)
	g := cfg.Guardrails
	if g.Injection.Classifier != "" || g.Injection.Threshold != nil || g.Moderation.Paths == nil || len(g.Moderation.Paths) != 0 || g.Moderation.Action != "" ||
		g.Moderation.Policy != "" || g.PersonalData.Reader != "" || g.Egress.Sources == nil || g.Egress.ModuleHosts == nil {
		t.Errorf("the guardrails of a file without them = %+v", g)
	}

	threshold := 0.9
	cfg.HighRisk = HighRisk{Paths: []string{"billing/**"}}
	cfg.Guardrails = Guardrails{
		Injection:    Injection{Classifier: " off ", Threshold: &threshold},
		Moderation:   Moderation{Paths: []string{" text/** ", "", "text/**", "copy/*.md"}, Action: "block", Policy: "  No gore.\r\nNo slurs, even in jest.\r\n\r\n"},
		PersonalData: PersonalData{Reader: "off"},
		Egress:       Egress{Sources: []string{"npm.example.com", " ", "pypi.example.com"}, ModuleHosts: []string{" go.example.com "}},
	}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := `guardrails:
  high_risk:
    paths:
      - billing/**
  egress:
    sources:
      - npm.example.com
      - pypi.example.com
    module_hosts:
      - go.example.com
  injection:
    classifier: "off"
    threshold: 0.9
  moderation:
    paths:
      - text/**
      - copy/*.md
    action: block
    policy: |-
      No gore.
      No slurs, even in jest.
  personal_data:
    reader: "off"

review:
`
	if !strings.Contains(string(out), want) {
		t.Errorf("the file has no\n%s\nin\n%s", want, out)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	lg := loaded.Guardrails
	if lg.Injection.Classifier != "off" || lg.Injection.BlockAt() != 0.9 || !lg.Moderation.Holds() || len(lg.Moderation.Paths) != 2 || lg.Moderation.Policy != "No gore.\nNo slurs, even in jest." ||
		lg.PersonalData.Reader != "off" || len(lg.Egress.Sources) != 2 || lg.Egress.ModuleHosts[0] != "go.example.com" {
		t.Errorf("the engine reads %+v", lg)
	}
	// What was read writes the same file.
	back := readConfig(t, string(out))
	if again, err := ApplyConfig(out, *back); err != nil || string(again) != string(out) {
		t.Errorf("written again: %v\n%s", err, again)
	}

	// A policy the file writes otherwise, with its comments and the keys
	// the page does not show, stays as it is when it reads the same.
	file := strings.Replace(string(out), "    policy: |-\n      No gore.\n      No slurs, even in jest.\n", "    # Ours.\n    policy: |\n      No gore.\n      No slurs, even in jest.\n    later: 1\n", 1)
	file = strings.Replace(file, "  injection:\n", "  # The second layer.\n  injection:\n", 1)
	back = readConfig(t, file)
	if back.Guardrails.Moderation.Policy != "No gore.\nNo slurs, even in jest.\n" {
		t.Fatalf("the policy read = %q", back.Guardrails.Moderation.Policy)
	}
	if again, err := ApplyConfig([]byte(file), *back); err != nil || string(again) != file {
		t.Errorf("a policy that reads the same was written again: %v\n%s", err, again)
	}
	// A policy changed keeps the block the file wrote it as.
	back.Guardrails.Moderation.Policy = "No gore."
	if again, err := ApplyConfig([]byte(file), *back); err != nil || !strings.Contains(string(again), "    # Ours.\n    policy: |-\n      No gore.\n    later: 1\n") || !strings.Contains(string(again), "  # The second layer.\n  injection:\n") {
		t.Errorf("a policy changed: %v\n%s", err, again)
	}

	// Back to the defaults: each goes, and guardrails with them.
	back = readConfig(t, string(out))
	back.HighRisk = HighRisk{}
	back.Guardrails = Guardrails{Moderation: Moderation{Paths: []string{" "}, Policy: " \n "}, Egress: Egress{Sources: []string{""}}}
	if out, err = ApplyConfig(out, *back); err != nil || strings.Contains(string(out), "guardrails") {
		t.Errorf("guardrails at the defaults: %v\n%s", err, out)
	}

	// What a run could not use is refused, by its key.
	for name, c := range map[string]struct {
		set func(*Guardrails)
		key string
	}{
		"a classifier there is none of": {func(g *Guardrails) { g.Injection.Classifier = "gpt-guard" }, "guardrails.injection.classifier"},
		"a classifier taken out":        {func(g *Guardrails) { g.Injection.Classifier = "prompt-guard-2-86m" }, "prompt-guard-2-86m was taken out of awkit"},
		"a threshold of 0":              {func(g *Guardrails) { zero := 0.0; g.Injection.Threshold = &zero }, "guardrails.injection.threshold"},
		"a threshold above 1":           {func(g *Guardrails) { more := 1.5; g.Injection.Threshold = &more }, "guardrails.injection.threshold"},
		"a moderated path":              {func(g *Guardrails) { g.Moderation.Paths = []string{"ok/**", "/abs"} }, "guardrails.moderation.paths[1]"},
		"an action":                     {func(g *Guardrails) { g.Moderation.Action = "stop" }, "guardrails.moderation.action"},
		"a policy too long":             {func(g *Guardrails) { g.Moderation.Policy = strings.Repeat("字", config.MaxModerationPolicy+1) }, "guardrails.moderation.policy"},
		"a reader":                      {func(g *Guardrails) { g.PersonalData.Reader = "judge2" }, "guardrails.personal_data.reader"},
		"a source":                      {func(g *Guardrails) { g.Egress.Sources = []string{"https://npm.example.com"} }, "guardrails.egress.sources[0]"},
		"a module host":                 {func(g *Guardrails) { g.Egress.ModuleHosts = []string{"*.example.com"} }, "guardrails.egress.module_hosts[0]"},
	} {
		cfg := readConfig(t, configFile)
		c.set(&cfg.Guardrails)
		if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A policy of the most characters is one.
	cfg = readConfig(t, configFile)
	cfg.Guardrails.Moderation.Policy = strings.Repeat("字", config.MaxModerationPolicy)
	if _, err := ApplyConfig([]byte(configFile), *cfg); err != nil {
		t.Errorf("a policy of the most characters: %v", err)
	}
}

// The guardrails' defaults are the configuration's, and the choices it
// takes.
func TestDefaultsOfConfig_Guardrails(t *testing.T) {
	d := DefaultsOfConfig().Guardrails
	if d.Classifier != config.ClassifierJudge || d.Threshold != config.DefaultInjectionThreshold || d.Action != config.ModerationFlag || d.MaxPolicy != config.MaxModerationPolicy ||
		d.Reader != config.DefaultPersonalReader || strings.Join(d.Classifiers, ",") != "judge,off" || strings.Join(d.Actions, ",") != "flag,block" ||
		strings.Join(d.Readers, ",") != "judge,off" || d.Removed["prompt-guard-2-86m"] == "" {
		t.Errorf("the guardrails' defaults = %+v", d)
	}
}

// How much the engine does at once: read as the file has it, written under
// engine with the limits of the backends the page knows, and taken out again
// when set back to the defaults.
func TestApplyConfig_TheEngine(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Engine.MaxParallel != nil || cfg.Engine.MaxPerBackend == nil || len(cfg.Engine.MaxPerBackend) != 0 {
		t.Errorf("engine of a file without one = %+v", cfg.Engine)
	}
	cfg.Engine = Engine{MaxParallel: intOf(3), MaxPerBackend: map[string]int{"codex": 2, "claude-code": 1}}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := "agents:\n  implementer:\n    # Who writes the code: codex or claude-code.\n    backend: codex\n\nengine:\n  max_parallel: 3\n  max_per_backend:\n    claude-code: 1\n    codex: 2\n\nreview:\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
	back := readConfig(t, string(out))
	if *back.Engine.MaxParallel != 3 || back.Engine.MaxPerBackend["codex"] != 2 || back.Engine.MaxPerBackend["claude-code"] != 1 {
		t.Errorf("read back = %+v", back.Engine)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil || loaded.Engine.MaxParallel != 3 || loaded.Engine.MaxPerBackend["codex"] != 2 {
		t.Errorf("the engine reads %+v, %v", loaded.Engine, err)
	}

	// One limit taken out, the rest stays in its place; a comment stays.
	file := strings.Replace(string(out), "  max_parallel: 3\n", "  # As many as the machine takes.\n  max_parallel: 3\n", 1)
	back = readConfig(t, file)
	delete(back.Engine.MaxPerBackend, "claude-code")
	if out, err = ApplyConfig([]byte(file), *back); err != nil {
		t.Fatal(err)
	}
	if want := "engine:\n  # As many as the machine takes.\n  max_parallel: 3\n  max_per_backend:\n    codex: 2\n"; !strings.Contains(string(out), want) || strings.Contains(string(out), "claude-code: 1") {
		t.Errorf("one limit out:\n%s", out)
	}

	// Back to the defaults: engine goes.
	back = readConfig(t, string(out))
	back.Engine = Engine{MaxParallel: intOf(0), MaxPerBackend: map[string]int{}}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "engine:") {
		t.Errorf("defaults are written down:\n%s", out)
	}

	// A limit the engine would refuse is refused before it is saved; a
	// backend the page does not know is left as the file has it, and said.
	cfg = readConfig(t, configFile)
	cfg.Engine.MaxPerBackend = map[string]int{"codex": 0}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "engine.max_per_backend.codex: invalid limit: 0") {
		t.Errorf("a backend that may run nothing: %v", err)
	}
	odd := configFile + "engine:\n  max_per_backend:\n    gemini: 2\n"
	cfg = readConfig(t, odd)
	if _, err := ApplyConfig([]byte(odd), *cfg); err == nil || !strings.Contains(err.Error(), "engine.max_per_backend.gemini: unknown backend") {
		t.Errorf("a backend the page does not know: %v", err)
	}
}

func floatOf(n float64) *float64 { return &n }

// oldKeysFile has the implementer's settings under the keys they had before
// version 1.3, beside what only the Principal's Worker reads.
const oldKeysFile = `version: "1.2"

project:
  name: "tennis"
  type: "single-repo"

git:
  integration_branch: "develop"

# Who writes.
worker:
  # Who writes the code: codex or claude-code.
  backend: claude-code
  claude_code:
    model: opus # the big one
    effort: high
    max_turns: 80

review:
  score_threshold: 7

timeouts:
  codex_minutes: 50
  verify_minutes: 15
`

// A file that has the implementer's settings under the keys of before is
// read as it means, and saved with them under agents.implementer: moved as
// `awkit upgrade` moves them, comments and all, with the rest of the file as
// it was. Its version is left to `awkit upgrade`.
func TestConfig_TheKeysOfBefore(t *testing.T) {
	cfg := readConfig(t, oldKeysFile)
	got := cfg.Agents.Implementer
	if got.Backend != "claude-code" || got.Model != "opus" || got.Effort != "high" || got.Minutes == nil || *got.Minutes != 50 || got.USD != nil {
		t.Fatalf("the implementer read = %+v", got)
	}
	out, err := ApplyConfig([]byte(oldKeysFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	const want = `version: "1.2"

project:
  name: "tennis"
  type: "single-repo"

git:
  integration_branch: "develop"

agents:
  implementer:
    # Who writes the code: codex or claude-code.
    backend: claude-code
    model: opus # the big one
    effort: high
    minutes: 50

# Who writes.
worker:
  claude_code:
    max_turns: 80

review:
  score_threshold: 7

timeouts:
  verify_minutes: 15
`
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	// What was written reads the same, and writes the same again.
	again := readConfig(t, string(out))
	if a := again.Agents.Implementer; a.Backend != got.Backend || a.Model != got.Model || a.Effort != got.Effort || a.Minutes == nil || *a.Minutes != 50 {
		t.Errorf("read again = %+v", a)
	}
	if twice, err := ApplyConfig(out, *again); err != nil || string(twice) != want {
		t.Errorf("written again:\n%s\nerr %v", twice, err)
	}
	if renamed, err := renamedIn(t, out); err != nil || len(renamed) != 0 {
		t.Errorf("keys under names of before: %v, %v", renamed, err)
	}

	// A change on the page is a change of the new key.
	cfg.Agents.Implementer.Model, cfg.Agents.Implementer.Minutes = "", intOf(0)
	changed, err := ApplyConfig([]byte(oldKeysFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(changed); !strings.Contains(s, "agents:\n  implementer:\n    # Who writes the code: codex or claude-code.\n    backend: claude-code\n    effort: high\n\n") || strings.Contains(s, "opus") || strings.Contains(s, "minutes: 50") {
		t.Errorf("a model and a time set back to their defaults:\n%s", s)
	}

	// Codex writes: Claude Code's model, which nothing read, is not the
	// implementer's, and is not kept.
	const codex = "version: \"1.2\"\nproject: {name: tennis, type: single-repo}\ngit: {integration_branch: develop}\nworker:\n  backend: codex\n  claude_code:\n    model: opus\n"
	read := readConfig(t, codex)
	if r := read.Agents.Implementer; r.Backend != "codex" || r.Model != "" {
		t.Errorf("a Codex implementer read = %+v", r)
	}
	saved, err := ApplyConfig([]byte(codex), *read)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(saved); !strings.Contains(s, "agents:\n  implementer:\n    backend: codex\n") || strings.Contains(s, "worker:") || strings.Contains(s, "opus") {
		t.Errorf("a Codex implementer saved:\n%s", s)
	}
}

// renamedIn names the keys of a file's text that have another name now.
func renamedIn(t *testing.T, data []byte) ([]config.RenamedKey, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return config.RenamedKeys(path)
}

// The tests written of a change: read as the file has them, written under
// review.jittest with what else the file has there left alone, and taken
// out again when set back to the defaults.
func TestApplyConfig_TheWrittenTests(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Review.Written != (WrittenTests{}) {
		t.Errorf("the written tests of a file without them = %+v", cfg.Review.Written)
	}
	cfg.Review.Written = WrittenTests{Enabled: true, MaxTests: intOf(3), FailurePolicy: " block ", MaxRedo: intOf(0)}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := "review:\n  # The score out of 10 a review has to give.\n  score_threshold: 7\n  merge_strategy: squash\n  jittest:\n    enabled: true\n    max_tests: 3\n    failure_policy: block\n    max_redo: 0\n"; !strings.HasSuffix(string(out), want) {
		t.Errorf("the file does not end in %q:\n%s", want, out)
	}
	back := readConfig(t, string(out))
	if w := back.Review.Written; !w.Enabled || w.MaxTests == nil || *w.MaxTests != 3 || w.FailurePolicy != "block" || w.MaxRedo == nil || *w.MaxRedo != 0 {
		t.Errorf("read back = %+v", w)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil || !loaded.Review.JiTTest.IsEnabled() || loaded.Review.JiTTest.MaxTests != 3 || loaded.Review.JiTTest.FailurePolicy != "block" || loaded.Review.JiTTest.Redos() != 0 {
		t.Errorf("the engine reads %+v, %v", loaded.Review.JiTTest, err)
	}

	// Turned on and nothing else: the one key.
	cfg = readConfig(t, configFile)
	cfg.Review.Written.Enabled = true
	if on, err := ApplyConfig([]byte(configFile), *cfg); err != nil || !strings.HasSuffix(string(on), "  merge_strategy: squash\n  jittest:\n    enabled: true\n") {
		t.Errorf("turned on alone (err %v):\n%s", err, on)
	}

	// What else the file has under jittest stays, with its comment: the
	// keys the Principal's way still reads.
	file := strings.Replace(string(out), "  jittest:\n    enabled: true\n", "  jittest:\n    # The Principal's.\n    model: haiku\n    enabled: true\n", 1)
	back = readConfig(t, file)
	back.Review.Written = WrittenTests{Enabled: true, MaxTests: intOf(0), FailurePolicy: "warn", MaxRedo: intOf(2)}
	if out, err = ApplyConfig([]byte(file), *back); err != nil {
		t.Fatal(err)
	}
	if want := "  jittest:\n    # The Principal's.\n    model: haiku\n    enabled: true\n    failure_policy: warn\n    max_redo: 2\n"; !strings.HasSuffix(string(out), want) {
		t.Errorf("the rest kept:\n%s", out)
	}

	// Turned off: the key goes, and what else is there stays.
	back = readConfig(t, string(out))
	back.Review.Written = WrittenTests{}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if want := "  merge_strategy: squash\n  jittest:\n    # The Principal's.\n    model: haiku\n"; !strings.HasSuffix(string(out), want) {
		t.Errorf("turned off:\n%s", out)
	}
	// Back to the defaults in a file that has nothing else there: the file
	// is as it was.
	cfg = readConfig(t, configFile)
	cfg.Review.Written = WrittenTests{Enabled: true, MaxTests: intOf(3), FailurePolicy: "block", MaxRedo: intOf(1)}
	out, _ = ApplyConfig([]byte(configFile), *cfg)
	back = readConfig(t, string(out))
	back.Review.Written = WrittenTests{}
	if out, err = ApplyConfig(out, *back); err != nil || string(out) != configFile {
		t.Errorf("back to the defaults (err %v):\n%s", err, out)
	}

	// What a run could not use is refused, and the key is named.
	for field, w := range map[string]WrittenTests{
		"review.jittest.failure_policy": {Enabled: true, FailurePolicy: "stop"},
		"review.jittest.max_redo":       {Enabled: true, MaxRedo: intOf(6)},
	} {
		cfg = readConfig(t, configFile)
		cfg.Review.Written = w
		if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%+v: %v", w, err)
		}
	}
	// The number of test files has no limit: a large one is the project's
	// to set.
	cfg = readConfig(t, configFile)
	cfg.Review.Written = WrittenTests{Enabled: true, MaxTests: intOf(200)}
	if many, err := ApplyConfig([]byte(configFile), *cfg); err != nil || !strings.HasSuffix(string(many), "  jittest:\n    enabled: true\n    max_tests: 200\n") {
		t.Errorf("two hundred test files (err %v):\n%s", err, many)
	}
	cfg = readConfig(t, configFile)
	cfg.Review.Written = WrittenTests{MaxRedo: intOf(-1)}
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "review.jittest.max_redo") {
		t.Errorf("a negative number of redos: %v", err)
	}
}

// What the page is told of the written tests: the defaults, the limits and
// the policies.
func TestDefaultsOfConfig_TheWrittenTests(t *testing.T) {
	w := DefaultsOfConfig().Written
	if w.FailurePolicy != "warn" || w.MaxRedo != 1 || w.MaxRedoLimit != 5 || len(w.Policies) != 2 || w.Policies[0] != "warn" || w.Policies[1] != "block" {
		t.Errorf("the written tests' defaults = %+v", w)
	}
}

// The triage: how often a ticket's errors are triaged (engine.triage.max)
// and the agent that is asked (agents.triage), written beside what else is
// there. 0 asks no model, and is kept; left empty it is the default, and
// taken out. What a run would refuse is refused.
func TestApplyConfig_TheTriage(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Engine.Triages != nil || cfg.Agents.Triage != (AgentRole{}) {
		t.Errorf("a file without them: %+v, %+v", cfg.Engine, cfg.Agents.Triage)
	}
	if d := DefaultsOfConfig(); d.Triages != 3 || d.MaxTriages != 10 {
		t.Errorf("the defaults: %d, at most %d", d.Triages, d.MaxTriages)
	}
	two, minutes := 2, 3
	cfg.Engine.Triages = &two
	cfg.Agents.Triage = AgentRole{Backend: "codex", Effort: "low", Minutes: &minutes}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"engine:\n  triage:\n    max: 2\n", "  triage:\n    backend: codex\n    effort: low\n    minutes: 3\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the file has no %q:\n%s", want, out)
		}
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Engine.Triage.Limit() != 2 || loaded.Agents.Triage != (config.AgentRole{Backend: "codex", Effort: "low", Minutes: 3}) {
		t.Errorf("as a run reads it: %+v, %+v", loaded.Engine.Triage, loaded.Agents.Triage)
	}
	back := readConfig(t, string(out))
	if back.Engine.Triages == nil || *back.Engine.Triages != 2 || back.Agents.Triage.Backend != "codex" || back.Agents.Triage.Effort != "low" || *back.Agents.Triage.Minutes != 3 {
		t.Errorf("read back %+v, %+v", back.Engine, back.Agents.Triage)
	}

	// None asked: 0 is written, not taken for the default.
	off := 0
	back.Engine.Triages = &off
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if loaded, err = config.Parse("config.yaml", out); err != nil || !strings.Contains(string(out), "  triage:\n    max: 0\n") || loaded.Engine.Triage.Limit() != 0 {
		t.Errorf("none asked: %v\n%s", err, out)
	}
	// Back to the defaults: both go.
	back = readConfig(t, string(out))
	back.Engine.Triages, back.Agents.Triage = nil, AgentRole{}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "triage") {
		t.Errorf("defaults are written down:\n%s", out)
	}

	// More than a ticket may be triaged, and a triage on a provider there
	// is none of.
	eleven := 11
	cfg = readConfig(t, configFile)
	cfg.Engine.Triages = &eleven
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "engine.triage.max: invalid value: 11") {
		t.Errorf("11 triages: %v", err)
	}
	cfg = readConfig(t, configFile)
	cfg.Agents.Triage.Backend = "nowhere"
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "agents.triage") {
		t.Errorf("a triage on no provider: %v", err)
	}
}

// What the person changed of the triage is kept over what the branch has,
// and what they left is the branch's.
func TestMergeConfig_TheTriage(t *testing.T) {
	two, five := 2, 5
	was := readConfig(t, configFile)
	mine := readConfig(t, configFile)
	mine.Engine.Triages = &five
	theirs := readConfig(t, configFile)
	theirs.Agents.Triage = AgentRole{Backend: "codex"}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil || merged.Engine.Triages == nil || *merged.Engine.Triages != 5 || merged.Agents.Triage.Backend != "codex" {
		t.Errorf("merged %+v, %+v, %v", merged.Engine, merged.Agents.Triage, err)
	}
	// What the person left as it was is the branch's: the count it set since.
	four := 4
	untouched := readConfig(t, configFile)
	theirs.Engine.Triages = &four
	merged, err = mergeConfig(was, untouched, theirs)
	if err != nil || merged.Engine.Triages == nil || *merged.Engine.Triages != 4 || merged.Agents.Triage.Backend != "codex" {
		t.Errorf("the branch's count: %+v, %+v, %v", merged.Engine.Triages, merged.Agents.Triage, err)
	}
	// Mine set the count back to the default, and the role to another
	// backend: nil, not the branch's count; mine, not the branch's role.
	was.Engine.Triages, theirs.Engine.Triages, mine.Engine.Triages = &two, &two, nil
	was.Agents.Triage, theirs.Agents.Triage, mine.Agents.Triage = AgentRole{Backend: "codex"}, AgentRole{Backend: "codex"}, AgentRole{Backend: "agy"}
	merged, err = mergeConfig(was, mine, theirs)
	if err != nil || merged.Engine.Triages != nil || merged.Agents.Triage.Backend != "agy" {
		t.Errorf("set back: %+v, %+v, %v", merged.Engine.Triages, merged.Agents.Triage, err)
	}
}

// The interpreter: the agent that reads a person's plain words as commands
// (agents.interpreter), written after the other roles, beside what else is
// there; left as it is, nothing is written. What a run would refuse is
// refused.
func TestApplyConfig_TheInterpreter(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Agents.Interpreter != (AgentRole{}) {
		t.Errorf("a file without it: %+v", cfg.Agents.Interpreter)
	}
	minutes := 3
	cfg.Agents.Interpreter = AgentRole{Backend: "codex", Model: "gpt-5-mini", Effort: "low", Minutes: &minutes}
	cfg.Agents.Triage = AgentRole{Backend: "agy"}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	// After the triage, as the page shows them.
	if want := "  triage:\n    backend: agy\n  interpreter:\n    backend: codex\n    model: gpt-5-mini\n    effort: low\n    minutes: 3\n"; !strings.Contains(string(out), want) {
		t.Errorf("the file has no %q:\n%s", want, out)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Agents.Interpreter != (config.AgentRole{Backend: "codex", Model: "gpt-5-mini", Effort: "low", Minutes: 3}) || loaded.Agents.Triage.Backend != "agy" {
		t.Errorf("as the workbench reads it: %+v, %+v", loaded.Agents.Interpreter, loaded.Agents.Triage)
	}
	back := readConfig(t, string(out))
	if back.Agents.Interpreter.Backend != "codex" || back.Agents.Interpreter.Model != "gpt-5-mini" || back.Agents.Interpreter.Effort != "low" || *back.Agents.Interpreter.Minutes != 3 {
		t.Errorf("read back %+v", back.Agents.Interpreter)
	}
	// Back to the defaults: it goes, and the triage stays.
	back.Agents.Interpreter = AgentRole{}
	if out, err = ApplyConfig(out, *back); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "interpreter") || !strings.Contains(string(out), "  triage:\n    backend: agy\n") {
		t.Errorf("defaults are written down:\n%s", out)
	}

	// On a provider there is none of, and past its time.
	cfg = readConfig(t, configFile)
	cfg.Agents.Interpreter.Backend = "nowhere"
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "agents.interpreter") {
		t.Errorf("an interpreter on no provider: %v", err)
	}
	sixteen := 16
	cfg = readConfig(t, configFile)
	cfg.Agents.Interpreter.Minutes = &sixteen
	if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), "agents.interpreter") {
		t.Errorf("an interpreter past its time: %v", err)
	}
}

// What the person changed of the interpreter is kept over what the branch
// has, and what they left is the branch's.
func TestMergeConfig_TheInterpreter(t *testing.T) {
	was := readConfig(t, configFile)
	mine := readConfig(t, configFile)
	theirs := readConfig(t, configFile)
	theirs.Agents.Interpreter = AgentRole{Backend: "codex"}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil || merged.Agents.Interpreter.Backend != "codex" {
		t.Errorf("the branch's: %+v, %v", merged.Agents.Interpreter, err)
	}
	mine.Agents.Interpreter = AgentRole{Backend: "agy"}
	merged, err = mergeConfig(was, mine, theirs)
	if err != nil || merged.Agents.Interpreter.Backend != "agy" || merged.Agents.Triage != (AgentRole{}) {
		t.Errorf("mine: %+v, %+v, %v", merged.Agents.Interpreter, merged.Agents.Triage, err)
	}
	// Mine set it back to the default: the default, not the branch's.
	was.Agents.Interpreter, theirs.Agents.Interpreter, mine.Agents.Interpreter = AgentRole{Backend: "codex"}, AgentRole{Backend: "codex"}, AgentRole{}
	merged, err = mergeConfig(was, mine, theirs)
	if err != nil || merged.Agents.Interpreter != (AgentRole{}) {
		t.Errorf("set back: %+v, %v", merged.Agents.Interpreter, err)
	}
}
