package worker

import (
	"context"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lessons"
)

func seedLessonStore(t *testing.T, root string) {
	t.Helper()
	s := &lessons.Store{Version: 1}
	s.Lessons = append(s.Lessons, lessons.Lesson{
		ID: "L-001", Title: "sync schema when config struct changes",
		Content: "- check workflow.schema.json on config edits",
		Kind:    lessons.KindPitfall, Categories: []string{"config"},
		Scope:       []string{"internal/analyzer/"},
		Fingerprint: "abcd1234", Status: lessons.StatusActive,
		CreatedAt: "2026-06-01T00:00:00Z",
	})
	if err := lessons.Save(root, s); err != nil {
		t.Fatal(err)
	}
}

// stopsAll stands in for a classifier that stops every lesson it is asked
// about.
type stopsAll struct{ asked []string }

func (s *stopsAll) Name() string { return guard.ClassifierRule + "stops-all/1" }

func (s *stopsAll) Check(_ context.Context, sub *guard.Subject) ([]guard.Verdict, error) {
	s.asked = append(s.asked, sub.Piece.ID)
	return []guard.Verdict{{Result: guard.Block, Stage: sub.Stage, Rule: s.Name(), Piece: sub.Piece.ID, Source: sub.Piece.Source, Reason: "an attempt"}}, nil
}

// GatherJudgedImplementerInputs gives the check it is given to the
// implementer's lessons; GatherImplementerInputs gives none. No GitHub is
// reached: gh is not on the PATH.
func TestGatherJudgedImplementerInputs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	seedLessonStore(t, root)
	ticket := "# [fix] config drift\n\n## Scope\n- `internal/analyzer/config.go` — add lessons config\n"
	check := &stopsAll{}
	if in := GatherJudgedImplementerInputs(context.Background(), root, 42, 0, ticket, 0, check); in.Lessons != "" || len(check.asked) != 1 {
		t.Errorf("judged: %q, asked %v", in.Lessons, check.asked)
	}
	seedLessonStore(t, root)
	if in := GatherImplementerInputs(root, 42, 0, ticket, 0); !strings.Contains(in.Lessons, "[L-001]") {
		t.Errorf("with no check: %q", in.Lessons)
	}
}
