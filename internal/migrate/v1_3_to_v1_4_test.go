package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// The keys only the Principal's workflow read go, with the comments above
// them; the sections that leaves empty go too; everything else, comments and
// order among it, stays.
func TestMigrateV1_3ToV1_4_ThePrincipalsKeys(t *testing.T) {
	after := migrated(t, `version: "1.3"

project:
  name: "demo"

agents:
  implementer:
    backend: codex
  # The kit's subagents.
  builtin: [pr-reviewer, conflict-resolver]
  custom:
    - name: sec-check
      description: Security
      trigger: review_pr

review:
  score_threshold: 7
  jittest:
    enabled: true
    # How long the tests may take.
    timeout_seconds: 300
    failure_policy: block

# When the workflow gives up.
escalation:
  max_review_attempts: 4
  retry_count: 1 # one more try
  retry_delay_seconds: 10

worker:
  codex:
    full_auto: false
  claude_code:
    max_turns: 80
    dangerously_skip_permissions: true
  knowledge_graph: "off"
`)
	want := `version: "1.4"

project:
  name: "demo"

agents:
  implementer:
    backend: codex

review:
  score_threshold: 7
  jittest:
    enabled: true
    failure_policy: block

# When the workflow gives up.
escalation:
  max_review_attempts: 4
  retry_count: 1 # one more try

worker:
  knowledge_graph: "off"
`
	if after != want {
		t.Fatalf("the file after the migration:\n%s\nwant:\n%s", after, want)
	}
}

// What the migration changes of a file, case by case. In every one the file
// is read as before and has no key nothing reads.
func TestMigrateV1_3ToV1_4_Cases(t *testing.T) {
	for _, tc := range []struct {
		name, before string
		// has and lacks are lines the file must and must not have after.
		has, lacks []string
	}{
		{"nothing to take out", "version: \"1.3\"\nproject:\n  name: demo\n",
			[]string{`version: "1.4"`, "project:\n  name: demo\n"}, []string{"agents:", "worker:"}},
		{"the agents section held only the subagents", "version: \"1.3\"\nagents:\n  builtin: [pr-reviewer]\n  custom: []\nreview:\n  score_threshold: 8\n",
			[]string{"review:\n  score_threshold: 8\n"}, []string{"agents:", "builtin", "custom"}},
		{"the worker section held only what the Principal's Worker read", "version: \"1.3\"\nworker:\n  codex: {full_auto: true}\n  claude_code: {max_turns: 50}\n",
			nil, []string{"worker:", "codex", "claude_code", "max_turns"}},
		{"what the worker section still has stays", "version: \"1.3\"\nworker:\n  backend: claude-code\n  claude_code:\n    effort: high\n    max_turns: 50\n",
			[]string{"worker:\n  backend: claude-code\n  claude_code:\n    effort: high\n"}, []string{"max_turns"}},
		{"retry_count stays: the engine reads it", "version: \"1.3\"\nescalation:\n  retry_count: -1\n  retry_delay_seconds: 3\n",
			[]string{"escalation:\n  retry_count: -1\n"}, []string{"retry_delay_seconds"}},
		{"a review with only the tests' time", "version: \"1.3\"\nreview:\n  jittest:\n    timeout_seconds: 60\n",
			nil, []string{"review:", "jittest:", "timeout_seconds"}},
		{"sections with nothing under them", "version: \"1.3\"\nagents:\nworker: {}\nescalation:\n",
			[]string{`version: "1.4"`}, []string{"agents:", "worker:", "escalation:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := migrated(t, tc.before)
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
			is, err := config.Parse("after", []byte(after))
			if err != nil {
				t.Fatalf("the migrated file cannot be read: %v\n%s", err, after)
			}
			if is.Version != "1.4" {
				t.Errorf("version %q", is.Version)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(after), 0o644); err != nil {
				t.Fatal(err)
			}
			if unread, err := config.UnreadKeys(path); err != nil || len(unread) != 0 {
				t.Errorf("keys nothing reads: %v, %v\n%s", unread, err, after)
			}
		})
	}
}

// What a file says is what it says after: the engine reads the same retries,
// the same tests and the same implementer from it.
func TestMigrateV1_3ToV1_4_ReadsTheSame(t *testing.T) {
	before := "version: \"1.3\"\nagents:\n  builtin: [pr-reviewer]\n  implementer: {backend: claude-code, model: opus}\nreview:\n  jittest: {enabled: true, max_tests: 4, timeout_seconds: 30, failure_policy: block}\nescalation: {max_review_attempts: 5, retry_count: 4, retry_delay_seconds: 9}\nworker: {knowledge_graph: \"off\", codex: {full_auto: false}}\n"
	after := migrated(t, before)
	was, err := config.Parse("before", []byte(before))
	if err != nil {
		t.Fatal(err)
	}
	is, err := config.Parse("after", []byte(after))
	if err != nil {
		t.Fatalf("%v\n%s", err, after)
	}
	if was.Implementer() != is.Implementer() || was.Escalation != is.Escalation || was.Worker.KnowledgeGraph != is.Worker.KnowledgeGraph ||
		was.Review.JiTTest.IsEnabled() != is.Review.JiTTest.IsEnabled() || was.Review.JiTTest.MaxTests != is.Review.JiTTest.MaxTests || was.Review.JiTTest.FailurePolicy != is.Review.JiTTest.FailurePolicy {
		t.Errorf("the file reads otherwise after:\n%s", after)
	}
}
