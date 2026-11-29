package workbench

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
)

// The owner's gate in the workbench (design.md §10, task 2.5b): what the
// owner is shown of a change that waits for their approval, and their
// approval or return, given to the engine as `awkit lane` gives it.

// prFields are what is asked of a pull request: what the merge queue reads,
// and its page.
const prFields = "state,headRefOid,baseRefName,url,statusCheckRollup"

// prFresh is how long what GitHub said of a pull request is shown again
// without asking: every open sheet asks, and GitHub counts the asking.
const prFresh = 30 * time.Second

// askPRWithGhIn asks gh, in the project's folder, about a pull request.
func askPRWithGhIn(ctx context.Context, root string, pr int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", strconv.Itoa(pr), "--json", prFields)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	return out, nil
}

type prCache struct {
	at  time.Time
	pr  engine.PullRequest
	err string
}

// pullRequest is a project's pull request as GitHub has it, asked at most
// once in prFresh; or why it could not be asked.
func (s *Server) pullRequest(ctx context.Context, root string, number int) (*engine.PullRequest, string) {
	key := root + "#" + strconv.Itoa(number)
	now := s.opts.Now()
	s.prsMu.Lock()
	cached, ok := s.prs[key]
	s.prsMu.Unlock()
	if !ok || now.Sub(cached.at) >= prFresh || now.Before(cached.at) {
		cached = prCache{at: now}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := s.opts.AskPR(ctx, root, number)
		cancel()
		if err == nil {
			cached.pr, err = engine.ParsePR(out)
		}
		if err != nil {
			cached.err = "GitHub cannot be asked about PR #" + strconv.Itoa(number) + ": " + err.Error()
		}
		s.prsMu.Lock()
		s.prs[key] = cached
		s.prsMu.Unlock()
	}
	if cached.err != "" {
		return nil, cached.err
	}
	pr := cached.pr
	return &pr, ""
}

// ApprovalView is what the owner is shown of a lane that waits for their
// approval: what the engine kept of it, and its pull request as GitHub has
// it now.
type ApprovalView struct {
	engine.Approval
	// PR is nil when GitHub could not be asked; PRProblem says why.
	PR        *engine.PullRequest `json:"pr,omitempty"`
	PRProblem string              `json:"pr_problem,omitempty"`
}

// laneIssue is the issue a request names; 0 when it names none.
func laneIssue(r *http.Request) int {
	issue, err := strconv.Atoi(r.PathValue("issue"))
	if err != nil || issue < 1 {
		return 0
	}
	return issue
}

// waitingLane reads what the owner is shown of the lane of an issue, and
// says, as an answer, why there is nothing to approve: no lane, or one that
// does not wait for approval.
func waitingLane(w http.ResponseWriter, root string, issue int) (engine.Approval, bool) {
	if issue == 0 {
		writeError(w, http.StatusBadRequest, "a ticket is named by its issue number")
		return engine.Approval{}, false
	}
	a, ok, err := engine.ApprovalOf(root, issue)
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "the engine's lanes cannot be read: "+err.Error())
		return engine.Approval{}, false
	case !ok:
		writeError(w, http.StatusNotFound, fmt.Sprintf("#%d has no lane: the engine has not taken it up", issue))
		return engine.Approval{}, false
	case a.Lane.State != engine.AwaitingApproval:
		// Approved or returned already, here or in a terminal: the page
		// shows the lane as it is.
		writeError(w, http.StatusConflict, fmt.Sprintf("#%d does not wait for approval: it is %s", issue, a.Lane.State))
		return engine.Approval{}, false
	}
	return a, true
}

func (s *Server) handleApproval(w http.ResponseWriter, r *http.Request, root string) {
	a, ok := waitingLane(w, root, laneIssue(r))
	if !ok {
		return
	}
	view := ApprovalView{Approval: a}
	if a.Lane.PR > 0 {
		view.PR, view.PRProblem = s.pullRequest(r.Context(), root, a.Lane.PR)
	} else {
		view.PRProblem = "the lane has no pull request"
	}
	writeJSON(w, http.StatusOK, view)
}

// LaneCommandView is what became of an approval or a return the page gave.
type LaneCommandView struct {
	Command engine.Command `json:"command"`
	// Going says a run was going, and was asked; Answered says it answered
	// in time, with Reply. Without a run, the next one takes the command.
	Going    bool          `json:"going"`
	Answered bool          `json:"answered"`
	Reply    *engine.Reply `json:"reply,omitempty"`
}

// handleLaneCommand gives the engine the owner's approval or return of a
// lane that waits for it: at once when a run goes, as `awkit lane` does;
// otherwise to the inbox, which the next run takes first.
func (s *Server) handleLaneCommand(kind string) func(w http.ResponseWriter, r *http.Request, root string) {
	return func(w http.ResponseWriter, r *http.Request, root string) {
		var body struct {
			// Note is the owner's reason for a return.
			Note string `json:"note"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		note := strings.TrimSpace(body.Note)
		if note != "" && kind != engine.CommandReject {
			writeError(w, http.StatusBadRequest, "a note goes with a return")
			return
		}
		if utf8.RuneCountInString(note) > lanenote.MaxText {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("the note is longer than %d characters", lanenote.MaxText))
			return
		}
		// One at a time: two clicks are one command.
		s.lanesMu.Lock()
		defer s.lanesMu.Unlock()
		issue := laneIssue(r)
		a, ok := waitingLane(w, root, issue)
		if !ok {
			return
		}
		for _, c := range a.Pending {
			if c.Kind == engine.CommandApprove || c.Kind == engine.CommandReject {
				writeError(w, http.StatusConflict, fmt.Sprintf("#%d has been given to the engine already (%s, %s), and it has not answered yet", issue, c.Kind, c.ID))
				return
			}
		}
		c := engine.Command{Kind: kind, Issue: issue, By: "the workbench"}
		if note != "" {
			c.Args = map[string]string{"note": note}
		}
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
}
