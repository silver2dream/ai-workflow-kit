package generate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func allowOf(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("the settings are not valid JSON: %v\n%s", err, data)
	}
	return settings.Permissions.Allow
}

// A project without local settings is not given them: no session awkit
// starts reads them, and awkit has nothing to put there.
func TestGenerateClaudeSettings_NoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.local.json")
	changed, err := generateClaudeSettings(path)
	if err != nil || changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("the settings' folder was made (err %v)", err)
	}
}

// The local settings are the person's own: Claude Code adds to them every
// time a command is allowed for good. What an earlier awkit added for the
// Principal's workflow and names what is gone (its skill, its two
// subagents) is taken out; everything else stays, in its order. The tools
// it allowed (gh, git and the others) stay too: the person may have allowed
// them, and they name nothing that is gone.
func TestGenerateClaudeSettings_TakesOutWhatIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.local.json")
	own := `{
  "env": {"GOFLAGS": "-mod=mod"},
  "permissions": {
    "deny": ["Bash(rm -rf:*)"],
    "allow": [
      "Bash(make:*)",
      "Skill(principal-workflow)",
      "Task(pr-reviewer)",
      "Bash(gh:*)",
      "Task(conflict-resolver)",
      "Task(sec-check)",
      "Bash(cd backend && go test ./... > out.txt:*)"
    ]
  }
}
`
	if err := os.WriteFile(path, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := generateClaudeSettings(path)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	want := []string{"Bash(make:*)", "Bash(gh:*)", "Task(sec-check)", "Bash(cd backend && go test ./... > out.txt:*)"}
	if got := allowOf(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("allow = %v, want %v", got, want)
	}

	data, _ := os.ReadFile(path)
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if env, _ := settings["env"].(map[string]any); env["GOFLAGS"] != "-mod=mod" {
		t.Errorf("what else the file held is gone: %v", settings)
	}
	if deny, _ := settings["permissions"].(map[string]any)["deny"].([]any); len(deny) != 1 || deny[0] != "Bash(rm -rf:*)" {
		t.Errorf("the deny list is gone: %v", settings["permissions"])
	}
	// A command is written as it is, not with its & and > as escapes.
	if !strings.Contains(string(data), "cd backend && go test ./... > out.txt") {
		t.Errorf("a command was rewritten:\n%s", data)
	}

	// A second time there is nothing to take out, and the file is not
	// touched.
	before, _ := os.ReadFile(path)
	changed, err = generateClaudeSettings(path)
	after, _ := os.ReadFile(path)
	if err != nil || changed || string(before) != string(after) {
		t.Errorf("a second generate: changed = %v, err = %v, the file changed: %v", changed, err, string(before) != string(after))
	}
}

// A file with nothing of awkit's in it is not touched, however it is
// written; a file awkit cannot read is left as it is and reported.
func TestGenerateClaudeSettings_OddFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"no-list.json":      `{"model": "sonnet"}`,
		"null.json":         `null`,
		"allow-object.json": `{"permissions": {"allow": {"odd": true}}}`,
		"compact.json":      `{"permissions":{"allow":["Bash(make:*)"]}}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if changed, err := generateClaudeSettings(path); err != nil || changed {
			t.Errorf("%s: changed = %v, err = %v", name, changed, err)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Errorf("%s was written: %s", name, data)
		}
	}

	broken := filepath.Join(dir, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := generateClaudeSettings(broken)
	if err == nil || changed || !strings.Contains(err.Error(), ".claude/settings.local.json is not valid JSON") || !strings.Contains(err.Error(), "left as it is") {
		t.Errorf("a file that is not JSON: changed = %v, err = %v", changed, err)
	}
	if data, _ := os.ReadFile(broken); string(data) != "{ not json" {
		t.Errorf("a file that is not JSON was written over: %q", data)
	}
}

// Through the generator: a project without local settings is not given
// them; the person's entries survive a generate and the Principal's go; a
// file that cannot be read is a warning, not the end of the generate.
func TestGenerate_KeepsTheLocalSettings(t *testing.T) {
	dir := projectWith(t, strings.Replace(projectWithAMissingRule, "custom: [backend]", "custom: []", 1))
	settings := filepath.Join(dir, ".claude", "settings.local.json")
	if _, err := Generate(Options{StateRoot: dir, Quiet: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Errorf("generate wrote local settings the project did not have (err %v)", err)
	}

	if err := os.WriteFile(settings, []byte(`{"permissions": {"allow": ["Bash(make:*)", "Skill(principal-workflow)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(Options{StateRoot: dir, Quiet: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if allow := allowOf(t, settings); !reflect.DeepEqual(allow, []string{"Bash(make:*)"}) {
		t.Errorf("allow = %v, want the person's entry alone", allow)
	}

	if err := os.WriteFile(settings, []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Generate(Options{StateRoot: dir, Quiet: true})
	if err != nil {
		t.Fatalf("Generate with settings that are not JSON: %v", err)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "not valid JSON") {
		t.Errorf("Warnings = %q, want the one about the settings", result.Warnings)
	}
}

func guardEntries(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks struct {
			PreToolUse []map[string]any `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	return settings.Hooks.PreToolUse
}

// The project's settings hold no session to a tool policy: the hook awkit
// put there before held every session of the project, a person's own among
// them, and stopped them all when the awkit on PATH could not check. It is
// taken out, the person's own hooks stay, and a file with no hook of awkit's
// is not changed for it.
func TestGenerateClaudeSettings_TakesOutTheGuardHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	// The hook an earlier awkit wrote, beside the person's own.
	old := `{"type":"command","command":"awkit guard tool --role principal --protect \"develop\" --protect \"main\"","timeout":30,"onFailure":"block"}`
	own := `{"permissions":{"allow":["Bash(make:*)"]},"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-linter"}]},{"matcher":"*","hooks":[` + old + `]}],"PostToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"my-formatter"}]}]}}`
	if err := os.WriteFile(path, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := generateClaudeSettings(path); err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "awkit guard tool") || !strings.Contains(string(data), "my-linter") || !strings.Contains(string(data), "my-formatter") || !strings.Contains(string(data), "Bash(make:*)") {
		t.Errorf("settings = %s", data)
	}
	if entries := guardEntries(t, path); len(entries) != 1 {
		t.Errorf("PreToolUse = %v, want the person's one", entries)
	}

	// Again: nothing changes.
	if changed, err := generateClaudeSettings(path); err != nil || changed {
		t.Errorf("second run: changed = %v, err = %v", changed, err)
	}

	// The hook alone: the hooks go with it, the permissions stay.
	alone := `{"permissions":{"allow":["Bash(make:*)"]},"hooks":{"PreToolUse":[{"matcher":"*","hooks":[` + old + `]}]}}`
	if err := os.WriteFile(path, []byte(alone), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := generateClaudeSettings(path); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), `"hooks"`) || !strings.Contains(string(data), "Bash(make:*)") {
		t.Errorf("settings = %s", data)
	}
}
