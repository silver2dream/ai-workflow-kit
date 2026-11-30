package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// What the owner is shown of a change that waits for their approval (design.md
// §10, task 2.5b): the engine's half of the workbench's approval screen. Its
// CI is GitHub's, and the workbench asks for it.

// ChangedFile is one file of a change, as its diff has it.
type ChangedFile struct {
	Path string `json:"path"`
	// From is the path it had, when it was renamed.
	From string `json:"from,omitempty"`
	// Status is FileAdded, FileDeleted, FileRenamed or FileModified.
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	// Binary says the diff does not show its lines.
	Binary bool `json:"binary,omitempty"`
}

// What became of a file.
const (
	FileAdded    = "added"
	FileDeleted  = "deleted"
	FileRenamed  = "renamed"
	FileModified = "modified"
)

// changedFiles reads the files of a change from its diff (git's unified
// diff, as `gh pr diff` gives it): what became of each, and how many lines
// it adds and removes.
func changedFiles(diff string) []ChangedFile {
	var files []ChangedFile
	var f *ChangedFile
	inHunk := false
	for _, line := range strings.Split(diff, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "diff --git ") {
			files = append(files, ChangedFile{Status: FileModified})
			f, inHunk = &files[len(files)-1], false
			// "diff --git a/x b/y": the file is y.
			if i := strings.LastIndex(line, " b/"); i >= 0 {
				f.Path = line[i+3:]
			}
			continue
		}
		if f == nil {
			continue
		}
		if inHunk {
			switch {
			case strings.HasPrefix(line, "+"):
				f.Added++
			case strings.HasPrefix(line, "-"):
				f.Removed++
			case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, " "), strings.HasPrefix(line, `\`), line == "":
			default:
				// Something that is no line of a hunk ends it.
				inHunk = false
			}
			if inHunk {
				continue
			}
		}
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case strings.HasPrefix(line, "new file mode "):
			f.Status = FileAdded
		case strings.HasPrefix(line, "deleted file mode "):
			f.Status = FileDeleted
		case strings.HasPrefix(line, "rename from "):
			f.Status, f.From = FileRenamed, strings.TrimPrefix(line, "rename from ")
		case strings.HasPrefix(line, "rename to "):
			f.Path = strings.TrimPrefix(line, "rename to ")
		case strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch":
			f.Binary = true
		}
	}
	return files
}

// Approval is what the owner is shown of a lane, to approve its change or
// return it.
type Approval struct {
	Lane Lane `json:"lane"`
	// Request is what the review kept for the owner: nil when nothing was,
	// or what was is of another pull request.
	Request *ApprovalRequest `json:"request,omitempty"`
	// Verdicts are the guardrails' verdicts on its ticket that were not a
	// pass, the latest first.
	Verdicts []LaneVerdict `json:"verdicts"`
	// More counts the verdicts past those listed.
	More int `json:"more,omitempty"`
	// Notes are what the owner said of its ticket, the oldest first.
	Notes []lanenote.Note `json:"notes"`
	// Pending are the commands of its ticket the engine has not answered,
	// the oldest first.
	Pending []Command `json:"pending"`
	// Problems say what could not be read; the rest is shown.
	Problems []string `json:"problems,omitempty"`
}

// MaxVerdicts is how many of a ticket's verdicts an Approval lists.
const MaxVerdicts = 50

// ApprovalOf reads what the owner is shown of the lane of an issue; ok is
// false when the issue has no lane.
func ApprovalOf(root string, issue int) (a Approval, ok bool, err error) {
	lanes, err := ReadLanes(root)
	if err != nil {
		return Approval{}, false, err
	}
	for _, l := range lanes {
		if l.Issue == issue {
			a.Lane, ok = l, true
			break
		}
	}
	if !ok {
		return Approval{}, false, nil
	}
	a.Verdicts, a.Notes, a.Pending = []LaneVerdict{}, []lanenote.Note{}, []Command{}
	if req, found := ReadApprovalRequest(root, issue); found && req.PR == a.Lane.PR {
		a.Request = &req
	}
	verdicts, err := TicketVerdicts(root, issue)
	if err != nil {
		a.Problems = append(a.Problems, "the verdicts cannot be read: "+err.Error())
	}
	if len(verdicts) > MaxVerdicts {
		a.More = len(verdicts) - MaxVerdicts
		verdicts = verdicts[:MaxVerdicts]
	}
	a.Verdicts = append(a.Verdicts, verdicts...)
	notes, err := lanenote.Read(root, issue)
	if err != nil {
		a.Problems = append(a.Problems, "the owner's notes cannot be read: "+err.Error())
	}
	a.Notes = append(a.Notes, notes...)
	pending, err := Pending(root)
	if err != nil {
		a.Problems = append(a.Problems, "the inbox cannot be read: "+err.Error())
	}
	for _, c := range pending {
		if c.Issue == issue {
			a.Pending = append(a.Pending, c)
		}
	}
	return a, true, nil
}

// TicketVerdicts are the guardrails' verdicts on a ticket that were not a
// pass (none is recorded that was), the latest first, from every event file
// of the project. Only the lines of a verdict are decoded.
func TicketVerdicts(root string, issue int) ([]LaneVerdict, error) {
	dir := filepath.Join(root, filepath.FromSlash(layout.StateDir), "events")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []LaneVerdict
	needles := [][]byte{[]byte(trace.TypeGuardrailVerdict)}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		err := scanEvents(filepath.Join(dir, entry.Name()), needles, func(ev trace.Event) {
			if ev.Type != trace.TypeGuardrailVerdict || ev.IssueID != issue {
				return
			}
			var v guard.Verdict
			if decode(ev.Data, &v) != nil || v.Result == "" || v.Result == guard.Pass {
				return
			}
			out = append(out, LaneVerdict{Verdict: v, At: ev.Timestamp})
		})
		if err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}
