package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
)

// echoModel stands in for a test's own council model.
type echoModel struct{}

func (echoModel) Ask(context.Context, council.Voice, string) (string, error) { return "", nil }

// The council asks the provider its roster names (design.md §5.5, 5.1): on
// the provider's model where the roster names none, refused before the
// meeting when neither names one; the Claude CLI where it names none; a
// test's own model stays.
func TestCouncilModel(t *testing.T) {
	root := t.TempDir()
	data := "version: \"1.3\"\nproject: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root, language: go}]\ngit: {integration_branch: develop}\n" +
		"providers:\n  cheap: {api: openai, base_url: \"https://api.example.com/v1\", key_env: AWKIT_TEST_CHEAP_KEY, model: gpt-small}\n" +
		"  bare: {api: openai, base_url: \"https://api.example.com/v1\", key_env: AWKIT_TEST_CHEAP_KEY}\n"
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ai", "config.yaml"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	roster := func(head string) *council.Roster {
		t.Helper()
		r, err := council.ParseRoster([]byte(head + "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, model: gpt-big, stance: s}\n"))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := roster("provider: cheap\n")
	m, err := councilModel(root, r)
	if err != nil {
		t.Fatal(err)
	}
	if asking, ok := m.(council.Asking); !ok || asking.Provider.Name() != "cheap" {
		t.Errorf("the model: %#v", m)
	}
	if r.Model != "gpt-small" || r.Role("a").Model != "gpt-small" || r.Role("b").Model != "gpt-big" {
		t.Errorf("the voices: %q, %q, %q", r.Model, r.Role("a").Model, r.Role("b").Model)
	}

	if _, err := councilModel(root, roster("provider: bare\n")); err == nil || err.Error() != "provider bare names no model, and the roster names none for the moderator, a: set the roster's model, or providers.bare.model in .ai/config.yaml" {
		t.Errorf("no model anywhere: %v", err)
	}
	if _, err := councilModel(root, roster("provider: bare\nmodel: gpt-mid\n")); err != nil {
		t.Errorf("the roster's model: %v", err)
	}
	if _, err := councilModel(root, roster("provider: nowhere\n")); err == nil || err.Error() != "provider nowhere: the configuration has no provider by that name (providers in .ai/config.yaml)" {
		t.Errorf("a provider there is none of: %v", err)
	}
	// agy is asked as this computer's CLI, on its own model.
	r = roster("provider: agy\n")
	if m, err := councilModel(root, r); err != nil || m.(council.Asking).Provider.Name() != "agy" || r.Model != "" || r.Role("b").Model != "gpt-big" {
		t.Errorf("agy: %#v, %v", m, err)
	}
	for _, head := range []string{"", "provider: claude\n"} {
		if m, err := councilModel(root, roster(head)); err != nil || m != (council.ClaudeCLI{}) {
			t.Errorf("%q: %#v, %v", head, m, err)
		}
	}
	if _, err := councilModel(t.TempDir(), roster("provider: cheap\n")); err == nil || !strings.Contains(err.Error(), "provider cheap: .ai/config.yaml cannot be read") {
		t.Errorf("no configuration: %v", err)
	}

	saved := planModel
	t.Cleanup(func() { planModel = saved })
	planModel = echoModel{}
	if m, err := councilModel(root, roster("provider: cheap\n")); err != nil || m != (echoModel{}) {
		t.Errorf("a test's model: %#v, %v", m, err)
	}
}
