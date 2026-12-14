package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// `awkit validate` names the keys of the configuration that nothing reads:
// the ones an earlier awkit wrote and no longer uses, and the ones that are
// misspelt. The file is valid all the same; the list is for whoever set one
// of them and takes it to be in force (a trigger that was to ask for a person
// on anything that mentions security, say). A label under another name is an
// error, because half of the workflow writes the name it knows.
func TestCmdValidate_NamesTheKeysNothingReads(t *testing.T) {
	dir := t.TempDir()
	file := layout.Config(dir)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	const valid = "version: \"1.2\"\nproject: {name: demo, type: single-repo}\nrepos:\n  - {name: root, path: ./}\ngit: {integration_branch: main}\n"
	validate := func(content string) (int, string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		code := -1
		out := captureStdout(t, func() { code = cmdValidate([]string{"--config", file}) })
		return code, out
	}

	if code, out := validate(valid); code != 0 || !strings.Contains(out, "Configuration is valid") || strings.Contains(out, "read by nothing") {
		t.Errorf("a file with no key too many: validate = %d\n%s", code, out)
	}

	code, out := validate(valid + "escalation:\n  triggers:\n    - {pattern: security, action: require_human_approval}\n  retry_count: 1\nreveiw: {score_threshold: 9}\n")
	for _, want := range []string{
		"Configuration is valid",
		"2 keys of the configuration are read by nothing, and change nothing:\n  - escalation.triggers (line 7)\n  - reveiw (line 10)\n",
		"Delete them, or correct the spelling.",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("two keys nothing reads: validate = %d, without %q\n%s", code, want, out)
		}
	}

	if code, out := validate(valid + "audit: {}\n"); code != 0 || !strings.Contains(out, "1 key of the configuration is read by nothing, and changes nothing:\n  - audit (line 6)\n") {
		t.Errorf("one key nothing reads: validate = %d\n%s", code, out)
	}

	code, out = validate(valid + "github: {labels: {task: todo}}\n")
	if code != 1 || !strings.Contains(out, `github.labels.task: the label cannot be renamed ("todo")`) || strings.Contains(out, "Configuration is valid") {
		t.Errorf("a renamed label: validate = %d\n%s", code, out)
	}

	// The engine's agents, as the engine would take them.
	if code, out := validate(valid); code != 0 || !strings.Contains(out, "The engine's agents: OK") {
		t.Errorf("the default agents: validate = %d\n%s", code, out)
	}
	code, out = validate(valid + "agents:\n  reviewer: {minutes: 500}\n")
	if code != 1 || !strings.Contains(out, "The engine's agents: agents.reviewer: the reviewer's time limit is 500 minutes") || strings.Contains(out, "Configuration is valid") {
		t.Errorf("a reviewer past its limit: validate = %d\n%s", code, out)
	}
	code, out = validate(valid + "timeouts: {codex_minutes: 300}\n")
	if code != 1 || !strings.Contains(out, "The engine's agents: agents.implementer (what it leaves out is read from worker.backend, worker.claude_code, timeouts.codex_minutes): the implementer's time limit is 300 minutes: it must be 1 to 240") {
		t.Errorf("an implementer past its limit, under the key of before: validate = %d\n%s", code, out)
	}

	// The roster is read with the configuration: the provider it names is
	// one of the configuration's, with a model to ask on (design.md §5.5,
	// 5.1).
	const cheap = "providers:\n  cheap: {api: openai, base_url: \"https://api.example.com/v1\", key_env: EXAMPLE_KEY}\n"
	roster := func(head string) {
		t.Helper()
		data := head + "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
		if err := os.WriteFile(layout.Roster(dir), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	roster("provider: cheap\nmodel: gpt-mid\n")
	if code, out := validate(valid + cheap); code != 0 || !strings.Contains(out, "Roster: 2 roles (a decides, b plans)") {
		t.Errorf("a roster on a provider: validate = %d\n%s", code, out)
	}
	roster("provider: cheap\n")
	if code, out := validate(valid + cheap); code != 1 || !strings.Contains(out, ".ai/roster.yaml: provider cheap names no model, and the roster names none for the moderator, a, b: give them a model in the roster, or set providers.cheap.model in .ai/config.yaml") {
		t.Errorf("a roster on a provider with no model: validate = %d\n%s", code, out)
	}
	roster("provider: gone\nmodel: gpt-mid\n")
	if code, out := validate(valid + cheap); code != 1 || !strings.Contains(out, ".ai/roster.yaml: provider gone: the configuration has no provider by that name (providers in .ai/config.yaml), and the moderator, a, b are on it") || strings.Contains(out, "Configuration is valid") {
		t.Errorf("a roster on a provider there is none of: validate = %d\n%s", code, out)
	}
	// A role on a provider of its own is held to it, though the roster is
	// on the Claude CLI (docs/developer/specs/council-role-providers).
	if err := os.WriteFile(layout.Roster(dir), []byte("roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, provider: cheap, plans: true, stance: s}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := validate(valid + cheap); code != 1 || !strings.Contains(out, ".ai/roster.yaml: provider cheap names no model, and the roster names none for b: give them a model in the roster, or set providers.cheap.model in .ai/config.yaml") {
		t.Errorf("a role on a provider with no model: validate = %d\n%s", code, out)
	}
	if err := os.Remove(layout.Roster(dir)); err != nil {
		t.Fatal(err)
	}
}

// `awkit validate` names the keys that have another name now, with the name:
// the file is valid, since they are read where it does not have the new
// key, and `awkit upgrade` moves them.
func TestCmdValidate_NamesTheKeysThatHaveAnotherNameNow(t *testing.T) {
	dir := t.TempDir()
	file := layout.Config(dir)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	const valid = "version: \"1.2\"\nproject: {name: demo, type: single-repo}\nrepos:\n  - {name: root, path: ./}\ngit: {integration_branch: main}\n"
	validate := func(content string) (int, string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		code := -1
		out := captureStdout(t, func() { code = cmdValidate([]string{"--config", file}) })
		return code, out
	}

	code, out := validate(valid + "worker:\n  backend: claude-code\n  claude_code:\n    model: opus\ntimeouts:\n  codex_minutes: 45\n")
	for _, want := range []string{
		"Configuration is valid",
		"3 keys of the configuration have another name now:\n  - worker.backend (line 7) is now agents.implementer.backend\n  - worker.claude_code.model (line 9) is now agents.implementer.model\n  - timeouts.codex_minutes (line 11) is now agents.implementer.minutes\n",
		"They are read where the file does not have the new key; where it has both, the new one counts.\nawkit upgrade moves them.\n",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("three keys under their old names: validate = %d, without %q\n%s", code, want, out)
		}
	}
	if strings.Contains(out, "read by nothing") {
		t.Errorf("a key with another name is said to be read by nothing:\n%s", out)
	}

	if code, out := validate(valid + "worker: {backend: codex}\n"); code != 0 || !strings.Contains(out, "1 key of the configuration has another name now:\n  - worker.backend (line 6) is now agents.implementer.backend\n") {
		t.Errorf("one key under its old name: validate = %d\n%s", code, out)
	}
	if code, out := validate(valid + "agents:\n  implementer: {backend: codex, minutes: 40}\nworker: {knowledge_graph: off}\n"); code != 0 || strings.Contains(out, "another name") {
		t.Errorf("the new keys: validate = %d\n%s", code, out)
	}
}
