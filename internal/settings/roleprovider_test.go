package settings

import (
	"strings"
	"testing"
)

// A role's provider (docs/developer/specs/council-role-providers): read,
// written after its title, taken out at the roster's, merged with the role;
// one that is no name is refused, by the role.
func TestRoster_RoleProvider(t *testing.T) {
	roster := readRoster(t, rosterFile)
	for _, role := range roster.Roles {
		if role.Provider != "" {
			t.Errorf("%s: %q", role.ID, role.Provider)
		}
	}
	roster.Roles[2].Provider = " codex "
	roster.Roles[2].Effort = "ultra"
	out, err := ApplyRoster([]byte(rosterFile), *roster)
	if err != nil || !strings.Contains(string(out), "  - id: skeptic\n    title: Skeptic\n    provider: codex\n    effort: ultra\n    stance: |\n") {
		t.Fatalf("written: %v\n%s", err, out)
	}
	if back := readRoster(t, string(out)); back.Roles[2].Provider != "codex" || back.Roles[0].Provider != "" {
		t.Errorf("read back %+v", back.Roles)
	}
	// Back to the roster's: the key goes, and the comments stay.
	roster.Roles[2].Provider, roster.Roles[2].Effort = "", ""
	if out, err = ApplyRoster(out, *roster); err != nil || strings.Contains(string(out), "provider") || !strings.Contains(string(out), "# Decides what stays disputed.") {
		t.Errorf("at the roster's: %v\n%s", err, out)
	}
	roster.Roles[1].Provider = "Not A Name"
	if _, err := ApplyRoster([]byte(rosterFile), *roster); err == nil || !strings.Contains(err.Error(), `role "architect": provider "Not A Name"`) {
		t.Errorf("no name: %v", err)
	}
	// An effort the role's own provider does not take.
	roster = readRoster(t, rosterFile)
	roster.Roles[0].Provider, roster.Roles[0].Effort = "agy", "ultra"
	if _, err := ApplyRoster([]byte(rosterFile), *roster); err == nil || !strings.Contains(err.Error(), `role "product-owner": effort "ultra"`) {
		t.Errorf("an effort agy does not take: %v", err)
	}

	// The roles are one thing in a merge: the provider is part of them.
	was := readRoster(t, rosterFile)
	mine, theirs := readRoster(t, rosterFile), readRoster(t, rosterFile)
	mine.Roles[2].Provider = "codex"
	if merged, err := mergeRoster(was, mine, theirs); err != nil || merged.Roles[2].Provider != "codex" {
		t.Errorf("merged: %+v, %v", merged, err)
	}
	theirs.Roles[2].Provider = "agy"
	if _, err := mergeRoster(was, mine, theirs); err == nil {
		t.Error("two providers for the skeptic merged")
	}
	theirs.Roles[2].Provider = " codex"
	if _, err := mergeRoster(was, mine, theirs); err != nil {
		t.Errorf("the same provider, spaced otherwise: %v", err)
	}
}

// A change of the settings holds every role on a provider of the
// configuration to it, though the roster itself is on the Claude CLI: the
// provider is there, and the role has a model there.
func TestChange_ARoleOnAProvider(t *testing.T) {
	withProvider := func(model string) []byte {
		cfg := readConfig(t, configFile)
		p := goodSetting("cheap")
		p.Model = model
		cfg.Providers = []ProviderSettings{p}
		out, err := ApplyConfig([]byte(configFile), *cfg)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	skepticOn := func(provider, model string) *Roster {
		r := readRoster(t, rosterFile)
		r.Roles[2].Provider, r.Roles[2].Model = provider, model
		return r
	}
	if _, _, err := (Request{Roster: skepticOn("cheap", "")}).Change(&Files{Roster: []byte(rosterFile), Config: withProvider("gpt-small")}); err != nil {
		t.Errorf("a role on a provider with a model: %v", err)
	}
	if _, _, err := (Request{Roster: skepticOn("cheap", "")}).Change(&Files{Roster: []byte(rosterFile), Config: withProvider("")}); err == nil || err.Error() != "the roster: provider cheap names no model, and the roster names none for skeptic: give them a model in the roster, or set providers.cheap.model in .ai/config.yaml" {
		t.Errorf("a role on a provider with no model: %v", err)
	}
	if _, _, err := (Request{Roster: skepticOn("cheap", "gpt-big")}).Change(&Files{Roster: []byte(rosterFile), Config: withProvider("")}); err != nil {
		t.Errorf("a role with its own model: %v", err)
	}
	if _, _, err := (Request{Roster: skepticOn("elsewhere", "")}).Change(&Files{Roster: []byte(rosterFile), Config: withProvider("gpt-small")}); err == nil || err.Error() != "the roster: provider elsewhere: the configuration has no provider by that name (providers in .ai/config.yaml), and skeptic is on it" {
		t.Errorf("a role on a provider there is none of: %v", err)
	}
	// A role on an agent CLI is the CLI's.
	if _, _, err := (Request{Roster: skepticOn("codex", "")}).Change(&Files{Roster: []byte(rosterFile), Config: []byte(configFile)}); err != nil {
		t.Errorf("a role on codex: %v", err)
	}
}
