package kickoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// providerProject writes a project whose configuration has two providers, the
// roles named in extra, and a roster when roster is not empty.
func providerProject(t *testing.T, extra, roster string) string {
	t.Helper()
	root := t.TempDir()
	cfg := "version: \"1.3\"\nproject: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root, language: go}]\ngit: {integration_branch: develop}\n" +
		"providers:\n" +
		"  cheap: {api: openai, base_url: \"https://api.example.com/v1\", key_env: CHEAP_KEY, model: gpt-small}\n" +
		"  local: {api: openai, base_url: \"http://localhost:11434/v1\", key_env: LOCAL_KEY, model: qwen}\n" + extra
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Config(root), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if roster != "" {
		if err := os.WriteFile(layout.Roster(root), []byte(roster), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// reaching stands in for asking each provider whether it answers: the
// providers named in refused do not.
func reaching(t *testing.T, refused map[string]error) *[]string {
	t.Helper()
	var asked []string
	was := reachProvider
	reachProvider = func(_ context.Context, p provider.Provider) error {
		asked = append(asked, p.Name())
		return refused[p.Name()]
	}
	t.Cleanup(func() { reachProvider = was })
	return &asked
}

// The providers check (design.md §5.5, 5.1) says of each provider what uses
// it and whether it answers: one a role uses that does not answer fails the
// check, one nothing uses is warned of, and a project with none has no such
// check.
func TestCheckProviders(t *testing.T) {
	const roster = "provider: local\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	check := func(root string) CheckResult {
		t.Helper()
		return NewPreflightChecker(layout.Config(root), "").CheckProviders()
	}

	// The judge, the distiller and the council each use one: all answer.
	asked := reaching(t, nil)
	root := providerProject(t, "agents: {judge: {backend: cheap}}\nlessons: {distiller: {provider: cheap}}\n", roster)
	r := check(root)
	if r.Name != "Providers" || !r.Passed || r.Warning || r.Message != "cheap answers with CHEAP_KEY (used by the judge, the distiller); local answers with LOCAL_KEY (used by the council)" {
		t.Errorf("all answer: %+v", r)
	}
	if len(*asked) != 2 {
		t.Errorf("asked %v", *asked)
	}
	// The triage is a role that may use one.
	if r := check(providerProject(t, "agents: {triage: {backend: local}, judge: {backend: cheap}}\n", "")); !r.Passed || r.Message != "cheap answers with CHEAP_KEY (used by the judge); local answers with LOCAL_KEY (used by the triage)" {
		t.Errorf("the triage's: %+v", r)
	}
	// So is the interpreter.
	if r := check(providerProject(t, "agents: {interpreter: {backend: local}, judge: {backend: cheap}}\n", "")); !r.Passed || r.Message != "cheap answers with CHEAP_KEY (used by the judge); local answers with LOCAL_KEY (used by the interpreter)" {
		t.Errorf("the interpreter's: %+v", r)
	}

	// One a role uses does not answer: the check fails, naming who.
	reaching(t, map[string]error{"cheap": errors.New("it refused the key in CHEAP_KEY (401)")})
	r = check(providerProject(t, "agents: {judge: {backend: cheap}}\n", ""))
	if r.Passed || r.Message != "cheap: it refused the key in CHEAP_KEY (401) (used by the judge, whose every question fails); local answers with LOCAL_KEY (nothing uses it)" {
		t.Errorf("the judge's does not answer: %+v", r)
	}

	// One nothing uses: warned of, whether it answers or not.
	reaching(t, map[string]error{"local": errors.New("the environment variable LOCAL_KEY, which it reads its key from, is not set")})
	r = check(providerProject(t, "lessons: {distiller: {provider: cheap}}\n", ""))
	if !r.Passed || !r.Warning || r.Message != "cheap answers with CHEAP_KEY (used by the distiller); local: the environment variable LOCAL_KEY, which it reads its key from, is not set (nothing uses it)" {
		t.Errorf("one nothing uses does not answer: %+v", r)
	}
	reaching(t, nil)
	if r = check(providerProject(t, "", "")); !r.Passed || !r.Warning {
		t.Errorf("none used: %+v", r)
	}

	// No providers: no such check.
	none := t.TempDir()
	if err := os.MkdirAll(filepath.Join(none, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Config(none), []byte("version: \"1.3\"\nproject: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root, language: go}]\ngit: {integration_branch: develop}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r = check(none); r.Name != "" {
		t.Errorf("no providers: %+v", r)
	}
}
