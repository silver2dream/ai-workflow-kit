package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// echoModel stands in for a test's own council model.
type echoModel struct{}

func (echoModel) Ask(context.Context, council.Voice, string) (string, error) { return "", nil }

// councilConfig is a project whose configuration names two providers, one
// with a model of its own and one with none.
func councilConfig(t *testing.T) string {
	t.Helper()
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
	return root
}

// everyoneReady takes every provider as one that can be asked, for the test:
// no CLI is on the PATH of CI.
func everyoneReady(t *testing.T) {
	t.Helper()
	saved := providerReady
	t.Cleanup(func() { providerReady = saved })
	providerReady = func(provider.Provider) error { return nil }
}

// providersOf are the names of the providers a council model asks through.
func providersOf(t *testing.T, m council.Model) []string {
	t.Helper()
	asking, ok := m.(council.Asking)
	if !ok {
		t.Fatalf("the model: %#v", m)
	}
	var names []string
	for name, p := range asking.Providers {
		if p.Name() != name {
			t.Errorf("%s is asked through %s", name, p.Name())
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// The council asks the provider its roster names (design.md §5.5, 5.1): on
// the provider's model where the roster names none, refused before the
// meeting when neither names one; the Claude CLI where it names none; a
// test's own model stays.
func TestCouncilModel(t *testing.T) {
	root := councilConfig(t)
	everyoneReady(t)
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
	if got := providersOf(t, m); !slices.Equal(got, []string{"cheap"}) {
		t.Errorf("asked through %q", got)
	}
	if r.Model != "gpt-small" || r.Role("a").Model != "gpt-small" || r.Role("b").Model != "gpt-big" {
		t.Errorf("the voices: %q, %q, %q", r.Model, r.Role("a").Model, r.Role("b").Model)
	}

	if _, err := councilModel(root, roster("provider: bare\n")); err == nil || err.Error() != "provider bare names no model, and the roster names none for the moderator, a: give them a model in the roster, or set providers.bare.model in .ai/config.yaml" {
		t.Errorf("no model anywhere: %v", err)
	}
	if _, err := councilModel(root, roster("provider: bare\nmodel: gpt-mid\n")); err != nil {
		t.Errorf("the roster's model: %v", err)
	}
	if _, err := councilModel(root, roster("provider: nowhere\n")); err == nil || err.Error() != "provider nowhere: the configuration has no provider by that name (providers in .ai/config.yaml), and the moderator, a, b are on it" {
		t.Errorf("a provider there is none of: %v", err)
	}
	// agy is asked as this computer's CLI, on its own model.
	r = roster("provider: agy\n")
	if m, err := councilModel(root, r); err != nil || !slices.Equal(providersOf(t, m), []string{"agy"}) || r.Model != "" || r.Role("b").Model != "gpt-big" {
		t.Errorf("agy: %#v, %v", m, err)
	}
	// On the Claude CLI, no configuration is read: a project may have none.
	for _, head := range []string{"", "provider: claude\n"} {
		if m, err := councilModel(t.TempDir(), roster(head)); err != nil || !slices.Equal(providersOf(t, m), []string{"claude"}) {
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

// Each role may be answered by another (docs/developer/specs/
// council-role-providers): the council asks each provider at the table,
// made once; a role on a provider of the configuration that names no model
// asks on the provider's, not on the roster's; and a provider that cannot be
// asked stops the meeting before it begins, saying for whom.
func TestCouncilModel_EachRoleItsOwn(t *testing.T) {
	root := councilConfig(t)
	roster := func(text string) *council.Roster {
		t.Helper()
		r, err := council.ParseRoster([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mixed := "model: opus\nroles:\n" +
		"  - {id: architect, decides: true, stance: s}\n" +
		"  - {id: security, provider: codex, effort: high, stance: s}\n" +
		"  - {id: business, provider: agy, model: gemini-3-pro, stance: s}\n" +
		"  - {id: analyst, provider: cheap, plans: true, stance: s}\n"

	// Every provider is asked of whether it can be: each once.
	var asked []string
	saved := providerReady
	t.Cleanup(func() { providerReady = saved })
	providerReady = func(p provider.Provider) error {
		asked = append(asked, p.Name())
		return nil
	}
	r := roster(mixed)
	m, err := councilModel(root, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := providersOf(t, m); !slices.Equal(got, []string{"agy", "cheap", "claude", "codex"}) {
		t.Errorf("asked through %q", got)
	}
	if !slices.Equal(asked, []string{"claude", "codex", "agy", "cheap"}) {
		t.Errorf("checked %q", asked)
	}
	for id, want := range map[string]council.Voice{
		"architect": {Provider: "claude", Model: "opus"},
		"security":  {Provider: "codex", Effort: "high"},
		"business":  {Provider: "agy", Model: "gemini-3-pro"},
		"analyst":   {Provider: "cheap", Model: "gpt-small"},
	} {
		want.Who = id
		if got := r.Role(id).Voice(); got != want {
			t.Errorf("%s speaks with %+v, want %+v", id, got, want)
		}
	}
	if r.Voice() != (council.Voice{Who: council.Moderator, Provider: "claude", Model: "opus"}) {
		t.Errorf("the moderator speaks with %+v", r.Voice())
	}
	if got := whoAnswers(r); got != "claude: the moderator, architect; codex: security; agy: business; cheap: analyst" {
		t.Errorf("who answers: %q", got)
	}

	// A role on a provider with no model of its own, and none in the
	// roster, is refused before the meeting.
	if _, err := councilModel(root, roster(strings.Replace(mixed, "provider: cheap", "provider: bare", 1))); err == nil || err.Error() != "provider bare names no model, and the roster names none for analyst: give them a model in the roster, or set providers.bare.model in .ai/config.yaml" {
		t.Errorf("a role on a provider with no model: %v", err)
	}

	// One that cannot be asked stops the meeting, saying for whom.
	providerReady = func(p provider.Provider) error {
		if p.Name() == "codex" {
			return errors.New("the codex CLI is not on the PATH")
		}
		return nil
	}
	if _, err := councilModel(root, roster(mixed)); err == nil || err.Error() != "codex cannot be asked, for security: the codex CLI is not on the PATH" {
		t.Errorf("a provider that cannot be asked: %v", err)
	}
}
