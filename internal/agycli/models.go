package agycli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Model is a model agy lists: what it is told (--model), and its name.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ReadModels reads what `agy models` prints: a model a line, its id, a tab
// and its name. A line with no tab (what agy says while it fetches) is passed
// over.
func ReadModels(out []byte) []Model {
	models := []Model{}
	for line := range strings.SplitSeq(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		id, name, ok := strings.Cut(line, "\t")
		id, name = strings.TrimSpace(id), strings.TrimSpace(name)
		if !ok || id == "" || strings.ContainsAny(id, " \t") {
			continue
		}
		if name == "" {
			name = id
		}
		models = append(models, Model{ID: id, Name: name})
	}
	return models
}

// listModels runs `agy models`: no model is asked. A variable for tests.
var listModels = func(ctx context.Context) ([]byte, error) {
	if _, err := exec.LookPath(Program); err != nil {
		return nil, errors.New("the agy CLI is not on the PATH")
	}
	cmd := exec.CommandContext(ctx, Program, "models")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		said := strings.TrimSpace(stderr.String())
		if said == "" {
			said = err.Error()
		}
		return nil, fmt.Errorf("agy models: %s", said)
	}
	return out, nil
}

// Models asks this agy for the models it can use (`agy models`), in a minute
// at most.
func Models(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := listModels(ctx)
	if err != nil {
		return nil, err
	}
	models := ReadModels(out)
	if len(models) == 0 {
		return nil, errors.New("agy models listed none: is agy logged in? (agy, once, in a terminal)")
	}
	return models, nil
}
