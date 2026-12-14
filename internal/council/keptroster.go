package council

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A plan meets with the roster it began with. The project's roster can change
// while a plan waits: a person changes the council on the settings page, the
// working tree moves to the integration branch where that change is. A plan
// that went on with the new table would find the answers it keeps written by
// roles that are not there, and ask them all again. So the roster is kept in
// the plan's state the first time the plan runs, and going on with it reads
// that one (`awkit plan --resume`); a new plan reads the project's.

// KeptRosterFile is the roster a plan met with, in its state folder.
const KeptRosterFile = "roster.yaml"

// KeptRoster is the file of the roster plan id met with.
func KeptRoster(root, id string) string {
	return filepath.Join(StateDir(root, id), KeptRosterFile)
}

// RosterOf is the file of the roster plan id meets with: the one kept with
// it, or the project's for a plan that keeps none (a new one, or one begun by
// an awkit before rosters were kept).
func RosterOf(root, id string) string {
	if id != "" {
		if file := KeptRoster(root, id); fileThere(file) {
			return file
		}
	}
	return layout.Roster(root)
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
