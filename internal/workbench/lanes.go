package workbench

import (
	"errors"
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
	view, status, err := s.send(root, c)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, status, view)
}

// send gives the engine a command, as giveCommand does, and says what came
// of it with the status of the answer: what is not given, or was not
// taken, is an error.
func (s *Server) send(root string, c engine.Command) (LaneCommandView, int, error) {
	if c.By == "" {
		c.By = engine.ByWorkbench
	}
	var view LaneCommandView
	if run, found := engine.ReadRun(root); found && run.Alive(s.opts.Now()) {
		sent, reply, answered, err := engine.Ask(root, c, s.opts.StopWait)
		if err != nil {
			return view, http.StatusInternalServerError, errors.New("the engine cannot be given it: " + err.Error())
		}
		view.Command, view.Going, view.Answered = sent, true, answered
		if answered {
			view.Reply = &reply
			if reply.Result != engine.Applied {
				return view, http.StatusConflict, errors.New("the engine did not take it: " + reply.Reason)
			}
		}
		return view, http.StatusOK, nil
	}
	sent, err := engine.Send(root, c)
	if err != nil {
		return view, http.StatusInternalServerError, errors.New("the engine cannot be given it: " + err.Error())
	}
	view.Command = sent
	return view, http.StatusAccepted, nil
}

// liveLane says, as an answer, why a command cannot be given of an issue:
// its lane is over, or it is no ticket. An open ticket the engine has not
// taken up yet (opened since the last run) takes commands too: the next run
// takes it up first, then them (design.md §5.9).
func (s *Server) liveLane(w http.ResponseWriter, r *http.Request, root string, issue int) bool {
	if issue == 0 {
		writeError(w, http.StatusBadRequest, "a ticket is named by its issue number")
		return false
	}
	lanes, err := engine.ReadLanes(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the engine's lanes cannot be read: "+err.Error())
		return false
	}
	if i := slices.IndexFunc(lanes, func(l engine.Lane) bool { return l.Issue == issue }); i >= 0 {
		if lanes[i].State.Terminal() {
			writeError(w, http.StatusConflict, fmt.Sprintf("#%d is %s: its lane is over", issue, lanes[i].State))
			return false
		}
		return true
	}
	if tickets := s.ticketsOf(r.Context(), root, false).tickets; tickets != nil {
		for _, t := range tickets.Open {
			if t.Number == issue {
				return true
			}
		}
	}
	writeError(w, http.StatusNotFound, fmt.Sprintf("#%d has no lane, and is no open ticket", issue))
	return false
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

// byOf is who gave a command of the page: the person with a control, or by
// confirming a draft made of their plain words (words).
func byOf(words bool) string {
	if words {
		return engine.ByWords
	}
	return engine.ByWorkbench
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
			// Words says the command is of a draft the person confirmed.
			Words bool `json:"words"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		c := engine.Command{Kind: kind, Issue: laneIssue(r), By: byOf(body.Words)}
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
		if !s.liveLane(w, r, root, c.Issue) {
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
			Words  bool  `json:"words"`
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
			if !s.liveLane(w, r, root, issue) {
				return
			}
		}
		s.giveCommand(w, root, engine.Command{Kind: kind, Args: map[string]string{"issues": strings.Join(issues, ",")}, By: byOf(body.Words)})
	}
}

// handleParallel sets how many steps the run that goes runs at once.
func (s *Server) handleParallel(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Parallel int  `json:"parallel"`
		Words    bool `json:"words"`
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
	s.giveCommand(w, root, engine.Command{Kind: engine.CommandParallel, Args: map[string]string{"parallel": strconv.Itoa(body.Parallel)}, By: byOf(body.Words)})
}
