package egress

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// With no event stream of its own, the proxy writes to the project's egress
// file, which `awkit events` reads with the run it happened in.
func TestTraceRecorder_TheProjectsEgressFile(t *testing.T) {
	root := t.TempDir()
	r := &TraceRecorder{}
	d := Dispatch{StateRoot: root, Issue: 12}
	r.Connection(d, Connection{Role: "implementer", Host: "registry.npmjs.org", Allowed: true, Requests: 2})
	r.Connection(d, Connection{Role: "implementer", Host: "evil.example", Rule: RuleVersion + "#host", Reason: "not allowed"})
	r.Verdict(d, guard.Verdict{Result: guard.Block, Class: guard.Security, Stage: guard.StageTool, Rule: RuleVersion + "#host", Reason: "not allowed"})
	r.Close()

	events := readEvents(t, filepath.Join(root, ".ai", "state", "events", trace.SessionEgress+".jsonl"))
	if len(events) != 2 {
		t.Fatalf("%d events, want 2", len(events))
	}
	for i, e := range events {
		if e.Component != Component || e.Type != TypeConnection || e.IssueID != 12 {
			t.Fatalf("event %d = %+v", i, e)
		}
	}
	if events[0].Level != trace.LevelInfo || events[1].Level != trace.LevelWarn {
		t.Fatalf("levels %s, %s: a refused connection is a warning", events[0].Level, events[1].Level)
	}
	var c Connection
	data, _ := json.Marshal(events[1].Data)
	json.Unmarshal(data, &c)
	if c.Host != "evil.example" || c.Rule != RuleVersion+"#host" {
		t.Fatalf("data = %s", data)
	}
	guardEvents := readEvents(t, filepath.Join(root, ".ai", "state", "events", trace.SessionGuard+".jsonl"))
	if len(guardEvents) != 1 || guardEvents[0].Type != trace.TypeGuardrailVerdict {
		t.Fatalf("the verdict was not recorded with the others: %+v", guardEvents)
	}
	if !trace.IsSide(trace.SessionEgress) {
		t.Fatal("the egress file is not read with a run's events")
	}
}

func TestTraceRecorder_NoProject(t *testing.T) {
	r := &TraceRecorder{}
	r.Connection(Dispatch{}, Connection{Host: "x"})
	r.Close()
}

func readEvents(t *testing.T, path string) []trace.Event {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var events []trace.Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e trace.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		events = append(events, e)
	}
	return events
}

func TestProjectSpec(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "backend"), 0o755)
	os.WriteFile(filepath.Join(root, "backend", "go.sum"), []byte("go.example.org/lib v1 h1:x=\ngithub.com/a/b v1 h1:y=\n"), 0o644)
	cfg := &config.Config{Repos: []config.Repo{
		{Name: "backend", Path: "backend", Language: "go"},
		{Name: "tools", Path: "tools", Language: "golang"}, // no go.sum: nothing to add
		{Name: "web", Path: "web", Language: "typescript"},
		{Name: "game", Path: "game", Language: "gdscript"}, // no toolchain of awkit's
	}}
	spec := ProjectSpec(root, cfg, Spec{Role: "implementer", ModuleHosts: []string{"go.example.org"}})
	if !slices.Equal(spec.Toolchains, []string{"go", "node"}) {
		t.Fatalf("toolchains = %v", spec.Toolchains)
	}
	if !slices.Equal(spec.ModuleHosts, []string{"go.example.org", "github.com"}) {
		t.Fatalf("module hosts = %v", spec.ModuleHosts)
	}
	if spec.Role != "implementer" {
		t.Fatal("the spec lost what it was given")
	}

	// What the project's configuration adds (guardrails.egress) is added to
	// what the spec was given: a package source of its own, read only, and
	// hosts its Go modules may come from.
	cfg.Guardrails.Egress = config.Egress{Sources: []string{"packages.example.com", "mirror.example.com"}, ModuleHosts: []string{"git.example.com", "go.example.org"}}
	spec = ProjectSpec(root, cfg, Spec{Role: "implementer", Sources: []string{"mirror.example.com"}, ModuleHosts: []string{"go.example.org"}})
	if !slices.Equal(spec.Sources, []string{"mirror.example.com", "packages.example.com"}) {
		t.Fatalf("sources = %v", spec.Sources)
	}
	if !slices.Equal(spec.ModuleHosts, []string{"go.example.org", "git.example.com", "github.com"}) {
		t.Fatalf("module hosts = %v", spec.ModuleHosts)
	}
	policy := PolicyFor(spec)
	rule, ok := policy.rule("packages.example.com")
	if !ok || !slices.Equal(rule.Methods, readOnly) || rule.Login != "" {
		t.Fatalf("the project's package source: %+v, %v", rule, ok)
	}
	if !slices.Contains(policy.ModuleHosts, "git.example.com") {
		t.Fatalf("the policy's module hosts = %v", policy.ModuleHosts)
	}
	if _, ok := policy.rule("other.example.com"); ok {
		t.Fatal("a host the configuration does not name is allowed")
	}
	// The reviewer reads no package source, the project's own neither.
	if _, ok := PolicyFor(ProjectSpec(root, cfg, Spec{Role: "reviewer", Backend: backendClaude})).rule("packages.example.com"); ok {
		t.Fatal("the reviewer may read the project's package source")
	}
}
