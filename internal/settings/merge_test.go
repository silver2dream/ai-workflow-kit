package settings

import (
	"errors"
	"strings"
	"testing"
)

func TestMergeConfig(t *testing.T) {
	was := readConfig(t, configFile)

	// No retries is a change from the default, though both read as zero.
	mine := readConfig(t, configFile)
	mine.Retries.Worker = intOf(0)
	merged, err := mergeConfig(was, mine, readConfig(t, configFile))
	if err != nil || merged.Retries.Worker == nil || *merged.Retries.Worker != 0 {
		t.Errorf("retries = %+v, %v", merged.Retries, err)
	}

	// A repo the person changed that the branch no longer has.
	mine = readConfig(t, configFile)
	mine.Repos[0].Build = "make"
	theirs := readConfig(t, configFile)
	theirs.Repos = []RepoCommands{{Name: "server", Path: "server/"}}
	var conflict *Conflict
	if _, err := mergeConfig(was, mine, theirs); !errors.As(err, &conflict) {
		t.Errorf("err = %v", err)
	}
	// One the person left alone is not.
	mine = readConfig(t, configFile)
	mine.Name = "Arena"
	if merged, err := mergeConfig(was, mine, theirs); err != nil || merged.Name != "Arena" || len(merged.Repos) != 1 || merged.Repos[0].Name != "server" {
		t.Errorf("merged = %+v, %v", merged, err)
	}
}

func TestMergeRoster(t *testing.T) {
	was := readRoster(t, rosterFile)
	// Both made the same change to the roles: no conflict.
	mine, theirs := readRoster(t, rosterFile), readRoster(t, rosterFile)
	mine.Roles[2].Title, theirs.Roles[2].Title = "Critic", "Critic"
	mine.Roles[2].From = "skeptic"
	if _, err := mergeRoster(was, mine, theirs); err != nil {
		t.Errorf("same change: %v", err)
	}
	// A limit set back to its default is a change.
	mine = readRoster(t, rosterFile)
	mine.Limits.Topics = nil
	theirs = readRoster(t, rosterFile)
	if merged, err := mergeRoster(was, mine, theirs); err != nil || merged.Limits.Topics != nil || merged.Limits.Calls == nil {
		t.Errorf("limits = %+v, %v", merged.Limits, err)
	}
}

// Each setting of an agent the person changed is theirs; the others are the
// branch's.
func TestMergeConfig_TheAgents(t *testing.T) {
	was := readConfig(t, configFile)
	mine := readConfig(t, configFile)
	mine.Agents.Reviewer.Model = "opus"
	usd := 3.0
	mine.Agents.Resolver.USD = &usd
	theirs := readConfig(t, configFile)
	theirs.Agents.Reviewer.Minutes = intOf(30)
	theirs.Agents.Resolver.Backend = "claude-code"
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	r, s := merged.Agents.Reviewer, merged.Agents.Resolver
	if r.Model != "opus" || r.Minutes == nil || *r.Minutes != 30 || s.Backend != "claude-code" || s.USD == nil || *s.USD != 3 {
		t.Errorf("merged = %+v %+v", r, s)
	}
	// The tester's are merged as the others'.
	mine.Agents.Tester.Model = "opus"
	theirs.Agents.Tester.Minutes = intOf(40)
	merged, err = mergeConfig(was, mine, theirs)
	if got := merged.Agents.Tester; err != nil || got.Model != "opus" || got.Minutes == nil || *got.Minutes != 40 {
		t.Errorf("the tester merged = %+v, %v", got, err)
	}
	mine.Agents.Tester, theirs.Agents.Tester = AgentRole{}, AgentRole{}
	// Taking a limit out is a change too.
	was.Agents.Reviewer.USD = &usd
	mine = readConfig(t, configFile)
	theirs = readConfig(t, configFile)
	theirs.Agents.Reviewer.USD = &usd
	if merged, _ := mergeConfig(was, mine, theirs); merged.Agents.Reviewer.USD != nil {
		t.Errorf("a limit taken out is put back: %v", *merged.Agents.Reviewer.USD)
	}
	// The implementer is merged setting by setting like the others, and a
	// branch that still has it under the keys of before is read as it means.
	was = readConfig(t, oldKeysFile)
	mine = readConfig(t, oldKeysFile)
	mine.Agents.Implementer.Model = "sonnet"
	theirs = readConfig(t, strings.Replace(oldKeysFile, "codex_minutes: 50", "codex_minutes: 70", 1))
	merged, err = mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if i := merged.Agents.Implementer; i.Backend != "claude-code" || i.Model != "sonnet" || i.Effort != "high" || i.Minutes == nil || *i.Minutes != 70 {
		t.Errorf("the implementer merged = %+v", i)
	}
}

