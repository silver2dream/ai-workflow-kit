package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
)

// boxDocker answers a sandbox as docker would, its image built.
type boxDocker struct{}

func (boxDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }

func (boxDocker) Output(_ context.Context, args ...string) (string, error) {
	switch {
	case args[0] == "image":
		return "sha256:abc\n", nil
	case args[0] == "info":
		return "Docker Desktop\n", nil
	case args[0] == "run" && strings.Contains(strings.Join(args, " "), "--network none"):
		return "--print\n--- awkit ---\n2.1.332\n--- awkit ---\n--json\n", nil
	}
	return "", nil
}

// With isolation: container the reviewer and the resolver run in
// containers, and a run does not start without the image.
func TestNew_InContainers(t *testing.T) {
	t.Setenv(egress.DirEnv, filepath.Join(t.TempDir(), "egress"))
	was := newSandbox
	t.Cleanup(func() { newSandbox = was })
	root := t.TempDir()
	writeFile(t, root+"/.ai/config.yaml", reviewConfig+"isolation: container\n")
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)

	newSandbox = func(context.Context, sandbox.Options) (*sandbox.Sandbox, error) {
		return nil, errors.New("the agent image awkit-agent:x is not built: awkit image build builds it")
	}
	if _, err := New(Options{Root: root}); err == nil || !strings.Contains(err.Error(), "isolation is container") || !strings.Contains(err.Error(), "awkit image build") {
		t.Fatalf("no image: %v", err)
	}

	newSandbox = func(ctx context.Context, o sandbox.Options) (*sandbox.Sandbox, error) {
		o.Docker = boxDocker{}
		return sandbox.New(ctx, o)
	}
	var log strings.Builder
	e, err := New(Options{Root: root, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for name, runner := range map[string]AgentRunner{"reviewer": e.made.review.Agents, "resolver": e.made.resolve.Agents} {
		if _, ok := runner.(*sandbox.Runner); !ok {
			t.Errorf("the %s does not run in a container: %T", name, runner)
		}
	}
	if !strings.Contains(log.String(), "the Worker still runs on this computer") {
		t.Errorf("the log does not say the Worker runs on this computer: %s", log.String())
	}

	// Without it, they run on this computer.
	host := t.TempDir()
	writeFile(t, host+"/.ai/config.yaml", reviewConfig)
	e, err = New(Options{Root: host})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Journal.Close()
	if _, ok := e.made.review.Agents.(*agent.Runner); !ok {
		t.Errorf("the reviewer of a host project: %T", e.made.review.Agents)
	}
}
