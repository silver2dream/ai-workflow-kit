package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The implementer's settings are agents.implementer's, and each one the
// file leaves out is the one of the key that held it before.
func TestImplementer(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		want       AgentRole
	}{
		{"nothing said: Codex writes for 30 minutes", "version: \"1.3\"\n",
			AgentRole{Backend: "codex", Minutes: 30}},
		{"the new key", "agents:\n  implementer: {backend: claude-code, model: opus, effort: high, minutes: 45, usd: 2.5}\n",
			AgentRole{Backend: "claude-code", Model: "opus", Effort: "high", Minutes: 45, USD: 2.5}},
		{"Claude Code is sonnet when no model is named", "agents:\n  implementer: {backend: claude-code}\n",
			AgentRole{Backend: "claude-code", Model: "sonnet", Minutes: 30}},
		{"Codex has a model and an effort of its own", "agents:\n  implementer: {backend: codex, model: gpt-5-codex, effort: low}\n",
			AgentRole{Backend: "codex", Model: "gpt-5-codex", Effort: "low", Minutes: 30}},
		{"the keys of before", "worker:\n  backend: claude-code\n  claude_code: {model: opus, effort: xhigh}\ntimeouts: {codex_minutes: 50}\n",
			AgentRole{Backend: "claude-code", Model: "opus", Effort: "xhigh", Minutes: 50}},
		{"Claude Code's names are not Codex's", "worker:\n  backend: codex\n  claude_code: {model: opus, effort: xhigh}\n",
			AgentRole{Backend: "codex", Minutes: 30}},
		{"each setting by itself: one new key does not undo the others", "agents:\n  implementer: {minutes: 90}\nworker:\n  backend: claude-code\n  claude_code: {model: opus, effort: low}\ntimeouts: {codex_minutes: 50}\n",
			AgentRole{Backend: "claude-code", Model: "opus", Effort: "low", Minutes: 90}},
		{"both: the new one counts", "agents:\n  implementer: {backend: codex, model: gpt-5-codex, minutes: 20}\nworker:\n  backend: claude-code\n  claude_code: {model: opus, effort: low}\ntimeouts: {codex_minutes: 50}\n",
			AgentRole{Backend: "codex", Model: "gpt-5-codex", Minutes: 20}},
		{"a new backend, Claude Code's model of before", "agents:\n  implementer: {backend: claude-code}\nworker:\n  backend: codex\n  claude_code: {model: opus, effort: low}\n",
			AgentRole{Backend: "claude-code", Model: "opus", Effort: "low", Minutes: 30}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse("config.yaml", []byte(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Implementer(); got != tc.want {
				t.Errorf("Implementer() = %+v, want %+v", got, tc.want)
			}
		})
	}
	// A configuration that was not read from a file, as a test makes one.
	if got := (&Config{}).Implementer(); got != (AgentRole{Backend: "codex", Minutes: 30}) {
		t.Errorf("of no file: %+v", got)
	}
	if got := (&Config{Worker: Worker{Backend: "claude-code"}}).Implementer(); got != (AgentRole{Backend: "claude-code", Model: "sonnet", Minutes: 30}) {
		t.Errorf("of a worker alone: %+v", got)
	}
}

// The keys that have another name now are named with it and their line, in
// the order of the file; a file that has none of them names none.
func TestRenamedKeys(t *testing.T) {
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	got, err := RenamedKeys(write(`version: "1.2"
timeouts:
  git_seconds: 90
  codex_minutes: 45
worker:
  backend: codex
  knowledge_graph: off
  codex: {full_auto: false}
  claude_code:
    effort: high
    max_turns: 80
    model: opus
`))
	want := []RenamedKey{
		{Old: "timeouts.codex_minutes", New: "agents.implementer.minutes", Line: 4},
		{Old: "worker.backend", New: "agents.implementer.backend", Line: 6},
		{Old: "worker.claude_code.effort", New: "agents.implementer.effort", Line: 10},
		{Old: "worker.claude_code.model", New: "agents.implementer.model", Line: 12},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("RenamedKeys = %+v, %v\nwant %+v", got, err, want)
	}
	if said := got[0].String(); said != "timeouts.codex_minutes (line 4) is now agents.implementer.minutes" {
		t.Errorf("as it is said: %q", said)
	}

	for name, text := range map[string]string{
		"the new keys":        "version: \"1.3\"\nagents:\n  implementer: {backend: codex, minutes: 20}\nworker:\n  knowledge_graph: off\n  claude_code: {max_turns: 9}\ntimeouts: {git_seconds: 1}\n",
		"an empty file":       "",
		"a section left open": "worker:\ntimeouts:\n",
		"a list for a file":   "- a\n- b\n",
	} {
		if got, err := RenamedKeys(write(text)); err != nil || len(got) != 0 {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if _, err := RenamedKeys(filepath.Join(t.TempDir(), "none.yaml")); !os.IsNotExist(err) {
		t.Errorf("a file that is not there: %v", err)
	}
	if _, err := RenamedKeys(write("worker: [\n")); err == nil {
		t.Error("a file that is not YAML is no error")
	}
}
