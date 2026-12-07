package workbench

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// What the guardrails found, and allowing a piece, from the workbench
// (design.md §9.8, "設計（4.5）"): the verdicts on record by ticket, by rule
// and by result, as `awkit verdicts` reads them; and the owner's leave to
// give the agents a piece the injection rules or the classifier stopped,
// with the lane it held up resumed in the same click.

// FamilyCount is how many verdicts of a family a query matches but for its
// rule.
type FamilyCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// VerdictsView is a page of the verdicts on record.
type VerdictsView struct {
	Verdicts []guard.OnRecord `json:"verdicts"`
	Total    int              `json:"total"`
	// Families are in the order a person is shown them, each that has any.
	Families []FamilyCount `json:"families"`
	Next     string        `json:"next,omitempty"`
	// Waiting are the tickets whose lanes wait for a person because the
	// guard stopped what an agent was to read: allowing the piece is half
	// of letting one go on.
	Waiting []int `json:"waiting"`
	// Resuming are the tickets the inbox holds a resume of that the engine
	// has not taken yet: one of Waiting that is resuming is given already.
	Resuming []int `json:"resuming"`
}

// AllowedView is the pieces the owner allowed, the newest first.
type AllowedView struct {
	Allowed []guard.Allowance `json:"allowed"`
}

// AllowView is what came of allowing a piece.
type AllowView struct {
	Allowance guard.Allowance `json:"allowance"`
	// Already says it was allowed before: the first leave is kept.
	Already bool `json:"already,omitempty"`
	// Resume is the command that resumed the lane the request named.
	Resume *LaneCommandView `json:"resume,omitempty"`
}

// fullDigest is a piece's digest as the workbench names it: whole.
var fullDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// handleVerdicts gives a page of the verdicts on record:
// ?issue=&rule=&blocked=1&digest=&before=&limit=.
func (s *Server) handleVerdicts(w http.ResponseWriter, r *http.Request, root string) {
	query := r.URL.Query()
	var q guard.VerdictQuery
	for name, into := range map[string]*int{"issue": &q.Issue, "limit": &q.Limit} {
		value := query.Get(name)
		if value == "" {
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s is a number, not %q", name, value))
			return
		}
		*into = n
	}
	switch blocked := query.Get("blocked"); blocked {
	case "", "0", "false":
	case "1", "true":
		q.Blocked = true
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("blocked is 1 or 0, not %q", blocked))
		return
	}
	q.Rule = strings.TrimSpace(query.Get("rule"))
	q.Digest = strings.ToLower(strings.TrimSpace(query.Get("digest")))
	q.Before = query.Get("before")
	page, err := guard.Verdicts(root, q)
	if err != nil {
		status := http.StatusInternalServerError
		if q.Before != "" && strings.Contains(err.Error(), "is no place in the record") {
			status = http.StatusBadRequest
		}
		writeError(w, status, "the verdicts cannot be read: "+err.Error())
		return
	}
	view := VerdictsView{Verdicts: page.Verdicts, Total: page.Total, Families: []FamilyCount{}, Next: page.Next, Waiting: []int{}, Resuming: []int{}}
	for _, f := range guard.Families {
		if n := page.Families[f.Key]; n > 0 {
			view.Families = append(view.Families, FamilyCount{Key: f.Key, Count: n})
		}
	}
	if n := page.Families[guard.FamilyOther]; n > 0 {
		view.Families = append(view.Families, FamilyCount{Key: guard.FamilyOther, Count: n})
	}
	lanes, _ := engine.ReadLanes(root)
	for _, l := range lanes {
		if waitsForGuard(l) {
			view.Waiting = append(view.Waiting, l.Issue)
		}
	}
	slices.Sort(view.Waiting)
	pending, _ := engine.Pending(root)
	for _, c := range pending {
		if c.Kind == engine.CommandResume && c.Issue > 0 && !slices.Contains(view.Resuming, c.Issue) {
			view.Resuming = append(view.Resuming, c.Issue)
		}
	}
	slices.Sort(view.Resuming)
	writeJSON(w, http.StatusOK, view)
}

// waitsForGuard says whether a lane waits for a person because the guard
// stopped what an agent was to read.
func waitsForGuard(l engine.Lane) bool {
	return l.State == engine.NeedsYou && l.Why == engine.WhyGuardBlocked
}

