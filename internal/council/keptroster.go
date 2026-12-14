package council

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A plan meets with the roles it began with. The project's roster can change
// while a plan waits: a person changes the council on the settings page, the
// working tree moves to the integration branch where that change is. A plan
// that went on with the new table would find the answers it keeps written by
// roles that are not there, and ask them all again. So the roster is kept in
// the plan's state the first time the plan runs, and going on with it seats
// the roles of that one (PlanRoster). The rest is the project's roster as it
// is: who answers for each role, on what model and effort, in what language,
// within what limits. A limit raised, or another provider named, on the
// settings page reaches a plan that goes on; a new role sits at the next
// plan's table.

// KeptRosterFile is the roster a plan met with, in its state folder.
const KeptRosterFile = "roster.yaml"

// KeptRoster is the file of the roster plan id met with.
func KeptRoster(root, id string) string {
	return filepath.Join(StateDir(root, id), KeptRosterFile)
}

// PlanRoster is the roster plan id meets with, and whether the plan keeps
// the roles it began with. A plan that keeps none (a new one, or one begun by
// an awkit before rosters were kept) meets with the project's roster. One
// that keeps them seats those roles, each as it began: its title, what it
// stands for and owns, whether it decides or plans. Each speaks with the
// provider, model and effort the project's roster gives it now, the three
// together: a model is the words of its provider. A role the project's
// roster no longer has keeps its own voice, unless it followed the roster's
// provider and the roster now names another: its model and effort were the
// other vendor's words, and it speaks with the roster's, as the settings page
// leaves a role that follows the roster when the roster's provider changes.
func PlanRoster(root, id string) (*Roster, bool, error) {
	project := layout.Roster(root)
	kept := ""
	if id != "" && fileThere(KeptRoster(root, id)) {
		kept = KeptRoster(root, id)
	}
	if kept == "" {
		roster, err := LoadRoster(project)
		return roster, false, err
	}
	keptData, err := os.ReadFile(kept)
	if err != nil {
		return nil, true, err
	}
	began, err := decodeRoster(keptData)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", kept, err)
	}
	nowData, err := os.ReadFile(project)
	if errors.Is(err, os.ErrNotExist) {
		roster, err := ParseRoster(keptData)
		if err != nil {
			err = fmt.Errorf("%s: %w", kept, err)
		}
		return roster, true, err
	}
	if err != nil {
		return nil, true, err
	}
	now, err := decodeRoster(nowData)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", project, err)
	}
	voices := map[string]Role{}
	for _, role := range now.Roles {
		voices[role.ID] = role
	}
	otherVendor := cliName(now.Provider) != cliName(began.Provider)
	merged := *now
	merged.Roles = make([]Role, len(began.Roles))
	for i, role := range began.Roles {
		if voice, ok := voices[role.ID]; ok {
			role.Provider, role.Model, role.Effort = voice.Provider, voice.Model, voice.Effort
		} else if strings.TrimSpace(role.Provider) == "" && otherVendor {
			role.Model, role.Effort = "", ""
		}
		merged.Roles[i] = role
	}
	merged.applyDefaults()
	if err := merged.Validate(); err != nil {
		return nil, true, fmt.Errorf("the roles plan %s began with (%s), with %s: %w", id, kept, layout.RosterFile, err)
	}
	return &merged, true, nil
}

// RosterProviders are who answer at the project's table, by name
// (Roster.Providers), as its roster file says: none when it has no roster,
// or one that cannot be read. awkit doctor checks each.
func RosterProviders(root string) []string {
	data, err := os.ReadFile(layout.Roster(root))
	if err != nil {
		return nil
	}
	roster, err := decodeRoster(data)
	if err != nil {
		return nil
	}
	return roster.Providers()
}

// cliName names a provider as one: no name is the Claude CLI's.
func cliName(provider string) string {
	if p := strings.TrimSpace(provider); p != "" {
		return p
	}
	return config.ClaudeProvider
}

// decodeRoster reads a roster as its file says it, with no default laid on
// it and nothing checked but its fields.
func decodeRoster(data []byte) (*Roster, error) {
	var roster Roster
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&roster); err != nil {
		return nil, fmt.Errorf("the roster cannot be read: %w", err)
	}
	return &roster, nil
}

func fileThere(file string) bool {
	info, err := os.Stat(file)
	return err == nil && !info.IsDir()
}

// keepRoster keeps source as the roster of plan id, unless one is kept.
func keepRoster(root, id string, source []byte) error {
	if len(source) == 0 {
		return nil
	}
	file := KeptRoster(root, id)
	if fileThere(file) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(file, source)
}

// KeepRosters keeps the project's roster as the roster of each plan that can
// still go on and keeps none: one begun by an awkit before rosters were kept.
// It is done before the project's roster changes under such a plan, and says
// which plans it kept it for. A plan whose approval is done cannot go on.
func KeepRosters(root string) ([]string, error) {
	source, err := os.ReadFile(layout.Roster(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var kept []string
	for _, id := range planIDs(root) {
		if fileThere(KeptRoster(root, id)) {
			continue
		}
		if _, err := os.Stat(StateDir(root, id)); err != nil {
			// A plan with no state is one whose state was cleared: there is
			// nothing to go on with.
			continue
		}
		if approval, err := ReadApproval(root, id); err == nil && approval.State == ApprovalDone {
			continue
		}
		if err := keepRoster(root, id, source); err != nil {
			return kept, err
		}
		kept = append(kept, id)
	}
	return kept, nil
}

// writeFileAtomic writes a file whole: a reader never sees half of it.
func writeFileAtomic(file string, data []byte) error {
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(temp, file); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}
