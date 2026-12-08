package worker

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	evtrace "github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// blockTicket is a ticket as it is written today: its block says what the
// workflow needs to know, and sets no flag.
const blockTicket = "## Summary\nAdd a health endpoint.\n\n```yaml awk-ticket\nschema: 2\nrepo: backend\ndepends_on: [3]\npaths: [backend/health/**]\nrisk: low\nseverity: P1\n```\n"

// schemaV1Ticket is a ticket of the block before it had paths and risk.
const schemaV1Ticket = "## Summary\nAdd a health endpoint.\n\n```yaml awk-ticket\nschema: 1\nrepo: backend\ndepends_on: [3]\nseverity: P1\n```\n"

func TestReadTicketMetadata_ReadsTheBlock(t *testing.T) {
	body := "## Summary\nCut the release.\n\n```yaml awk-ticket\nschema: 1\nrepo: root\nseverity: P0\nrelease: true\n" +
		"allow_parent_changes: true\nallow_script_changes: true\nallow_secrets: true\n```\n"

	meta, err := ReadTicketMetadata(body)

	if err != nil {
		t.Fatalf("ReadTicketMetadata: %v", err)
	}
	want := &TicketMetadata{Schema: 1, Repo: "root", Severity: "P0", Release: true, AllowParentChanges: true, AllowScriptChanges: true, AllowSecrets: true}
	if !reflect.DeepEqual(meta, want) {
		t.Errorf("meta = %+v, want %+v", meta, want)
	}
}

// With a block, the block is all there is: prose that used to set a repo or a
// flag sets nothing.
func TestReadTicketMetadata_ProseCannotSetAFlag(t *testing.T) {
	body := blockTicket + `
- **Repo**: frontend
- **Severity**: P0
- **Release**: true
- allow_script_changes: true
- allow_secrets: true
- allow_parent_changes: true
- script_whitelist: CLAUDE.md
- secret_patterns: nothing

## Constraints
- allow-parent-changes
- allow-script-changes
- allow-secrets
`

	meta, err := ReadTicketMetadata(body)

	if err != nil {
		t.Fatalf("ReadTicketMetadata: %v", err)
	}
	if want := (&TicketMetadata{Schema: 2, Repo: "backend", Severity: "P1", Paths: []string{"backend/health/**"}}); !reflect.DeepEqual(meta, want) {
		t.Errorf("meta = %+v, want only what the block says: %+v", meta, want)
	}
}

// A block that cannot be used is an error. The prose around it is complete,
// and is not read in its place.
func TestReadTicketMetadata_BlockThatCannotBeUsed(t *testing.T) {
	prose := "# [fix] something\n\n- **Repo**: backend\n\n## Constraints\n- allow-script-changes\n\n"
	tests := []struct {
		name, block, wantInError string
	}{
		{"unknown field", "```yaml awk-ticket\nschema: 1\nrepo: backend\nallow_everything: true\n```\n", `unknown field "allow_everything"`},
		{"no repo", "```yaml awk-ticket\nschema: 1\n```\n", "repo is missing"},
		{"not closed", "```yaml awk-ticket\nschema: 1\nrepo: backend\n", "is not closed"},
		{"two blocks", strings.Repeat("```yaml awk-ticket\nschema: 1\nrepo: backend\n```\n\n", 2), "2 awk-ticket blocks"},
		{"the info string misspelt", "```yml awk-ticket\nschema: 1\nrepo: backend\n```\n", `marked "yml awk-ticket"`},
	}
	for _, tt := range tests {
		meta, err := ReadTicketMetadata(prose + tt.block)
		if err == nil || !strings.Contains(err.Error(), tt.wantInError) {
			t.Errorf("%s: error = %v, want it to mention %q", tt.name, err, tt.wantInError)
		}
		if meta != nil {
			t.Errorf("%s: the prose was read instead: %+v", tt.name, meta)
		}
	}
}

func TestReadTicketMetadata_LegacyTicket(t *testing.T) {
	tests := []struct {
		name, body string
		want       *TicketMetadata
	}{
		{
			"what the prose said",
			"# [fix] old ticket\n\n- **Repo**: backend\n- **Severity**: P2\n\n## Constraints\n- allow-script-changes\n- allow-parent-changes\n",
			&TicketMetadata{Legacy: true, Repo: "backend", Severity: "P2", AllowScriptChanges: true, AllowParentChanges: true},
		},
		{
			"a ticket that names no repo is for the root",
			"# [chore] old ticket\n\nJust prose.\n",
			&TicketMetadata{Legacy: true, Repo: "root"},
		},
		{
			"key: value lines have the last word on a flag",
			"- Repo: backend\n- allow_script_changes: false\n- allow_secrets: yes\n- allow_parent_changes: 1\n\n## Constraints\n- allow-script-changes\n",
			&TicketMetadata{Legacy: true, Repo: "backend", AllowSecrets: true, AllowParentChanges: true},
		},
		{
			"a release said with yes",
			"- Repo: root\n- Release: yes\n",
			&TicketMetadata{Legacy: true, Repo: "root", Release: true},
		},
		{
			"a release said in bold",
			"- **Repo**: root\n- **Release**: true\n",
			&TicketMetadata{Legacy: true, Repo: "root", Release: true},
		},
		{
			"what only a legacy ticket can say",
			"- Repo: backend\n- script_whitelist: CLAUDE.md .ai/config.yaml\n- secret_patterns: sk_live_[a-z]+ tok_[0-9]+\n",
			&TicketMetadata{Legacy: true, Repo: "backend", ScriptWhitelist: "CLAUDE.md .ai/config.yaml", SecretPatterns: []string{"sk_live_[a-z]+", "tok_[0-9]+"}},
		},
	}
	for _, tt := range tests {
		meta, err := ReadTicketMetadata(tt.body)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if !reflect.DeepEqual(meta, tt.want) {
			t.Errorf("%s: meta = %+v, want %+v", tt.name, meta, tt.want)
		}
	}
}

// deprecatedPathEvents returns the deprecated_path events of a session.
func deprecatedPathEvents(t *testing.T, stateRoot, session string) []evtrace.Event {
	t.Helper()
	return eventsOfType(t, stateRoot, session, evtrace.TypeDeprecatedPath)
}

// eventsOfType returns the events of a type a session has.
func eventsOfType(t *testing.T, stateRoot, session, kind string) []evtrace.Event {
	t.Helper()
	file, err := os.Open(filepath.Join(stateRoot, ".ai", "state", "events", session+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var events []evtrace.Event
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event evtrace.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatalf("event %q: %v", scanner.Text(), err)
		}
		if event.Type == kind {
			events = append(events, event)
		}
	}
	return events
}
