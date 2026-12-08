package council

import (
	"slices"
	"strings"
	"testing"
)

func templateIDs(templates []RoleTemplate) []string {
	var ids []string
	for _, t := range templates {
		ids = append(ids, t.ID)
	}
	return ids
}

// The roles "add a role" offers: every preset's, the generic ones first,
// then the library's; each id once, each one a role a roster can hold.
func TestRoleTemplates_EveryPresetsRolesAndTheLibrary(t *testing.T) {
	repos := []Repo{{Name: "backend", Language: "go", Path: "backend/"}, {Name: "frontend", Language: "csharp", Path: "frontend/"}}
	templates := RoleTemplates(repos)
	want := []string{
		"product-owner", "user-advocate", "architect", "skeptic",
		"producer", "game-designer", "numerical-designer", "writer", "tech-lead", "qa",
		"frontend", "backend", "ui-designer", "security",
	}
	if got := templateIDs(templates); !slices.Equal(got, want) {
		t.Fatalf("templates = %v\nwant %v", got, want)
	}
	for _, tmpl := range templates {
		if err := tmpl.Check(); err != nil {
			t.Errorf("%s: %v", tmpl.ID, err)
		}
		if tmpl.Title == "" || strings.TrimSpace(tmpl.Stance) != tmpl.Stance || len(tmpl.Owns) == 0 {
			t.Errorf("%s is not written out: %+v", tmpl.ID, tmpl)
		}
	}
	from := map[string]string{}
	for _, tmpl := range templates {
		from[tmpl.ID] = tmpl.From
	}
	if from["architect"] != "generic" || from["producer"] != "godot-go" || from["backend"] != "library" {
		t.Errorf("where they come from: %v", from)
	}
	// The engineering documents a preset's role owns are this project's.
	architect := templates[slices.Index(templateIDs(templates), "architect")]
	if !slices.Equal(architect.Owns, []string{"backend/docs/", "frontend/docs/"}) {
		t.Errorf("the architect owns %v", architect.Owns)
	}
	// The library's roles stay out of the presets' folders and of the
	// repos' documents.
	for _, id := range []string{"frontend", "backend", "ui-designer", "security"} {
		owns := templates[slices.Index(templateIDs(templates), id)].Owns
		if len(owns) != 1 || !strings.HasPrefix(owns[0], "docs/") {
			t.Errorf("%s owns %v", id, owns)
		}
	}
}

// Whichever preset a project's roster came from, each role of the library can
// join it: what another role owns already is left out, as the page does, and
// the roster still holds a meeting. A role already there is not offered
// twice, so it is not tried.
func TestRoleTemplates_EachJoinsEveryPresetsRoster(t *testing.T) {
	for _, tc := range []struct {
		preset string
		repos  []Repo
	}{
		{"generic", []Repo{{Name: "root", Language: "go", Path: "./"}}},
		{"generic", []Repo{{Name: "api", Language: "go", Path: "services/api/"}, {Name: "web", Language: "node", Path: "web/"}}},
		{"godot-go", []Repo{{Name: "backend", Language: "go", Path: "backend/"}, {Name: "frontend", Language: "csharp", Path: "frontend/"}}},
	} {
		data, err := DefaultRoster(tc.preset, tc.repos)
		if err != nil {
			t.Fatal(err)
		}
		base, err := ParseRoster(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, tmpl := range RoleTemplates(tc.repos) {
			if base.Role(tmpl.ID) != nil {
				continue
			}
			roster, err := ParseRoster(data)
			if err != nil {
				t.Fatal(err)
			}
			taken := map[string]bool{}
			for _, role := range roster.Roles {
				for _, entry := range role.Owns {
					taken[strings.ToLower(entry)] = true
				}
			}
			var owns []string
			for _, entry := range tmpl.Owns {
				if !taken[strings.ToLower(entry)] {
					owns = append(owns, entry)
				}
			}
			roster.Roles = append(roster.Roles, Role{ID: tmpl.ID, Title: tmpl.Title, Stance: tmpl.Stance, Owns: owns})
			if err := roster.Validate(); err != nil {
				t.Errorf("%s with %s (%v): %v", tc.preset, tmpl.ID, tc.repos, err)
			}
		}
	}
}

// A preset whose roster cannot be written for the repos (a repo outside the
// project) is left out with its roles; the library's are still offered.
func TestRoleTemplates_APresetThatDoesNotFit(t *testing.T) {
	templates := RoleTemplates([]Repo{{Name: "elsewhere", Language: "go", Path: "../elsewhere/"}})
	if got := templateIDs(templates); !slices.Equal(got, []string{"frontend", "backend", "ui-designer", "security"}) {
		t.Errorf("templates = %v", got)
	}
}

// The library is read as it is built: a role in it without its stance, or
// owning what a role may not, fails here rather than on the page.
func TestRoleLibrary_IsWellFormed(t *testing.T) {
	roles := libraryRoles()
	if len(roles) == 0 {
		t.Fatal("the library has no role")
	}
	for _, role := range roles {
		if role.Decides || role.Plans {
			t.Errorf("%s decides or plans: a library role does neither", role.ID)
		}
		if err := (RoleTemplate{ID: role.ID, Title: role.Title, Stance: strings.TrimSpace(role.Stance), Owns: role.Owns}).Check(); err != nil {
			t.Error(err)
		}
	}
}
