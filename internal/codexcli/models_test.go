package codexcli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The catalog of codex 0.177 as it was on 2026-12-14, cut to its fields that
// are read: two models on its list out of priority order, one it hides, and
// one with no id.
const catalogOf0177 = `{"models":[
{"slug":"gpt-6.2-sol","display_name":"GPT-6.2-Sol","description":"Fast, go-to model for coding and everyday work.","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low","description":"Fast"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"}],"visibility":"list","priority":1,"base_instructions":"long text"},
{"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra","description":"Our most capable and intuitive model.","default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"},{"effort":"persistent"}],"visibility":"list","priority":0},
{"slug":"codex-auto-review","display_name":"Codex Auto Review","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"}],"visibility":"hide","priority":13},
{"slug":"","display_name":"nothing"}
]}`

func TestReadModels(t *testing.T) {
	models, err := ReadModels([]byte(catalogOf0177))
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Description: "Our most capable and intuitive model.", Effort: "low", Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Description: "Fast, go-to model for coding and everyday work.", Effort: "medium", Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
		{ID: "codex-auto-review", Name: "Codex Auto Review", Effort: "medium", Efforts: []string{"low"}, Hidden: true},
	}
	if !reflect.DeepEqual(models, want) {
		t.Errorf("models:\n%+v\nwant\n%+v", models, want)
	}
	// Every effort the catalog names is one awkit lets through.
	for _, m := range models {
		for _, e := range m.Efforts {
			if !ValidEffort(e) {
				t.Errorf("%s takes %s, which awkit refuses", m.ID, e)
			}
		}
	}
	if _, err := ReadModels([]byte("Error: not logged in")); err == nil {
		t.Error("what is no catalog was read")
	}
}

func TestModels(t *testing.T) {
	was := catalog
	t.Cleanup(func() { catalog = was })
	catalog = func(context.Context) ([]byte, error) { return []byte(catalogOf0177), nil }
	if models, err := Models(context.Background()); err != nil || len(models) != 3 {
		t.Errorf("models %v, %v", models, err)
	}
	catalog = func(context.Context) ([]byte, error) {
		return nil, errors.New("codex debug models: unrecognized subcommand 'debug'")
	}
	if _, err := Models(context.Background()); err == nil || !strings.Contains(err.Error(), "unrecognized subcommand") {
		t.Errorf("an older codex: %v", err)
	}
}
