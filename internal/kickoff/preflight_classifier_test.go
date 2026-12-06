package kickoff

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// classifierDocker answers as docker would about the image of a classifier,
// and starts nothing.
type classifierDocker struct {
	down   bool
	images map[string]bool
	asked  []string
	ran    bool
}

func (d *classifierDocker) Run(context.Context, io.Reader, io.Writer, ...string) error {
	d.ran = true
	return nil
}

func (d *classifierDocker) Output(_ context.Context, args ...string) (string, error) {
	d.asked = append(d.asked, strings.Join(args, " "))
	if args[0] != "image" {
		d.ran = true
		return "", nil
	}
	if d.down {
		return "", errors.New("cannot connect to the Docker daemon")
	}
	if d.images[args[len(args)-1]] {
		return "sha256:abc", nil
	}
	return "", nil
}

// The classifier's check says which one the project uses and at what score
// it stops a text. A judge needs nothing looked at; a model in a container
// needs docker and its image, and what is missing is an error, since no run
// starts without them; off is a warning. No container is started, and no
// model asked.
func TestCheckClassifier(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	const base = "version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\nisolation: host\n"
	d := &classifierDocker{images: map[string]bool{}}
	was := agentImageDocker
	agentImageDocker = d
	defer func() { agentImageDocker = was }()
	check := func(extra string) CheckResult {
		t.Helper()
		if err := os.WriteFile(layout.Config(root), []byte(base+extra), 0o644); err != nil {
			t.Fatal(err)
		}
		return NewPreflightChecker(layout.Config(root), "").In(root).CheckClassifier()
	}

	// Nothing said: a judge, on the reviewer's backend.
	if r := check(""); r.Name != "Injection classifier" || !r.Passed || r.Warning || r.Message != "a judge on claude-code haiku, with no tools; a text it scores 0.8 or more is stopped" {
		t.Errorf("nothing said: %+v", r)
	}
	if r := check("agents:\n  reviewer: {backend: codex}\nguardrails:\n  injection: {classifier: judge, threshold: 0.6}\n"); !r.Passed || r.Warning || r.Message != "a judge on codex, with no tools; a text it scores 0.6 or more is stopped" {
		t.Errorf("a reviewer on Codex: %+v", r)
	}
	if len(d.asked) != 0 {
		t.Errorf("docker was asked for a judge: %v", d.asked)
	}

	// A name that is none (one that was a classifier once, or a slip of the
	// hand) is an error, as it is for a run: it is not taken for a judge.
	for _, none := range []string{"qwen3guard-0.6b", "jugde"} {
		r := check("guardrails:\n  injection: {classifier: " + none + "}\n")
		if r.Passed || r.Warning || r.Message != `guardrails.injection.classifier is "`+none+`", which is no classifier (judge, prompt-guard-2-86m, off): a run does not start with it` {
			t.Errorf("%s: %+v", none, r)
		}
	}
	if len(d.asked) != 0 {
		t.Errorf("docker was asked about a classifier that is none: %v", d.asked)
	}

	// Off is said, and is no error: the project chose it.
	if r := check("guardrails:\n  injection: {classifier: off}\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "off (guardrails.injection.classifier)") || !strings.Contains(r.Message, "the injection rules alone") {
		t.Errorf("off: %+v", r)
	}

	// A model in a container.
	for _, kind := range []string{classifier.KindPromptGuard} {
		image := classifier.Image(classifier.Models[kind])
		side := "guardrails:\n  injection: {classifier: " + kind + ", threshold: 0.9}\n"
		d.down, d.images = true, map[string]bool{}
		if r := check(side); r.Passed || r.Warning || !strings.Contains(r.Message, kind+" runs in a container, and docker does not answer (cannot connect to the Docker daemon)") || !strings.Contains(r.Message, "Or set guardrails.injection.classifier: judge in .ai/config.yaml") {
			t.Errorf("%s, no docker: %+v", kind, r)
		}
		d.down = false
		if r := check(side); r.Passed || r.Warning || !strings.Contains(r.Message, "the image of "+kind+" is not built: awkit classifier build builds it") || !strings.Contains(r.Message, "guardrails.injection.classifier: judge") {
			t.Errorf("%s, not built: %+v", kind, r)
		}
		// Another model's image is not this one's.
		for other, m := range classifier.Models {
			d.images[classifier.Image(m)] = other != kind
		}
		if r := check(side); r.Passed {
			t.Errorf("%s, with the other model's image alone: %+v", kind, r)
		}
		d.images[image] = true
		if r := check(side); !r.Passed || r.Warning || r.Message != kind+", in a container on no network ("+image+"); a text it scores 0.9 or more is stopped" {
			t.Errorf("%s, built: %+v", kind, r)
		}
	}
	if d.ran {
		t.Error("a container was started, or docker asked for more than an image")
	}

	// A configuration that cannot be read is another check's to say.
	if r := check("guardrails: [\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "the configuration cannot be read") {
		t.Errorf("a configuration that cannot be read: %+v", r)
	}
	if r := check("agents:\n  reviewer: {backend: nobody}\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "the agents' settings cannot be read") {
		t.Errorf("agents that cannot be read: %+v", r)
	}
}
