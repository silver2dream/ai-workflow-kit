package kickoff

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// imageDocker answers as docker would about an image, and starts nothing.
type imageDocker struct {
	down   bool
	images map[string]bool
	ran    bool
}

func (d *imageDocker) Run(context.Context, io.Reader, io.Writer, ...string) error {
	d.ran = true
	return nil
}

func (d *imageDocker) Output(_ context.Context, args ...string) (string, error) {
	switch args[0] {
	case "version":
		if d.down {
			return "", errors.New("cannot connect to the Docker daemon")
		}
		return "29.4.2", nil
	case "image":
		if d.images[args[len(args)-1]] {
			return "sha256:abc", nil
		}
		return "", nil
	}
	d.ran = true
	return "", nil
}

// The agent image's check: docker that does not answer, an image not built,
// and one built, with what its build found, and no container started. Where
// the agents run on this computer (isolation: host) it warns at most; where
// they run in containers, which is where they run unless the configuration
// says host, a missing image or docker is an error that says both ways out.
func TestCheckAgentImage(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Config(root), []byte("version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\nisolation: host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := container.PlanOf(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	d := &imageDocker{down: true, images: map[string]bool{}}
	was := agentImageDocker
	agentImageDocker = d
	defer func() { agentImageDocker = was }()
	check := func() CheckResult { return NewPreflightChecker(layout.Config(root), "").In(root).CheckAgentImage() }

	if r := check(); !ImageNoDocker.Is(r.Said) || r.Facts.(ImageErrorFacts).Image != plan.Image || !strings.Contains(r.Facts.(ImageErrorFacts).Error, "docker does not answer") ||
		!r.Passed || !r.Warning || !strings.Contains(r.Message, "docker does not answer") || !strings.Contains(r.Message, "Container mode, which runs the agents in "+plan.Image+", needs it") {
		t.Errorf("no docker: %+v", r)
	}
	d.down = false
	if r := check(); !ImageNotBuilt.Is(r.Said) || r.Facts != (ImageFacts{Image: plan.Image}) || !r.Passed || !r.Warning || r.Message != plan.Image+" is not built: awkit image build builds it" {
		t.Errorf("not built: %+v", r)
	}
	d.images[plan.Image] = true
	if r := check(); !ImageBuiltUntried.Is(r.Said) || r.Facts != (ImageFacts{Image: plan.Image}) || !r.Passed || r.Warning || r.Message != plan.Image+" is built; awkit image build tries what it runs" {
		t.Errorf("built, untried: %+v", r)
	}
	state := filepath.Join(root, filepath.FromSlash(container.StateFile))
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		t.Fatal(err)
	}
	built := `{"image":"` + plan.Image + `","versions":{"claude":"2.1.332 (Claude Code)","codex":"codex-cli 0.171.0","go":"go version go1.27.4 linux/amd64","node":"v22.23.5","git":"git version 2.47.3"}}`
	if err := os.WriteFile(state, []byte(built), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := check(); !ImageBuilt.Is(r.Said) || !reflect.DeepEqual(r.Facts, ImageBuiltFacts{Image: plan.Image, Tools: []string{"claude 2.1.332", "codex 0.171.0", "go 1.27.4", "node 22.23.5"}}) ||
		!r.Passed || r.Warning || r.Message != plan.Image+" is built (claude 2.1.332, codex 0.171.0, go 1.27.4, node 22.23.5)" {
		t.Errorf("built: %+v", r)
	}
	if d.ran {
		t.Error("a container was started")
	}

	// In containers, which is where the agents run when the configuration
	// says so and when it says nothing, a missing image or docker is an
	// error: no run starts without them. It says how to get them, and how
	// to run without.
	cfgText, _ := os.ReadFile(layout.Config(root))
	for name, isolation := range map[string]string{"nothing said": "", "container": "isolation: container\n"} {
		if err := os.WriteFile(layout.Config(root), []byte(strings.Replace(string(cfgText), "isolation: host\n", isolation, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		d.down, d.images = false, map[string]bool{}
		if r := check(); !ImageNotBuilt.Is(r.Said) || r.Passed || r.Warning || !strings.Contains(r.Message, "awkit image build builds it") || !strings.Contains(r.Message, "Or, to run the agents on this computer instead") || !strings.Contains(r.Message, "set `isolation: host` in .ai/config.yaml") {
			t.Errorf("%s: not built: %+v", name, r)
		}
		d.down = true
		if r := check(); !ImageNoDocker.Is(r.Said) || r.Passed || !strings.Contains(r.Message, "docker does not answer") || !strings.Contains(r.Message, "set `isolation: host`") {
			t.Errorf("%s: no docker: %+v", name, r)
		}
		d.down, d.images[plan.Image] = false, true
		if r := check(); !r.Passed || strings.Contains(r.Message, "isolation: host") {
			t.Errorf("%s: built: %+v", name, r)
		}
	}
}
