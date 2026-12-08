package agent

import (
	"fmt"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// Agents are the settings of the engine's agents, as a project's
// configuration gives them.
type Agents struct {
	Implementer Profile
	Reviewer    Profile
	Resolver    Profile
	// Tester writes the tests review.jittest turns on.
	Tester Profile
	// Judge reads a text with no tools: the guardrails' classifier and the
	// readers of a run's output.
	Judge Profile
	// Triage says what becomes of a lane whose step ended with an error the
	// engine has no move for: it has no tools.
	Triage Profile
	// Interpreter turns a person's plain words into a draft of commands: it
	// has no tools.
	Interpreter Profile
}

// FromConfig gives the engine's agents their settings: the implementer's
// from agents.implementer (and the keys it had before, see
// config.Config.Implementer), and the reviewer's and the resolver's from
// agents.reviewer and agents.resolver on their roles' defaults. Settings
// that go past a role's limits are refused, naming the key. The engine
// starts with these; the settings page and `awkit validate` check with them
// before a run would.
func FromConfig(cfg *config.Config) (Agents, error) {
	a := Agents{Implementer: ImplementerOf(cfg)}
	if err := a.Implementer.check(limits[Implementer]); err != nil {
		return Agents{}, fmt.Errorf("agents.implementer%s: %w", earlierKeys(cfg), err)
	}
	var err error
	if a.Reviewer, err = Resolve(Reviewer, a.Implementer, OverrideOf(cfg.Agents.Reviewer)); err != nil {
		return Agents{}, fmt.Errorf("agents.reviewer: %w", err)
	}
	if a.Resolver, err = Resolve(Resolver, a.Implementer, OverrideOf(cfg.Agents.Resolver)); err != nil {
		return Agents{}, fmt.Errorf("agents.resolver: %w", err)
	}
	if a.Tester, err = Resolve(Tester, a.Implementer, TesterOverride(cfg)); err != nil {
		return Agents{}, fmt.Errorf("agents.tester: %w", err)
	}
	if a.Judge, err = Resolve(Judge, a.Implementer, JudgeOverride(cfg, a.Reviewer)); err != nil {
		return Agents{}, fmt.Errorf("agents.judge: %w", err)
	}
	if b := a.Judge.Backend; !IsCLI(b) && !cfg.IsProvider(b) {
		return Agents{}, fmt.Errorf("agents.judge: no provider %q: the configuration's providers name none by that name", b)
	}
	if a.Triage, err = Resolve(Triage, a.Implementer, TriageOverride(cfg, a.Reviewer)); err != nil {
		return Agents{}, fmt.Errorf("agents.triage: %w", err)
	}
	if b := a.Triage.Backend; !IsCLI(b) && !cfg.IsProvider(b) {
		return Agents{}, fmt.Errorf("agents.triage: no provider %q: the configuration's providers name none by that name", b)
	}
	if a.Interpreter, err = Resolve(Interpreter, a.Implementer, InterpreterOverride(cfg, a.Reviewer)); err != nil {
		return Agents{}, fmt.Errorf("agents.interpreter: %w", err)
	}
	if b := a.Interpreter.Backend; !IsCLI(b) && !cfg.IsProvider(b) {
		return Agents{}, fmt.Errorf("agents.interpreter: no provider %q: the configuration's providers name none by that name", b)
	}
	return a, nil
}

// InterpreterOverride is the interpreter's settings as the configuration
// gives them (agents.interpreter). As the judge and the triage, one that
// names no backend runs on the reviewer's.
func InterpreterOverride(cfg *config.Config, reviewer Profile) Override {
	o := OverrideOf(cfg.Agents.Interpreter)
	if o.Backend == "" {
		o.Backend = reviewer.Backend
	}
	return o
}

// TriageOverride is the triage's settings as the configuration gives them
// (agents.triage). As the judge, a triage that names no backend runs on the
// reviewer's: a project that uses one agent CLI alone is not asked to sign
// in to another for it.
func TriageOverride(cfg *config.Config, reviewer Profile) Override {
	o := OverrideOf(cfg.Agents.Triage)
	if o.Backend == "" {
		o.Backend = reviewer.Backend
	}
	return o
}

// JudgeOverride is the judge's settings as the configuration gives them
// (agents.judge). A judge that names no backend runs on the reviewer's: a
// project that uses one agent CLI alone is not asked to sign in to another
// for its judge, and on a backend that is not the role's default it runs
// that backend's own model.
func JudgeOverride(cfg *config.Config, reviewer Profile) Override {
	o := OverrideOf(cfg.Agents.Judge)
	if o.Backend == "" {
		o.Backend = reviewer.Backend
	}
	return o
}

// TesterOverride is the tester's settings as the configuration gives them.
// The model of the tests' earlier setting, review.jittest.model (a model of
// Claude Code's), is read where agents.tester names none and the tester
// runs on Claude Code.
func TesterOverride(cfg *config.Config) Override {
	o := OverrideOf(cfg.Agents.Tester)
	if o.Model == "" && (o.Backend == "" || o.Backend == ClaudeCode) {
		o.Model = cfg.Review.JiTTest.Model
	}
	return o
}

// ImplementerOf is the implementer's settings as the configuration gives
// them, unchecked: the roles that follow it read its backend, model and
// effort from here.
func ImplementerOf(cfg *config.Config) Profile {
	r := cfg.Implementer()
	return Defaults(Implementer, Profile{Backend: r.Backend, Model: r.Model, Effort: r.Effort, Minutes: r.Minutes, USD: r.USD})
}

// earlierKeys says, for an error, where a setting agents.implementer leaves
// out is read from: the value that is refused may be one of those.
func earlierKeys(cfg *config.Config) string {
	r := cfg.Agents.Implementer
	var from []string
	if r.Backend == "" {
		from = append(from, "worker.backend")
	}
	if r.Model == "" || r.Effort == "" {
		from = append(from, "worker.claude_code")
	}
	if r.Minutes == 0 {
		from = append(from, "timeouts.codex_minutes")
	}
	if len(from) == 0 {
		return ""
	}
	return " (what it leaves out is read from " + strings.Join(from, ", ") + ")"
}

// OverrideOf is a role's settings as the configuration gives them.
func OverrideOf(r config.AgentRole) Override {
	return Override{Backend: r.Backend, Model: r.Model, Effort: r.Effort, Minutes: r.Minutes, USD: r.USD}
}

// MaxMinutes is how long one run of a role may be set to take; 0 for a role
// that is not one.
func MaxMinutes(role Role) int {
	return limits[role].maxMinutes
}

// CodexEfforts are the reasoning efforts codex takes.
func CodexEfforts() []string {
	return append([]string(nil), codexEfforts...)
}
