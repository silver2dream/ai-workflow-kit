package codexcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Model is a model of this codex's catalog, as `codex debug models` gives
// it: what a person picks from.
type Model struct {
	// ID is what codex is told (-m); Name what a person reads.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Effort is how hard it thinks when told nothing; Efforts are the ones
	// it takes, as codex names them.
	Effort  string   `json:"effort,omitempty"`
	Efforts []string `json:"efforts"`
	// Hidden is a model codex keeps off its own list: one for its own use,
	// or an old one.
	Hidden bool `json:"hidden,omitempty"`
}

// ReadModels reads the catalog `codex debug models` prints, in codex's
// order. A model with no id is passed over.
func ReadModels(data []byte) ([]Model, error) {
	var catalog struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Description string `json:"description"`
			Default     string `json:"default_reasoning_level"`
			Levels      []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
			Visibility string `json:"visibility"`
			Priority   int    `json:"priority"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("codex's catalog of models cannot be read: %w", err)
	}
	type ranked struct {
		Model
		priority int
	}
	var all []ranked
	for _, m := range catalog.Models {
		id := strings.TrimSpace(m.Slug)
		if id == "" {
			continue
		}
		model := Model{ID: id, Name: strings.TrimSpace(m.DisplayName), Description: strings.TrimSpace(m.Description),
			Effort: m.Default, Efforts: []string{}, Hidden: m.Visibility != "" && m.Visibility != "list"}
		if model.Name == "" {
			model.Name = id
		}
		for _, level := range m.Levels {
			if e := strings.TrimSpace(level.Effort); e != "" {
				model.Efforts = append(model.Efforts, e)
			}
		}
		all = append(all, ranked{model, m.Priority})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].priority < all[j].priority })
	models := make([]Model, len(all))
	for i, r := range all {
		models[i] = r.Model
	}
	return models, nil
}

// catalog runs `codex debug models`: no model is asked. A variable for tests.
var catalog = func(ctx context.Context) ([]byte, error) {
	if _, err := exec.LookPath(Program); err != nil {
		return nil, errors.New("the codex CLI is not on the PATH")
	}
	cmd := exec.CommandContext(ctx, Program, "debug", "models")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		said := strings.TrimSpace(stderr.String())
		if said == "" {
			said = err.Error()
		}
		return nil, fmt.Errorf("codex debug models: %s", said)
	}
	return out, nil
}

// Models asks this codex for its catalog of models (`codex debug models`),
// in a minute at most. A codex older than the catalog says so.
func Models(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	data, err := catalog(ctx)
	if err != nil {
		return nil, err
	}
	return ReadModels(data)
}
