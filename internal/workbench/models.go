package workbench

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/codexcli"
)

// The models a person picks from on the settings page, from the CLIs of
// this computer: codex's catalog (`codex debug models`) and agy's list (`agy
// models`). Neither asks a model. The Claude CLI takes its aliases, which the
// page knows.

// CatalogView is the models of one CLI, or why there are none.
type CatalogView struct {
	Models []ModelView `json:"models"`
	// Error says why the list could not be read: the CLI is not there, not
	// logged in, or did not answer in time.
	Error string `json:"error,omitempty"`
}

// ModelView is a model to pick.
type ModelView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Effort is how hard it thinks when told nothing, and Efforts the ones
	// it takes; none for a CLI whose models say nothing of it (agy's names
	// carry it).
	Effort  string   `json:"effort,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
	// Hidden is a model the CLI keeps off its own list.
	Hidden bool `json:"hidden,omitempty"`
}

// ModelsView is the models of the CLIs, and when they were read.
type ModelsView struct {
	Codex CatalogView `json:"codex"`
	Agy   CatalogView `json:"agy"`
	Read  time.Time   `json:"read"`
}

// modelsFor is how long what was read is given again.
const modelsFor = 10 * time.Minute

// modelsCache is the models as last read.
type modelsCache struct {
	mu   sync.Mutex
	view *ModelsView
}

// readModels asks both CLIs at once.
func readModels(ctx context.Context) ModelsView {
	var view ModelsView
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		models, err := codexcli.Models(ctx)
		view.Codex.Models = []ModelView{}
		if err != nil {
			view.Codex.Error = err.Error()
			return
		}
		for _, m := range models {
			view.Codex.Models = append(view.Codex.Models, ModelView{ID: m.ID, Name: m.Name, Description: m.Description, Effort: m.Effort, Efforts: m.Efforts, Hidden: m.Hidden})
		}
	}()
	go func() {
		defer wg.Done()
		models, err := agycli.Models(ctx)
		view.Agy.Models = []ModelView{}
		if err != nil {
			view.Agy.Error = err.Error()
			return
		}
		for _, m := range models {
			view.Agy.Models = append(view.Agy.Models, ModelView{ID: m.ID, Name: m.Name})
		}
	}()
	wg.Wait()
	return view
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	s.modelsCache.mu.Lock()
	defer s.modelsCache.mu.Unlock()
	now := s.opts.Now()
	if cached := s.modelsCache.view; cached != nil && r.URL.Query().Get("fresh") == "" && now.Sub(cached.Read) < modelsFor {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	view := s.opts.Models(r.Context())
	view.Read = now
	s.modelsCache.view = &view
	writeJSON(w, http.StatusOK, view)
}
