package kickoff

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// noDocker is a docker that notes what it was asked, and answers nothing.
type noDocker struct{ asked []string }

func (d *noDocker) Run(_ context.Context, _ io.Reader, _ io.Writer, args ...string) error {
	d.asked = append(d.asked, strings.Join(args, " "))
	return nil
}

func (d *noDocker) Output(_ context.Context, args ...string) (string, error) {
	d.asked = append(d.asked, strings.Join(args, " "))
	return "", nil
}

// The classifier's check says which one the project uses and at what score
// it stops a text. A judge needs nothing looked at; off is a warning; a
// name that is none is an error, as it is for a run, and one awkit took out
// says why. Docker is not asked, and no model.
func TestCheckClassifier(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	const base = "version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\nisolation: host\n"
	d := &noDocker{}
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

	// A slip of the hand is an error, as it is for a run: it is not taken
	// for a judge.
	if r := check("guardrails:\n  injection: {classifier: jugde}\n"); r.Passed || r.Warning || r.Message != `guardrails.injection.classifier is "jugde", which is no classifier (judge, off): a run does not start with it` {
		t.Errorf("a name that is none: %+v", r)
	}
	// One awkit took out is an error too, which says why and what to set.
	for gone, why := range map[string]string{
		"qwen3guard-0.6b":    "it was measured, and stopped none of awkit's attempts at its threshold",
		"prompt-guard-2-86m": "it was measured, and stopped 3% of awkit's attempts and none of InjecAgent's",
	} {
		r := check("guardrails:\n  injection: {classifier: " + gone + "}\n")
		if r.Passed || r.Warning || r.Message != "guardrails.injection.classifier is "+gone+", which was taken out of awkit: "+why+". Set it to judge or off: a run does not start with it" {
			t.Errorf("%s: %+v", gone, r)
		}
	}

	// Off is said, and is no error: the project chose it.
	if r := check("guardrails:\n  injection: {classifier: off}\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "off (guardrails.injection.classifier)") || !strings.Contains(r.Message, "the injection rules alone") {
		t.Errorf("off: %+v", r)
	}
	if len(d.asked) != 0 {
		t.Errorf("docker was asked: %v", d.asked)
	}

	// A configuration that cannot be read is another check's to say.
	if r := check("guardrails: [\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "the configuration cannot be read") {
		t.Errorf("a configuration that cannot be read: %+v", r)
	}
	if r := check("agents:\n  reviewer: {backend: nobody}\n"); !r.Passed || !r.Warning || !strings.Contains(r.Message, "the agents' settings cannot be read") {
		t.Errorf("agents that cannot be read: %+v", r)
	}
}
