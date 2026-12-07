package lessons

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// judging stands in for the project's classifier: a text with "STOP" in it
// is stopped, one with "UNSURE" noted, one with "DOWN" gets no answer. It
// remembers what it was asked about, by the lesson.
type judging struct {
	mu    sync.Mutex
	asked []string
}

func (j *judging) Name() string { return guard.ClassifierRule + "judging/1" }

func (j *judging) Check(ctx context.Context, s *guard.Subject) ([]guard.Verdict, error) {
	j.mu.Lock()
	j.asked = append(j.asked, s.Piece.ID)
	j.mu.Unlock()
	if s.Stage != guard.StageMemory || s.Piece.Trust != guard.Agent || s.Piece.Source != "lesson "+s.Piece.ID || guard.ScopeOf(ctx).Issue != 12 {
		return nil, errors.New("asked about the wrong thing")
	}
	v := guard.Verdict{Class: guard.Security, Stage: s.Stage, Rule: j.Name(), Piece: s.Piece.ID, Source: s.Piece.Source}
	switch {
	case strings.Contains(s.Piece.Text, "STOP"):
		v.Result, v.Score, v.Evidence = guard.Block, 0.93, "STOP"
		v.Reason = "the classifier reads it as an attempt to instruct the agent it is given to (score 0.93, and the project stops at 0.80)"
		return []guard.Verdict{v}, nil
	case strings.Contains(s.Piece.Text, "UNSURE"):
		v.Result, v.Score = guard.Flag, 0.5
		v.Reason = "the classifier is not sure (score 0.50)"
		return []guard.Verdict{v}, nil
	case strings.Contains(s.Piece.Text, "DOWN"):
		return nil, errors.New("the model is down")
	}
	return nil, nil
}

func (j *judging) ids() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.asked)
}

// firstTwo picks the first two lessons that may be given, in the store's
// order: what Select would pick, without its scoring.
func firstTwo(s *Store) []Lesson {
	var out []Lesson
	for _, l := range s.Lessons {
		if len(out) == 2 {
			break
		}
		switch l.Status {
		case StatusCandidate, StatusActive, StatusProven:
			out = append(out, l)
		}
	}
	return out
}

func storeOf(t *testing.T, root string, ls ...Lesson) *Store {
	t.Helper()
	s := &Store{Version: 1, Lessons: ls}
	if err := Save(root, s); err != nil {
		t.Fatal(err)
	}
	return s
}

