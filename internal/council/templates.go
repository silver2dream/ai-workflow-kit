package council

import (
	_ "embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// RoleTemplate is a role a roster can take on, written out: the workbench's
// "add a role" offers these, and the person changes what they want before
// the roster is saved. It neither decides nor plans: a roster has one role
// for each, and moving them is the person's choice.
type RoleTemplate struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Stance string   `json:"stance"`
	Owns   []string `json:"owns"`
	// From is where it comes from: the preset whose roster has it, or
	// "library" for the roles no preset starts with (roles/library.yaml).
	From string `json:"from"`
}

// roleLibrary holds the roles no preset starts with.
//
//go:embed roles/library.yaml
var roleLibrary []byte

// libraryRoles reads the roles of the library.
func libraryRoles() []Role {
	var file struct {
		Roles []Role `yaml:"roles"`
	}
	if err := yaml.Unmarshal(roleLibrary, &file); err != nil {
		panic("council: the role library is not YAML: " + err.Error())
	}
	return file.Roles
}

// rosterPresets lists the presets that have a roster of their own, the
// generic one first.
func rosterPresets() []string {
	entries, err := fs.ReadDir(rosters, "rosters")
	if err != nil {
		panic("council: the rosters are missing from the build: " + err.Error())
	}
	var presets []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".yaml.tmpl"); ok && name != "generic" {
			presets = append(presets, name)
		}
	}
	sort.Strings(presets)
	return append([]string{"generic"}, presets...)
}

// RoleTemplates lists the roles a roster of a project with these repos can
// take on: the roles of every preset's roster, written for these repos (the
// engineering documents a role owns are theirs), then the roles of the
// library. A role id is listed once, as it first comes. A preset whose
// roster cannot be written for these repos is left out, with its roles.
func RoleTemplates(repos []Repo) []RoleTemplate {
	var out []RoleTemplate
	seen := map[string]bool{}
	add := func(roles []Role, from string) {
		for _, role := range roles {
			if seen[role.ID] {
				continue
			}
			seen[role.ID] = true
			out = append(out, RoleTemplate{
				ID:     role.ID,
				Title:  role.Title,
				Stance: strings.TrimSpace(role.Stance),
				Owns:   append([]string{}, role.Owns...),
				From:   from,
			})
		}
	}
	for _, preset := range rosterPresets() {
		data, err := DefaultRoster(preset, repos)
		if err != nil {
			continue
		}
		roster, err := ParseRoster(data)
		if err != nil {
			continue
		}
		add(roster.Roles, preset)
	}
	add(libraryRoles(), "library")
	return out
}

// Check says whether the template can sit in a roster: an id a roster takes,
// a stance, and documents a role may own.
func (t RoleTemplate) Check() error {
	if !roleID.MatchString(t.ID) {
		return fmt.Errorf("role id %q: use lower-case letters, digits and hyphens, starting with a letter", t.ID)
	}
	if t.Stance == "" {
		return fmt.Errorf("role %q has no stance", t.ID)
	}
	for _, entry := range t.Owns {
		if err := checkOwnedEntry(entry); err != nil {
			return fmt.Errorf("role %q: %w", t.ID, err)
		}
	}
	return nil
}
