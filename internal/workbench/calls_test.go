package workbench

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// answering stands in for a provider: it answers so, or fails.
type answering struct {
	text  string
	usage provider.Usage
	err   error
}

func (a answering) Name() string { return "claude" }
func (a answering) Ask(context.Context, provider.Request) (provider.Answer, error) {
	return provider.Answer{Text: a.text, Usage: a.usage, Model: "claude-sonnet-5-5"}, a.err
}

// recordCalls puts three calls on the project's record: two of a meeting,
// kept in the meeting's own file, and a failed one of a ticket's review.
func recordCalls(t *testing.T, root string) {
	t.Helper()
	ctx := calls.In(context.Background(), root)
	meeting := calls.With(ctx, calls.For{Source: calls.SourceCouncil, Plan: "p1"})
	kept := ".ai/state/council/p1/calls/001-topic-scope-documents-skeptic.md"
	write(t, root, kept, "# topic scope documents skeptic\n\n## prompt\n\nwrite it\n\n## answer\n\n<<<DOCUMENT docs/qa/risks.md>>>\n")
	if _, err := calls.Ask(calls.KeptAt(calls.With(meeting, calls.For{Topic: "scope", Step: "topic scope documents skeptic", Role: "skeptic"}), kept),
		answering{text: "<<<DOCUMENT docs/qa/risks.md>>>", usage: provider.Usage{InputTokens: 1000, CachedTokens: 9000, OutputTokens: 4000, USD: 0.12}}, provider.Request{Model: "sonnet", Prompt: "write it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := calls.Ask(calls.With(meeting, calls.For{Step: "owner W3, W4 review", Role: "owner"}),
		answering{text: "{}", usage: provider.Usage{InputTokens: 70000, CachedTokens: 600, OutputTokens: 98000, USD: 1.27}}, provider.Request{Model: "sonnet", Prompt: "review"}); err != nil {
		t.Fatal(err)
	}
	review := calls.With(ctx, calls.For{Source: calls.SourceEngine, Issue: 12, Role: "reviewer"})
	if _, err := calls.Ask(review, answering{err: errors.New("You've hit your usage limit")}, provider.Request{Model: "haiku", Prompt: "review the diff"}); err == nil {
		t.Fatal("the failing call did not fail")
	}
}

// The page "AI 呼叫" reads the record: the newest first, filtered, added up,
// and one call with what it was asked and answered.
func TestCalls(t *testing.T) {
	s, root, base := added(t, nil)
	recordCalls(t, root)

	view := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls", ""))
	if len(view.Calls) != 3 || view.More != 0 || view.Calls[0].For.Issue != 12 || view.Calls[2].For.Role != "skeptic" {
		t.Fatalf("calls = %+v", view.Calls)
	}
	if view.Totals.Calls != 3 || view.Totals.Errors != 1 || view.Totals.Output != 102000 || view.Totals.USD < 1.38 || view.Totals.USD > 1.40 {
		t.Errorf("totals = %+v", view.Totals)
	}
	c := view.Choices
	if strings.Join(c.Plans, ",") != "p1" || strings.Join(c.Roles, ",") != "owner,reviewer,skeptic" || strings.Join(c.Sources, ",") != "council,engine" || len(c.Issues) != 1 || c.Issues[0] != 12 {
		t.Errorf("choices = %+v", c)
	}

	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?plan=p1", "")); len(v.Calls) != 2 || v.Totals.Calls != 2 {
		t.Errorf("of plan p1: %d", len(v.Calls))
	}
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?issue=12&status=error", "")); len(v.Calls) != 1 || v.Calls[0].Status != calls.StatusError {
		t.Errorf("of ticket 12 that failed: %+v", v.Calls)
	}
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?limit=1", "")); len(v.Calls) != 1 || v.More != 2 || v.Totals.Calls != 3 {
		t.Errorf("one of three: %d, more %d", len(v.Calls), v.More)
	}
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?since=2h", "")); len(v.Calls) != 3 {
		t.Errorf("since two hours ago: %d", len(v.Calls))
	}
	for _, bad := range []string{"since=yesterday", "issue=x"} {
		if w := do(t, s, http.MethodGet, base+"/calls?"+bad, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}

	stats := decode[StatsView](t, do(t, s, http.MethodGet, base+"/calls/stats?by=role&plan=p1", ""))
	if stats.By != "role" || len(stats.Groups) != 2 || stats.Groups[0].Key != "owner" || stats.Groups[0].Output != 98000 || stats.Totals.Calls != 2 {
		t.Errorf("stats = %+v", stats)
	}
	if w := do(t, s, http.MethodGet, base+"/calls/stats?by=weather", ""); w.Code != http.StatusBadRequest {
		t.Errorf("by weather: %d", w.Code)
	}

	// The meeting's call is kept in its own file: shown once.
	meeting := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+view.Calls[2].ID, ""))
	if meeting.Both == nil || !strings.Contains(meeting.Both.Text, "<<<DOCUMENT docs/qa/risks.md>>>") || meeting.Prompt != nil || meeting.Answer != nil {
		t.Errorf("the meeting's call: %+v", meeting)
	}
	// The ticket's is kept in the record's bodies: its prompt.
	review := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+view.Calls[0].ID, ""))
	if review.Call.Error == "" || review.Prompt == nil || review.Prompt.Text != "review the diff" {
		t.Errorf("the ticket's call: %+v", review)
	}
	if w := do(t, s, http.MethodGet, base+"/calls/nothing", ""); w.Code != http.StatusNotFound {
		t.Errorf("no such call: %d", w.Code)
	}

	// A file gone is said so, not an error.
	if err := os.Remove(filepath.Join(root, ".ai", "state", "council", "p1", "calls", "001-topic-scope-documents-skeptic.md")); err != nil {
		t.Fatal(err)
	}
	if gone := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+view.Calls[2].ID, "")); gone.Both == nil || !gone.Both.Missing {
		t.Errorf("a kept file gone: %+v", gone.Both)
	}
}
