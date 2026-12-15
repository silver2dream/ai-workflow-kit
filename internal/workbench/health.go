package workbench

import (
	"context"
	"net/http"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/doctor"
	"github.com/silver2dream/ai-workflow-kit/internal/reset"
)

// CheckView is one check of `awkit doctor`: which check, what it found and
// the facts the page says it with (docs/developer/specs/setup-checks), how it
// stands, and the terminal's message.
type CheckView struct {
	ID    string `json:"id"`
	Found string `json:"found"`
	Facts any    `json:"facts"`
	// Name is the check's name in the terminal.
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	// CanClean says the page clears what the check found, as awkit reset
	// does, by CleanKey.
	CanClean bool   `json:"can_clean,omitempty"`
	CleanKey string `json:"clean_key,omitempty"`
}

// checkViews are the checks of the doctor as the page reads them.
func checkViews(results []doctor.CheckResult) []CheckView {
	checks := []CheckView{}
	for _, c := range results {
		checks = append(checks, CheckView{
			ID: c.ID, Found: c.Found, Facts: c.Facts, Name: c.Name, Status: c.Status, Message: c.Message,
			CanClean: c.CanClean, CleanKey: c.CleanKey,
		})
	}
	return checks
}

// handleHealth is awkit doctor, both halves: what a run needs (setup), and
// what earlier runs left behind (state).
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request, root string) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	setup := checkViews(doctor.Setup(s.opts.SetupProbe(root)))
	state := checkViews(doctor.New(root).RunAll(ctx))
	writeJSON(w, http.StatusOK, map[string]any{"setup": setup, "state": state})
}

// cleaners clear what earlier runs left behind, by the key a check gives:
// what awkit reset does with the flag of that name.
var cleaners = map[string]func(ctx context.Context, r *reset.Resetter) []reset.Result{
	"state":      func(_ context.Context, r *reset.Resetter) []reset.Result { return r.ResetState() },
	"attempts":   func(_ context.Context, r *reset.Resetter) []reset.Result { return r.ResetAttempts() },
	"stop":       func(_ context.Context, r *reset.Resetter) []reset.Result { return []reset.Result{r.ResetStop()} },
	"lock":       func(_ context.Context, r *reset.Resetter) []reset.Result { return []reset.Result{r.ResetLock()} },
	"deprecated": func(_ context.Context, r *reset.Resetter) []reset.Result { return r.ResetDeprecated() },
	"temp":       func(_ context.Context, r *reset.Resetter) []reset.Result { return r.CleanTemp() },
	"sessions":   func(_ context.Context, r *reset.Resetter) []reset.Result { return r.CleanSessions() },
	"orphans":    func(_ context.Context, r *reset.Resetter) []reset.Result { return r.CleanOrphans() },
	"label:review-failed": func(ctx context.Context, r *reset.Resetter) []reset.Result {
		return r.ResetGitHubLabel(ctx, "review-failed", "pr-ready")
	},
}

// CleanView is what clearing did: each thing it cleared, or could not.
type CleanView struct {
	Results []CleanResult `json:"results"`
}

// CleanResult is a thing cleared: what, whether it was, and what awkit
// reset said of it.
type CleanResult struct {
	Name    string `json:"name"`
	Done    bool   `json:"done"`
	Message string `json:"message"`
}

// handleClean clears what a check found that earlier runs left behind. A run
// that is going counts on it: nothing is cleared while one is.
func (s *Server) handleClean(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Key string `json:"clean_key"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	clean, ok := cleaners[body.Key]
	if !ok {
		writeError(w, http.StatusBadRequest, "nothing is cleared by "+body.Key)
		return
	}
	s.cleanMu.Lock()
	defer s.cleanMu.Unlock()
	if going, _ := s.runGoing(root); going {
		writeError(w, http.StatusConflict, "a run is going in this project: what it left is cleared once it ends")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	view := CleanView{Results: []CleanResult{}}
	for _, done := range clean(ctx, reset.New(root)) {
		view.Results = append(view.Results, CleanResult{Name: done.Name, Done: done.Success, Message: done.Message})
	}
	writeJSON(w, http.StatusOK, view)
}
