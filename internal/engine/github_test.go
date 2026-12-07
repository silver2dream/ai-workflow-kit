package engine

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// gh gives only the fields it is asked for: every field of an issue the
// engine reads is asked for. The implementer's commit and pull request take
// the issue's title, which gh gave none of when it was not asked.
func TestGitHub_AsksForWhatItReads(t *testing.T) {
	asked := strings.Split(issueFields, ",")
	issue := reflect.TypeOf(ghIssue{})
	for i := range issue.NumField() {
		name, _, _ := strings.Cut(issue.Field(i).Tag.Get("json"), ",")
		if !slices.Contains(asked, name) {
			t.Errorf("the engine reads the issue's %s, and does not ask gh for it (%s)", name, issueFields)
		}
	}
	if ticket := (ghIssue{Number: 3, Title: "[feat] score", Body: "b", State: "CLOSED"}).ticket(); ticket.Title != "[feat] score" || !ticket.Closed {
		t.Errorf("ticket %+v", ticket)
	}
}

// pointsAt is a reader that points at its quote wherever a text holds it.
type pointsAt struct{ quote, kind string }

func (pointsAt) Name() string { return "points-at/1" }

func (p pointsAt) Find(_ context.Context, text string) ([]guard.Finding, error) {
	if strings.Contains(text, p.quote) {
		return []guard.Finding{{Quote: p.quote, Kind: p.kind, Reason: "a customer"}}, nil
	}
	return nil, nil
}

// What the engine says on a ticket is read for personal data as every text
// a run writes to GitHub is, and the reading and what was masked are on
// record with that ticket, whatever the context of the call named.
func TestGitHub_ACommentIsOnRecordWithItsTicket(t *testing.T) {
	said := func(ctx context.Context, x guard.Examination) {
		scope := guard.ScopeOf(ctx)
		guard.RecordExamined(scope.StateRoot, x, scope.Issue)
	}
	guard.SetOutbound(&guard.Outbound{Reader: &guard.Examiner{Finder: pointsAt{"Wei Chen", guard.PersonalName}, Said: said}})
	t.Cleanup(func() { guard.SetOutbound(nil) })
	root := t.TempDir()
	ctx := guard.WithScope(context.Background(), guard.Scope{StateRoot: root, Issue: 3})
	if err := NewGitHub("ai-task", time.Minute).Comment(ctx, 7, "Asked for by Wei Chen."); err != nil {
		t.Fatal(err)
	}
	examined := eventsWith(t, root, `"type":"guardrail_examined"`)
	masked := eventsWith(t, root, `"rule":"personal-data/1#name"`)
	if len(examined) != 1 || !strings.Contains(examined[0], `"issue_id":7`) || !strings.Contains(examined[0], `"source":"gh issue comment"`) {
		t.Errorf("the reading on record: %q", examined)
	}
	if len(masked) != 1 || !strings.Contains(masked[0], `"issue_id":7`) {
		t.Errorf("the mask on record: %q", masked)
	}
}