// The high-risk settings are merged one by one: the paths as one setting,
// the threshold as a number.
func TestMergeConfig_HighRisk(t *testing.T) {
	was := readConfig(t, configFile)
	was.HighRisk = HighRisk{Paths: []string{"billing/**"}}
	// Mine changed the paths; theirs the threshold, and the paths too.
	mine := readConfig(t, configFile)
	mine.HighRisk = HighRisk{Paths: []string{"billing/**", "infra/**"}}
	theirs := readConfig(t, configFile)
	theirs.HighRisk = HighRisk{Paths: []string{"money/**"}, DeleteThreshold: intOf(8)}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.HighRisk.Paths) != 2 || merged.HighRisk.Paths[1] != "infra/**" || merged.HighRisk.DeleteThreshold == nil || *merged.HighRisk.DeleteThreshold != 8 {
		t.Errorf("merged = %+v", merged.HighRisk)
	}
	// Paths mine only wrote another way (a space, an empty line) are not
	// changed: theirs stay. A threshold mine changed is mine.
	mine = readConfig(t, configFile)
	mine.HighRisk = HighRisk{Paths: []string{" billing/** ", ""}, DeleteThreshold: intOf(3)}
	merged, _ = mergeConfig(was, mine, theirs)
	if len(merged.HighRisk.Paths) != 1 || merged.HighRisk.Paths[0] != "money/**" || *merged.HighRisk.DeleteThreshold != 3 {
		t.Errorf("merged = %+v", merged.HighRisk)
	}
}

// The rest of the guardrails are merged setting by setting: what the person
// changed, over what the branch has; a list, and the policy, by what they
// read once trimmed.
func TestMergeConfig_Guardrails(t *testing.T) {
	low, high := 0.6, 0.9
	was := readConfig(t, configFile)
	was.Guardrails = Guardrails{
		Injection:  Injection{Classifier: "judge"},
		Moderation: Moderation{Paths: []string{"text/**"}, Policy: "No gore."},
		Egress:     Egress{Sources: []string{"npm.example.com"}},
	}
	// Mine changed the threshold, the action, the reader and the sources;
	// theirs the classifier, the paths, the policy and the module hosts.
	mine := readConfig(t, configFile)
	mine.Guardrails = was.Guardrails
	mine.Guardrails.Injection.Threshold = &low
	mine.Guardrails.Moderation.Action = "block"
	mine.Guardrails.PersonalData.Reader = "off"
	mine.Guardrails.Egress.Sources = []string{"npm.example.com", "pypi.example.com"}
	theirs := readConfig(t, configFile)
	theirs.Guardrails = Guardrails{
		Injection:  Injection{Classifier: "off", Threshold: &high},
		Moderation: Moderation{Paths: []string{"copy/**"}, Policy: "No gore, no slurs."},
		Egress:     Egress{Sources: []string{"npm.example.com"}, ModuleHosts: []string{"go.example.com"}},
	}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	g := merged.Guardrails
	if g.Injection.Classifier != "off" || *g.Injection.Threshold != 0.6 || g.Moderation.Action != "block" || g.Moderation.Paths[0] != "copy/**" || g.Moderation.Policy != "No gore, no slurs." ||
		g.PersonalData.Reader != "off" || len(g.Egress.Sources) != 2 || len(g.Egress.ModuleHosts) != 1 {
		t.Errorf("merged = %+v", g)
	}
	// What mine only wrote another way is not a change: theirs stay.
	mine = readConfig(t, configFile)
	mine.Guardrails = was.Guardrails
	mine.Guardrails.Moderation.Paths = []string{" text/** ", ""}
	mine.Guardrails.Moderation.Policy = "No gore.\r\n\r\n"
	merged, _ = mergeConfig(was, mine, theirs)
	if g := merged.Guardrails.Moderation; g.Paths[0] != "copy/**" || g.Policy != "No gore, no slurs." {
		t.Errorf("merged = %+v", g)
	}
	// A threshold mine took back to the default is mine.
	was.Guardrails.Injection.Threshold = &high
	mine = readConfig(t, configFile)
	mine.Guardrails = was.Guardrails
	mine.Guardrails.Injection.Threshold = nil
	if merged, _ = mergeConfig(was, mine, theirs); merged.Guardrails.Injection.Threshold != nil {
		t.Errorf("the threshold taken back = %v", *merged.Guardrails.Injection.Threshold)
	}
}

