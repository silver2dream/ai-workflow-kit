package workbench

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/interpret"
)

// A person's plain words turned into a draft of commands (design.md §11,
// "設計（5.4 白話指令）"): the page sends the words, the server gives them
// with the project's tickets to the interpreter, and answers with the draft
// it made of them, checked, or with why it made none. Nothing is given to
// the engine here: the person confirms the draft, and the page then gives
// each command by the address its button uses.

// InterpretView is a draft of commands, as the page is given it.
type InterpretView struct {
	Commands    []interpret.Command `json:"commands"`
	Explanation string              `json:"explanation"`
	// Going says a run went when the words were read: the commands are
	// taken at once, or kept for the next run.
	Going bool `json:"going"`
}

// interpreterOf is the interpreter of a project, as its configuration sets
// it up: the agent runtime's, on this computer, with the project's
// providers.
func interpreterOf(root string) (*interpret.Interpreter, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		return nil, err
	}
	runner := agent.NewRunner()
	if err := runner.UseProviders(cfg); err != nil {
		return nil, err
	}
	return &interpret.Interpreter{Runner: runner, Profile: agents.Interpreter}, nil
}

// situation is what the interpreter is told of a project: the lanes that
// are not over, the open tickets the engine has not taken up yet, and
// whether a run goes. They are the tickets a command given by a button is
// taken of (liveLane).
func (s *Server) situation(ctx context.Context, root string) (interpret.Situation, error) {
	lanes, err := engine.ReadLanes(root)
	if err != nil {
		return interpret.Situation{}, errors.New("the engine's lanes cannot be read: " + err.Error())
	}
	var out interpret.Situation
	if run, found := engine.ReadRun(root); found && run.Alive(s.opts.Now()) {
		out.Going = true
	}
	titles := map[int]string{}
	var open []int
	if tickets := s.ticketsOf(ctx, root, false).tickets; tickets != nil {
		for _, t := range tickets.Open {
			titles[t.Number] = t.Title
			open = append(open, t.Number)
		}
	}
	has := map[int]bool{}
	for _, l := range lanes {
		has[l.Issue] = true
		if l.State.Terminal() {
			continue
		}
		t := interpret.Ticket{Issue: l.Issue, Title: titles[l.Issue], State: l.State, Resolve: l.Resolve, Why: l.Why, PR: l.PR, Priority: l.Priority, Hold: l.Hold}
		if l.State == engine.Paused {
			t.Was = l.Resume
		}
		if !l.Pinned.IsZero() {
			// The lanes pinned at one time are a group.
			for _, other := range lanes {
				if other.Issue != l.Issue && !other.State.Terminal() && other.Pinned.Equal(l.Pinned) {
					t.Group = append(t.Group, other.Issue)
				}
			}
		}
		out.Tickets = append(out.Tickets, t)
	}
	for _, issue := range open {
		if !has[issue] {
			out.Tickets = append(out.Tickets, interpret.Ticket{Issue: issue, Title: titles[issue]})
		}
	}
	slices.SortFunc(out.Tickets, func(a, b interpret.Ticket) int { return a.Issue - b.Issue })
	return out, nil
}

// handleInterpret reads a person's words as commands, and answers with the
// draft. One sentence of a project is read at a time.
func (s *Server) handleInterpret(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.interpretMu.Lock()
	if s.interpreting[root] {
		s.interpretMu.Unlock()
		writeError(w, http.StatusConflict, "another sentence of this project is being read: wait for its draft")
		return
	}
	if s.interpreting == nil {
		s.interpreting = map[string]bool{}
	}
	s.interpreting[root] = true
	s.interpretMu.Unlock()
	defer func() {
		s.interpretMu.Lock()
		delete(s.interpreting, root)
		s.interpretMu.Unlock()
	}()

	situation, err := s.situation(r.Context(), root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	make := s.opts.Interpreter
	if make == nil {
		make = interpreterOf
	}
	in, err := make(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the interpreter cannot be set up: "+err.Error())
		return
	}
	// The runtime holds the run to the role's time; the request ends with
	// the page's, or a little after that time.
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(in.Profile.Minutes)*time.Minute+30*time.Second)
	defer cancel()
	draft, err := in.Draft(ctx, root, body.Text, situation)
	var none *interpret.Untranslated
	switch {
	case errors.As(err, &none):
		// No draft: the reason is the person's to read.
		writeError(w, http.StatusUnprocessableEntity, none.Reason)
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, InterpretView{Commands: draft.Commands, Explanation: draft.Explanation, Going: situation.Going})
	}
}
