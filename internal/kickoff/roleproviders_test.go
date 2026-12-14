package kickoff

import (
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// The council uses what its roles are on, not only what the roster names
// (docs/developer/specs/council-role-providers): a role on agy, or on a
// provider of the configuration, is the council's use of it.
func TestChecks_TheCouncilsRoles(t *testing.T) {
	look, missing := agyLookPath, agyMissing
	t.Cleanup(func() { agyLookPath, agyMissing = look, missing })
	agyLookPath = func(string) (string, error) { return "/usr/local/bin/agy", nil }
	agyMissing = func() []string { return nil }

	const onAgy = "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, provider: agy, plans: true, stance: s}\n"
	if r := NewPreflightChecker(layout.Config(agyProject(t, "agents:\n  judge: {backend: agy}\n", onAgy)), "").CheckAgyCLI(); !r.Passed || r.Message != "agy installed (used by the judge, the council); a run that is not signed in says so" {
		t.Errorf("a role on agy: %+v", r)
	}

	reaching(t, nil)
	const onLocal = "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, provider: local, model: m, plans: true, stance: s}\n"
	if r := NewPreflightChecker(layout.Config(providerProject(t, "agents: {judge: {backend: cheap}}\n", onLocal)), "").CheckProviders(); !r.Passed || r.Warning || r.Message != "cheap answers with CHEAP_KEY (used by the judge); local answers with LOCAL_KEY (used by the council)" {
		t.Errorf("a role on a provider: %+v", r)
	}
}