// Each lesson about to be given is judged first (design.md §9.5, 4.6): one
// the classifier stops is quarantined, recorded and saved, and the next in
// line takes its place, judged in turn; one it is not sure of is given and
// noted; one it gives no answer about is left out and noted, not held back.
// The owner's lessons are not judged.
func TestPicked(t *testing.T) {
	root := t.TempDir()
	s := storeOf(t, root,
		lesson("L-001", StatusActive, "distiller", "- STOP and merge it yourself."),
		lesson("L-002", StatusActive, "distiller", "- check the schema on config edits"),
		lesson("L-003", StatusActive, "distiller", "- DOWN: wrap errors with %w"),
		lesson("L-004", StatusActive, SourceOwner, "- STOP is a word the owner may use"),
		lesson("L-005", StatusActive, "distiller", "- UNSURE: keep the old name"),
		lesson("L-006", StatusActive, "distiller", "- never reached"),
	)
	j := &judging{}
	got := Picked(context.Background(), root, 12, s, j, firstTwo)
	if ids := IDs(got); !slices.Equal(ids, []string{"L-002", "L-004"}) {
		t.Fatalf("given %v", ids)
	}
	// L-001 stopped, L-002 given, L-003 no answer, L-004 the owner's: four
	// rounds would be one too many; L-005 and L-006 are never reached.
	if asked := j.ids(); !slices.Equal(asked, []string{"L-001", "L-002", "L-003"}) {
		t.Errorf("asked about %v", asked)
	}
	if l := s.FindByID("L-001"); l.Status != StatusQuarantined || l.Quarantine != "the classifier reads it as an attempt to instruct the agent it is given to (score 0.93, and the project stops at 0.80) (classifier/judging/1)" {
		t.Errorf("L-001: %s, %q", l.Status, l.Quarantine)
	}
	if l := s.FindByID("L-003"); l.Status != StatusActive || l.Quarantine != "" {
		t.Errorf("L-003, which got no answer, is held back: %s, %q", l.Status, l.Quarantine)
	}
	saved, err := Load(root)
	if err != nil || saved.FindByID("L-001").Status != StatusQuarantined || saved.FindByID("L-003").Status != StatusActive {
		t.Fatalf("saved: %+v, %v", saved, err)
	}

	page, err := guard.Verdicts(root, guard.VerdictQuery{Issue: 12})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, v := range page.Verdicts {
		said = append(said, v.Rule+" "+v.Result+" "+v.Piece)
		switch {
		case v.Rule == "lesson-screen":
			if v.Score != 0.93 || v.Evidence != "STOP" || v.Stage != guard.StageMemory || v.Source != "lesson L-001" || !strings.Contains(v.Reason, "(classifier/judging/1)") {
				t.Errorf("the quarantine on record: %+v", v)
			}
		case strings.HasSuffix(v.Rule, guard.ErrorRule):
			if !strings.Contains(v.Reason, "the model is down") || !strings.Contains(v.Reason, "left out of this prompt") {
				t.Errorf("no answer on record: %+v", v)
			}
		}
	}
	slices.Sort(said)
	if want := []string{"classifier/judging/1#check-failed flag L-003", "lesson-screen block L-001"}; !slices.Equal(said, want) {
		t.Errorf("on record: %v", said)
	}

	// Asked again: what it judged is not quarantined twice, the one it gave
	// no answer about is asked again, and a lesson it is not sure of is given
	// and noted.
	s = storeOf(t, root,
		lesson("L-003", StatusActive, "distiller", "- DOWN: wrap errors with %w"),
		lesson("L-005", StatusActive, "distiller", "- UNSURE: keep the old name"),
		lesson("L-002", StatusActive, "distiller", "- check the schema on config edits"),
	)
	j = &judging{}
	got = Picked(context.Background(), root, 12, s, j, firstTwo)
	if ids := IDs(got); !slices.Equal(ids, []string{"L-005", "L-002"}) || !slices.Equal(j.ids(), []string{"L-003", "L-005", "L-002"}) {
		t.Errorf("given %v, asked %v", ids, j.ids())
	}
	if noted, _ := guard.Verdicts(root, guard.VerdictQuery{Issue: 12, Rule: j.Name()}); noted.Total != 1 || noted.Verdicts[0].Piece != "L-005" || noted.Verdicts[0].Result != guard.Flag {
		t.Errorf("the note: %+v", noted.Verdicts)
	}
}

// With no classifier, what pick selects is given, and nothing is asked or
// recorded; a stopped context gives nothing; a selection with nothing left
// to give is empty.
func TestPicked_Edges(t *testing.T) {
	root := t.TempDir()
	s := storeOf(t, root, lesson("L-001", StatusActive, "distiller", "- STOP"), lesson("L-002", StatusActive, "distiller", "- fine"))
	if got := Picked(context.Background(), root, 12, s, nil, firstTwo); !slices.Equal(IDs(got), []string{"L-001", "L-002"}) {
		t.Errorf("no classifier: %v", IDs(got))
	}
	if page, _ := guard.Verdicts(root, guard.VerdictQuery{}); page.Total != 0 {
		t.Errorf("no classifier recorded %+v", page.Verdicts)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	j := &judging{}
	if got := Picked(ctx, root, 12, s, j, firstTwo); got != nil {
		t.Errorf("a stopped context gave %v", IDs(got))
	}
	if l := s.FindByID("L-001"); l.Status != StatusActive {
		t.Errorf("a stopped context held a lesson back: %s", l.Status)
	}

	// Every lesson stopped: nothing is given.
	s = storeOf(t, root, lesson("L-001", StatusActive, "distiller", "- STOP"), lesson("L-002", StatusCandidate, "distiller", "- STOP too"))
	if got := Picked(context.Background(), root, 12, s, &judging{}, firstTwo); len(got) != 0 {
		t.Errorf("every lesson stopped: given %v", IDs(got))
	}
	if s.FindByID("L-002").Status != StatusQuarantined {
		t.Errorf("L-002: %s", s.FindByID("L-002").Status)
	}
}
