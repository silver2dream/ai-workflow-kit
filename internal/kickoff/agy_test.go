package kickoff

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// agyProject writes a project whose configuration has extra, and a roster
// when roster is not empty.
func agyProject(t *testing.T, extra, roster string) string {
	t.Helper()
	root := t.TempDir()
	cfg := "version: \"1.3\"\nproject: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root, language: go}]\ngit: {integration_branch: develop}\n" + extra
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

// The agy check (design.md §5.5, 5.2) says what runs on agy, whether agy is
// here and takes what awkit gives it; a project that runs nothing on agy has
// no such check.
func TestCheckAgyCLI(t *testing.T) {
	look, missing := agyLookPath, agyMissing
	t.Cleanup(func() { agyLookPath, agyMissing = look, missing })
	agyLookPath = func(string) (string, error) { return "/usr/local/bin/agy", nil }
	agyMissing = func() []string { return nil }
	check := func(root string) CheckResult {
		t.Helper()
		return NewPreflightChecker(layout.Config(root), "").CheckAgyCLI()
	}

	const roster = "provider: agy\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	root := agyProject(t, "isolation: host\nagents:\n  implementer: {backend: agy}\n  judge: {backend: agy}\nlessons: {distiller: {provider: agy}}\n", roster)
	r := check(root)
	// The resolver follows the implementer's backend.
	if r.Name != "agy CLI" || !r.Passed || r.Message != "agy installed (used by the implementer, the resolver, the judge, the distiller, the council); a run that is not signed in says so" {
		t.Errorf("used everywhere: %+v", r)
	}
	if r := check(agyProject(t, "agents:\n  judge: {backend: agy}\n", "")); !r.Passed || r.Message != "agy installed (used by the judge); a run that is not signed in says so" {
		t.Errorf("the judge alone, in containers: %+v", r)
	}
	if r := check(agyProject(t, "agents:\n  triage: {backend: agy}\n", "")); !r.Passed || r.Message != "agy installed (used by the triage); a run that is not signed in says so" {
		t.Errorf("the triage alone, in containers: %+v", r)
	}
	if r := check(agyProject(t, "agents:\n  interpreter: {backend: agy}\n", "")); !r.Passed || r.Message != "agy installed (used by the interpreter); a run that is not signed in says so" {
		t.Errorf("the interpreter alone, in containers: %+v", r)
	}

	agyLookPath = func(string) (string, error) { return "", errors.New("not found") }
	if r := check(root); r.Passed || r.Message != "agy is not on the PATH (used by the implementer, the resolver, the judge, the distiller, the council): install it (https://antigravity.google/download), and run agy once to sign in" {
		t.Errorf("not installed: %+v", r)
	}
	agyLookPath = func(string) (string, error) { return "agy", nil }
	agyMissing = func() []string { return []string{"--gemini_dir", "--agent"} }
	if r := check(root); r.Passed || r.Message != "this agy lacks --gemini_dir, --agent, which awkit gives it (used by the implementer, the resolver, the judge, the distiller, the council): update it (agy update)" {
		t.Errorf("an old agy: %+v", r)
	}

	// Nothing on agy; a configuration that cannot be read is its own
	// check's to say.
	if r := check(agyProject(t, "", "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n")); r.Name != "" {
		t.Errorf("nothing on agy: %+v", r)
	}
	if r := check(agyProject(t, "agents: [not a map\n", "")); r.Name != "" {
		t.Errorf("a configuration that cannot be read: %+v", r)
	}
}
