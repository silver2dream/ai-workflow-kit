package workbench

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
)

// A person's commands of a lane from the workbench (design.md §5.9, task
// 2.6b): pause, resume, cancel, a note, a priority, a group, a hold; and the
// run's steps at once. Each is given to the engine as `awkit lane` gives it,
// and the engine decides: the server checks only what keeps a click from
// being a command the engine refuses for nothing (no lane, one that is over,
// the same command given already).

// giveCommand gives the engine a command: at once when a run goes, waiting
// for its answer as `awkit lane` does; otherwise to the inbox, which the
// next run takes. It answers the request with what became of it.
func (s *Server) giveCommand(w http.ResponseWriter, root string, c engine.Command) {
	c.By = "the workbench"
	var view LaneCommandView
	if run, found := engine.ReadRun(root); found && run.Alive(s.opts.Now()) {
		sent, reply, answered, err := engine.Ask(root, c, s.opts.StopWait)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the engine cannot be given it: "+err.Error())
			return
		}
		view.Command, view.Going, view.Answered = sent, true, answered
		if answered {
			view.Reply = &reply
			if reply.Result != engine.Applied {
				writeError(w, http.StatusConflict, "the engine did not take it: "+reply.Reason)
				return
			}
		}
		writeJSON(w, http.StatusOK, view)
		return
	}
	sent, err := engine.Send(root, c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the engine cannot be given it: "+err.Error())
		return
	}
	view.Command = sent
	writeJSON(w, http.StatusAccepted, view)
}

// liveLane is the lane of an issue that is not over; else it answers why
// there is none to give a command of.
func liveLane(w http.ResponseWriter, root string, issue int) (engine.Lane, bool) {
	if issue == 0 {
		writeError(w, http.StatusBadRequest, "a ticket is named by its issue number")
		return engine.Lane{}, false
	}
	lanes, err := engine.ReadLanes(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the engine's lanes cannot be read: "+err.Error())
		return engine.Lane{}, false
	}
	i := slices.IndexFunc(lanes, func(l engine.Lane) bool { return l.Issue == issue })
	switch {
	case i < 0:
		writeError(w, http.StatusNotFound, fmt.Sprintf("#%d has no lane: the engine has not taken it up", issue))
		return engine.Lane{}, false
	case lanes[i].State.Terminal():
		writeError(w, http.StatusConflict, fmt.Sprintf("#%d is %s: its lane is over", issue, lanes[i].State))
		return engine.Lane{}, false
	}
	return lanes[i], true
}

// givenAlready says, as an answer, that the inbox holds a command of the
// same kind for the issue that the engine has not taken yet: two clicks are
// one command.
func givenAlready(w http.ResponseWriter, root string, issue int, kinds ...string) bool {
	pending, err := engine.Pending(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the engine's inbox cannot be read: "+err.Error())
		return true
	}
	for _, c := range pending {
		if c.Issue == issue && slices.Contains(kinds, c.Kind) {
			writeError(w, http.StatusConflict, fmt.Sprintf("#%d has been given to the engine already (%s, %s), and it has not answered yet", issue, c.Kind, c.ID))
			return true
		}
	}
	return false
}

// noteOf is a request's note, trimmed; or why it cannot be one.
func noteOf(note string, needed bool) (string, string) {
	note = strings.TrimSpace(note)
	switch {
	case needed && note == "":
		return "", "a note needs its text"
	case utf8.RuneCountInString(note) > lanenote.MaxText:
		return "", fmt.Sprintf("the note is longer than %d characters", lanenote.MaxText)
	}
	return note, ""
}

// handleLane gives the engine a command of one lane: pause, resume,
// cancel, note, priority, hold_merge, release_merge.
func (s *Server) handleLane(kind string) func(w http.ResponseWriter, r *http.Request, root string) {
	return func(w http.ResponseWriter, r *http.Request, root string) {
		var body struct {
			// Note goes with a pause (what to correct) and a note.
			Note string `json:"note"`
			// Priority goes with priority: 1 first, 0 none.
			Priority *int `json:"priority"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		c := engine.Command{Kind: kind, Issue: laneIssue(r)}
		switch kind {
		case engine.CommandPause, engine.CommandNote:
			note, problem := noteOf(body.Note, kind == engine.CommandNote)
			if problem != "" {
				writeError(w, http.StatusBadRequest, problem)
				return
			}
			if note != "" {
				c.Args = map[string]string{"note": note}
			}
		case engine.CommandPriority:
			if body.Priority == nil || *body.Priority < 0 || *body.Priority > engine.MaxPriority {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("a priority is 1 (first) to %d, or 0 for none", engine.MaxPriority))
				return
			}
			c.Args = map[string]string{"priority": strconv.Itoa(*body.Priority)}
		}
		if strings.TrimSpace(body.Note) != "" && kind != engine.CommandPause && kind != engine.CommandNote {
			writeError(w, http.StatusBadRequest, "a note goes with a pause or a note")
			return
		}
		s.lanesMu.Lock()
		defer s.lanesMu.Unlock()
		if _, ok := liveLane(w, root, c.Issue); !ok {
			return
		}
		// A note is not one command given twice: each is kept.
		if kind != engine.CommandNote && givenAlready(w, root, c.Issue, kind) {
			return
		}
		s.giveCommand(w, root, c)
	}
}

// handlePin pins tickets in one group to be done together, or takes them out
// of their groups.
func (s *Server) handlePin(kind string) func(w http.ResponseWriter, r *http.Request, root string) {
	return func(w http.ResponseWriter, r *http.Request, root string) {
		var body struct {
			Issues []int `json:"issues"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var issues []string
		for _, issue := range body.Issues {
			if issue < 1 {
				writeError(w, http.StatusBadRequest, "a ticket is named by its issue number")
				return
			}
			if n := strconv.Itoa(issue); !slices.Contains(issues, n) {
				issues = append(issues, n)
			}
		}
		if len(issues) == 0 || (kind == engine.CommandPin && len(issues) < 2) {
			writeError(w, http.StatusBadRequest, "tickets done together are two or more")
			return
		}
		s.lanesMu.Lock()
		defer s.lanesMu.Unlock()
		for _, issue := range body.Issues {
			if _, ok := liveLane(w, root, issue); !ok {
				return
			}
		}
		s.giveCommand(w, root, engine.Command{Kind: kind, Args: map[string]string{"issues": strings.Join(issues, ",")}})
	}
}

// handleParallel sets how many steps the run that goes runs at once.
func (s *Server) handleParallel(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Parallel int `json:"parallel"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Parallel < 1 {
		writeError(w, http.StatusBadRequest, "the steps at once are 1 or more")
		return
	}
	if run, found := engine.ReadRun(root); !found || !run.Alive(s.opts.Now()) {
		writeError(w, http.StatusConflict, "no run is going: engine.max_parallel in the settings sets how many steps a run runs at once")
		return
	}
	s.lanesMu.Lock()
	defer s.lanesMu.Unlock()
	s.giveCommand(w, root, engine.Command{Kind: engine.CommandParallel, Args: map[string]string{"parallel": strconv.Itoa(body.Parallel)}})
}
