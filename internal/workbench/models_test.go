package workbench

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// The page is given the models of the CLIs, read once in ten minutes unless
// it asks afresh; a CLI that could not be read says why.
func TestModels(t *testing.T) {
	s := newServer(t, nil)
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	s.opts.Now = func() time.Time { return now }
	asked := 0
	s.opts.Models = func(context.Context) ModelsView {
		asked++
		return ModelsView{
			Codex: CatalogView{Models: []ModelView{{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Effort: "low", Efforts: []string{"low", "max", "ultra"}}}},
			Agy:   CatalogView{Models: []ModelView{}, Error: "the agy CLI is not on the PATH"},
		}
	}
	view := decode[ModelsView](t, do(t, s, http.MethodGet, "/api/models", ""))
	if len(view.Codex.Models) != 1 || view.Codex.Models[0].Efforts[2] != "ultra" || view.Agy.Error == "" || !view.Read.Equal(now) || asked != 1 {
		t.Fatalf("view = %+v (asked %d)", view, asked)
	}
	now = now.Add(5 * time.Minute)
	decode[ModelsView](t, do(t, s, http.MethodGet, "/api/models", ""))
	if asked != 1 {
		t.Errorf("read again within ten minutes: %d", asked)
	}
	decode[ModelsView](t, do(t, s, http.MethodGet, "/api/models?fresh=1", ""))
	now = now.Add(11 * time.Minute)
	decode[ModelsView](t, do(t, s, http.MethodGet, "/api/models", ""))
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
}