// How much the engine does at once is merged number by number, backend by
// backend: what the person changed, over what the branch has.
// The budget and the anomaly rules: what the person changed, over what the
// branch has; an anomaly rule turned off is a change from its default.
func TestMergeConfig_TheBudgetAndTheAnomalies(t *testing.T) {
	two, five, zero, three := 2.0, 5.0, 0, 3
	was := readConfig(t, configFile)
	was.Engine.Budget.LaneUSD = &two
	mine := readConfig(t, configFile)
	mine.Engine.Budget.LaneUSD = &five
	mine.Engine.Anomalies.Rounds = &zero
	theirs := readConfig(t, configFile)
	theirs.Engine.Budget.LaneUSD = &two
	theirs.Engine.Budget.RunUSD = &five
	theirs.Engine.Anomalies.Repeated = &three
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	b, a := merged.Engine.Budget, merged.Engine.Anomalies
	if b.LaneUSD == nil || *b.LaneUSD != 5 || b.RunUSD == nil || *b.RunUSD != 5 || a.Rounds == nil || *a.Rounds != 0 || a.Repeated == nil || *a.Repeated != 3 {
		t.Errorf("merged %+v %+v", b, a)
	}
	// Mine set it back to the default: nil, not the branch's value.
	was.Engine.Anomalies.Rounds = &three
	mine.Engine.Anomalies.Rounds = nil
	theirs.Engine.Anomalies.Rounds = &three
	merged, _ = mergeConfig(was, mine, theirs)
	if merged.Engine.Anomalies.Rounds != nil {
		t.Errorf("set back to the default: %v", *merged.Engine.Anomalies.Rounds)
	}
}

func TestMergeConfig_TheEngine(t *testing.T) {
	was := readConfig(t, configFile)
	was.Engine.MaxPerBackend = map[string]int{"codex": 2, "claude-code": 1}
	mine := readConfig(t, configFile)
	mine.Engine = Engine{MaxParallel: intOf(4), MaxPerBackend: map[string]int{"codex": 3, "claude-code": 1}}
	theirs := readConfig(t, configFile)
	theirs.Engine = Engine{MaxParallel: intOf(2), MaxPerBackend: map[string]int{"codex": 2}}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	// Mine changed the number and codex; theirs took claude-code out.
	if merged.Engine.MaxParallel == nil || *merged.Engine.MaxParallel != 4 || len(merged.Engine.MaxPerBackend) != 1 || merged.Engine.MaxPerBackend["codex"] != 3 {
		t.Errorf("merged = %+v %v", merged.Engine, merged.Engine.MaxPerBackend)
	}
	// What only theirs changed is theirs; a limit only mine took out goes.
	mine = readConfig(t, configFile)
	mine.Engine.MaxPerBackend = map[string]int{"codex": 2}
	theirs = readConfig(t, configFile)
	theirs.Engine = Engine{MaxParallel: intOf(5), MaxPerBackend: map[string]int{"codex": 2, "claude-code": 1}}
	merged, _ = mergeConfig(was, mine, theirs)
	if *merged.Engine.MaxParallel != 5 || len(merged.Engine.MaxPerBackend) != 1 || merged.Engine.MaxPerBackend["codex"] != 2 {
		t.Errorf("merged = %+v %v", merged.Engine, merged.Engine.MaxPerBackend)
	}
}

// The written tests are merged key by key: what the person changed is
// theirs, the rest is the branch's.
func TestMergeConfig_TheWrittenTests(t *testing.T) {
	base := func() *Config { return readConfig(t, configFile) }
	was, mine, theirs := base(), base(), base()
	mine.Review.Written.Enabled = true
	mine.Review.Written.MaxRedo = intOf(0)
	theirs.Review.Written.MaxTests = intOf(8)
	theirs.Review.Written.FailurePolicy = "block"
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if w := merged.Review.Written; !w.Enabled || w.MaxTests == nil || *w.MaxTests != 8 || w.FailurePolicy != "block" || w.MaxRedo == nil || *w.MaxRedo != 0 {
		t.Errorf("merged = %+v", w)
	}
	// The other way: the branch turned them on, the person changed the rest.
	was, mine, theirs = base(), base(), base()
	theirs.Review.Written.Enabled = true
	theirs.Review.Written.MaxRedo = intOf(3)
	mine.Review.Written.MaxTests = intOf(2)
	mine.Review.Written.FailurePolicy = "block"
	if merged, err = mergeConfig(was, mine, theirs); err != nil {
		t.Fatal(err)
	}
	if w := merged.Review.Written; !w.Enabled || *w.MaxTests != 2 || w.FailurePolicy != "block" || *w.MaxRedo != 3 {
		t.Errorf("merged the other way = %+v", w)
	}
	// A person who turned them off, where the branch still has them on.
	was.Review.Written.Enabled, theirs.Review.Written.Enabled, mine.Review.Written.Enabled = true, true, false
	if merged, err = mergeConfig(was, mine, theirs); err != nil || merged.Review.Written.Enabled {
		t.Errorf("turned off by the person = %+v, %v", merged.Review.Written, err)
	}
}
