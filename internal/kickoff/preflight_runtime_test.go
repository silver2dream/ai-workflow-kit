package kickoff

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// serverDocker answers `docker version` as a server with this runc would.
type serverDocker struct {
	runc string
	down bool
}

func (d serverDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }

func (d serverDocker) Output(_ context.Context, args ...string) (string, error) {
	if d.down || args[0] != "version" {
		return "", errors.New("cannot connect to the Docker daemon")
	}
	components := `{"Name":"Engine","Version":"29.4.2"}`
	if d.runc != "" {
		components += `,{"Name":"runc","Version":"` + d.runc + `"}`
	}
	return `{"Version":"29.4.2","Components":[` + components + `]}`, nil
}

// The check of what runs the containers: a runc that has the fixes of the
// known escapes, one that is older (with each escape and the release that
// fixes it), one whose version cannot be told. A warning at most, and
// nothing said where the agents do not run in containers or docker does not
// answer.
func TestCheckContainerRuntime(t *testing.T) {
	project := func(isolation string) string {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := "version: \"1.3\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\nisolation: " + isolation + "\n"
		if err := os.WriteFile(layout.Config(root), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	was := agentImageDocker
	defer func() { agentImageDocker = was }()
	check := func(d container.Docker, isolation string) CheckResult {
		agentImageDocker = d
		root := project(isolation)
		return NewPreflightChecker(layout.Config(root), "").In(root).CheckContainerRuntime()
	}

	r := check(serverDocker{runc: "1.6.0"}, "container")
	if r.Name != "Container runtime" || !r.Passed || r.Warning || r.Message != "runc 1.6.0 (Docker 29.4.2) has the fixes of the container escapes awkit knows of (as of "+container.EscapesReviewed+")" {
		t.Errorf("a runc with every fix: %+v", r)
	}

	r = check(serverDocker{runc: "1.3.5"}, "container")
	if !r.Passed || !r.Warning || !strings.HasPrefix(r.Message, "runc 1.3.5 (Docker 29.4.2) is older than the releases that fix CVE-2026-119101 (") ||
		!strings.Contains(r.Message, "awkit restores none") || !strings.Contains(r.Message, "fixed in runc 1.3.7") ||
		!strings.HasSuffix(r.Message, ". Update Docker (the list is as of "+container.EscapesReviewed+")") {
		t.Errorf("a runc behind one escape: %+v", r)
	}
	r = check(serverDocker{runc: "1.1.11"}, "container")
	for _, want := range []string{"CVE-2024-21626", "fixed in runc 1.1.12", "CVE-2025-31133, CVE-2025-52565, CVE-2025-52881", "no release of its line has the fix", ", and CVE-2026-119101"} {
		if !r.Warning || !strings.Contains(r.Message, want) {
			t.Errorf("a runc behind every escape lacks %q: %+v", want, r)
		}
	}

	r = check(serverDocker{}, "container")
	if !r.Passed || !r.Warning || !strings.Contains(r.Message, "Docker 29.4.2 does not say which runc it runs containers with") {
		t.Errorf("a server that names no runc: %+v", r)
	}
	r = check(serverDocker{runc: "nightly"}, "container")
	if !r.Passed || !r.Warning || !strings.Contains(r.Message, `the version of runc ("nightly", Docker 29.4.2) cannot be read`) {
		t.Errorf("a version that cannot be read: %+v", r)
	}

	// Nothing to say: the agents run on this computer, or docker does not
	// answer (the agent image's check says that).
	if r := check(serverDocker{runc: "1.1.11"}, "host"); r != (CheckResult{}) {
		t.Errorf("isolation: host: %+v", r)
	}
	if r := check(serverDocker{down: true}, "container"); r != (CheckResult{}) {
		t.Errorf("docker does not answer: %+v", r)
	}
}
