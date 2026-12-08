package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/yamldoc"
	"gopkg.in/yaml.v3"
)

// migratedThrough runs the migrations up to the one to version on a
// configuration, as Run does, and gives what the file holds then: a
// migration's test sees what it did, and not what the ones after it did.
func migratedThrough(t *testing.T, version, before string) string {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(before), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Content) == 0 {
		t.Fatal("an empty configuration")
	}
	at := detectVersion([]byte(before))
	for _, m := range registry {
		if m.FromVersion != at {
			continue
		}
		if err := m.Apply(&doc); err != nil {
			t.Fatalf("migration %s→%s: %v", m.FromVersion, m.ToVersion, err)
		}
		if at = m.ToVersion; at == version {
			break
		}
	}
	if at != version {
		t.Fatalf("the migrations end at %s, not %s", at, version)
	}
	out, err := yamldoc.Encode(&doc, []byte(before), yamldoc.TopLevelKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// migrated runs the migrations on a configuration and gives what the file
// holds after them.
func migrated(t *testing.T, before string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(path, false); err != nil {
		t.Fatalf("Run: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(after)
}

// The settings of who writes the tickets move to agents.implementer, with
// their comments, and the file keeps its order: agents is where worker was.
func TestMigrateV1_2ToV1_3_TheImplementer(t *testing.T) {
	after := migratedThrough(t, "1.3", `version: "1.2"

project:
  name: "demo"

# Who writes.
worker:
  # Who writes the code: codex or claude-code.
  backend: claude-code
  claude_code:
    model: opus # the big one
    effort: high

review:
  score_threshold: 7

timeouts:
  codex_minutes: 45
`)
	want := `version: "1.3"

project:
  name: "demo"

agents:
  # Who writes.
  implementer:
    # Who writes the code: codex or claude-code.
    backend: claude-code
    model: opus # the big one
    effort: high
    minutes: 45

review:
  score_threshold: 7
`
	if after != want {
		t.Fatalf("the file after the migration:\n%s\nwant:\n%s", after, want)
	}
}

// What the move changes of a file, case by case; in every one the
// implementer reads as it did, and no key is left under its old name.
func TestMigrateV1_2ToV1_3_Cases(t *testing.T) {
	for _, tc := range []struct {
		name, before string
		// has and lacks are lines the file must and must not have after.
		has, lacks []string
	}{
		{"nothing to move", "version: \"1.2\"\nproject:\n  name: demo\n",
			[]string{`version: "1.3"`}, []string{"agents:", "worker:"}},
		{"codex writes: Claude Code's names are not Codex's", "version: \"1.2\"\nworker:\n  backend: codex\n  claude_code:\n    model: opus\n    effort: high\n",
			[]string{"agents:", "  implementer:", "    backend: codex"}, []string{"worker:", "model:", "effort:", "claude_code:"}},
		{"no backend named: Codex writes", "version: \"1.2\"\nworker:\n  claude_code:\n    model: opus\n",
			nil, []string{"agents:", "worker:", "model:"}},
		{"what only the Principal's Worker reads stays", "version: \"1.2\"\nworker:\n  backend: claude-code\n  knowledge_graph: off\n  codex:\n    full_auto: false\n  claude_code:\n    model: opus\n    max_turns: 80\n    dangerously_skip_permissions: true\n",
			[]string{"    backend: claude-code", "    model: opus", "worker:", "  knowledge_graph: off", "    full_auto: false", "    max_turns: 80", "    dangerously_skip_permissions: true"}, []string{"  backend: claude-code\n  knowledge_graph"}},
		{"the other timeouts stay", "version: \"1.2\"\ntimeouts:\n  git_seconds: 90\n  codex_minutes: 60\n",
			[]string{"timeouts:", "  git_seconds: 90", "    minutes: 60"}, []string{"codex_minutes"}},
		{"the new key has it: the new value counts", "version: \"1.2\"\nagents:\n  implementer:\n    backend: codex\n    minutes: 20\n  reviewer:\n    model: opus\nworker:\n  backend: claude-code\n  claude_code:\n    model: opus\ntimeouts:\n  codex_minutes: 60\n",
			[]string{"    backend: codex", "    minutes: 20", "  reviewer:"}, []string{"worker:", "claude-code", "codex_minutes", "minutes: 60", "timeouts:"}},
		{"agents is there: the implementer goes first", "version: \"1.2\"\nagents:\n  reviewer:\n    model: opus\nworker:\n  backend: claude-code\n",
			[]string{"agents:\n  implementer:\n    backend: claude-code\n  reviewer:"}, []string{"worker:"}},
		{"the new key has a part: the rest is moved in order", "version: \"1.2\"\nagents:\n  implementer:\n    usd: 2\nworker:\n  backend: claude-code\n  claude_code:\n    effort: high\ntimeouts:\n  codex_minutes: 60\n",
			[]string{"  implementer:\n    backend: claude-code\n    effort: high\n    minutes: 60\n    usd: 2\n"}, []string{"worker:"}},
		{"values that stood for the default are not moved", "version: \"1.2\"\nworker:\n  backend: \"\"\n  claude_code:\n    model: \"\"\ntimeouts:\n  codex_minutes: 0\n",
			nil, []string{"agents:", "worker:", "timeouts:", "minutes"}},
		{"minutes that are no number are not moved", "version: \"1.2\"\nworker:\n  backend: claude-code\ntimeouts:\n  codex_minutes: -5\n",
			[]string{"    backend: claude-code"}, []string{"minutes"}},
		{"a section with nothing under it", "version: \"1.2\"\nworker:\ntimeouts: {}\nagents:\n",
			nil, []string{"implementer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := migratedThrough(t, "1.3", tc.before)
			for _, line := range tc.has {
				if !strings.Contains(after, line) {
					t.Errorf("the file does not have %q:\n%s", line, after)
				}
			}
			for _, line := range tc.lacks {
				if strings.Contains(after, line) {
					t.Errorf("the file has %q:\n%s", line, after)
				}
			}
			was, err := config.Parse("before", []byte(tc.before))
			if err != nil {
				t.Fatal(err)
			}
			is, err := config.Parse("after", []byte(after))
			if err != nil {
				t.Fatalf("the migrated file cannot be read: %v\n%s", err, after)
			}
			if was.Implementer() != is.Implementer() {
				t.Errorf("the implementer was %+v and is %+v:\n%s", was.Implementer(), is.Implementer(), after)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(after), 0o644); err != nil {
				t.Fatal(err)
			}
			if renamed, err := config.RenamedKeys(path); err != nil || len(renamed) != 0 {
				t.Errorf("keys under their old names: %v, %v\n%s", renamed, err, after)
			}
			if is.Version != "1.3" {
				t.Errorf("version %q", is.Version)
			}
		})
	}
}