// handleAllowed lists the pieces the owner allowed.
func (s *Server) handleAllowed(w http.ResponseWriter, r *http.Request, root string) {
	list, err := guard.OpenAllowed(root).List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the pieces let through cannot be read: "+err.Error())
		return
	}
	if list == nil {
		list = []guard.Allowance{}
	}
	writeJSON(w, http.StatusOK, AllowedView{Allowed: list})
}

// handleAllow allows a piece the guard stopped, named by its digest, from
// the newest verdict on record that stopped it; and, when the request names
// a ticket to resume, resumes its lane, which must wait because the guard
// stopped what an agent was to read.
func (s *Server) handleAllow(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Digest string `json:"digest"`
		// Resume is the ticket whose lane is resumed once the piece is
		// allowed; 0 is none.
		Resume int `json:"resume"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	digest := strings.ToLower(strings.TrimSpace(body.Digest))
	if !fullDigest.MatchString(digest) {
		writeError(w, http.StatusBadRequest, "a piece is named by its whole digest: 64 hex characters")
		return
	}
	if body.Resume < 0 {
		writeError(w, http.StatusBadRequest, "a ticket is named by its issue number")
		return
	}
	page, err := guard.Verdicts(root, guard.VerdictQuery{Digest: digest, Blocked: true, Limit: guard.MaxVerdicts})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the verdicts cannot be read: "+err.Error())
		return
	}
	var stopped *guard.OnRecord
	for i, v := range page.Verdicts {
		if v.Allowable {
			stopped = &page.Verdicts[i]
			break
		}
	}
	switch {
	case stopped == nil && len(page.Verdicts) > 0:
		writeError(w, http.StatusConflict, fmt.Sprintf("the piece was stopped by %s, which is not one a piece can be let through from: only what the injection rules or the classifier stopped of what an agent was to read is", page.Verdicts[0].Rule))
		return
	case stopped == nil:
		writeError(w, http.StatusNotFound, "the guard stopped no piece of that digest")
		return
	}

	s.lanesMu.Lock()
	defer s.lanesMu.Unlock()
	if body.Resume > 0 {
		lanes, err := engine.ReadLanes(root)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the engine's lanes cannot be read: "+err.Error())
			return
		}
		waits := false
		for _, l := range lanes {
			if l.Issue == body.Resume && waitsForGuard(l) {
				waits = true
			}
		}
		if !waits {
			writeError(w, http.StatusConflict, fmt.Sprintf("#%d does not wait because the guard stopped what an agent was to read: the piece is not let through", body.Resume))
			return
		}
		if givenAlready(w, root, body.Resume, engine.CommandResume) {
			return
		}
	}
	allowed := guard.OpenAllowed(root)
	view := AllowView{}
	if was, ok := allowed.Of(digest); ok {
		view.Allowance, view.Already = was, true
	} else {
		al, err := allowed.Allow(stopped.Verdict, stopped.Issue, guard.AllowedByWorkbench, s.opts.Now())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the piece cannot be let through: "+err.Error())
			return
		}
		guard.RecordAllowed(root, al, false)
		view.Allowance = al
	}
	if body.Resume == 0 {
		writeJSON(w, http.StatusOK, view)
		return
	}
	resumed, status, err := s.send(root, engine.Command{Kind: engine.CommandResume, Issue: body.Resume})
	if err != nil {
		writeError(w, status, fmt.Sprintf("the piece is let through, but #%d is not resumed: %v", body.Resume, err))
		return
	}
	view.Resume = &resumed
	writeJSON(w, status, view)
}

// handleUndoAllow takes the owner's leave for a piece back.
func (s *Server) handleUndoAllow(w http.ResponseWriter, r *http.Request, root string) {
	digest := strings.ToLower(r.PathValue("digest"))
	if !fullDigest.MatchString(digest) {
		writeError(w, http.StatusBadRequest, "a piece is named by its whole digest: 64 hex characters")
		return
	}
	allowed := guard.OpenAllowed(root)
	al, ok := allowed.Of(digest)
	if !ok {
		writeError(w, http.StatusNotFound, "no piece of that digest was let through")
		return
	}
	undone, err := allowed.Undo(digest)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the leave cannot be taken back: "+err.Error())
		return
	}
	if !undone {
		writeError(w, http.StatusNotFound, "no piece of that digest was let through")
		return
	}
	guard.RecordAllowed(root, al, true)
	writeJSON(w, http.StatusOK, AllowView{Allowance: al})
}
