package calls

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// clock sets the time the record is written with, and moves it on.
func clock(t *testing.T, at time.Time) func(time.Duration) {
	t.Helper()
	before := now
	t.Cleanup(func() { now = before })
	current := at
	now = func() time.Time { return current }
	return func(d time.Duration) { current = current.Add(d) }
}

// lines reads every line this process wrote to the project's record.
func lines(t *testing.T, root string) []map[string]any {
	t.Helper()
	var out []map[string]any
	_ = filepath.WalkDir(Dir(root), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		s := bufio.NewScanner(f)
		for s.Scan() {
			var m map[string]any
			if err := json.Unmarshal(s.Bytes(), &m); err != nil {
				t.Fatalf("a line that is not JSON: %s", s.Text())
			}
			out = append(out, m)
		}
		if err := s.Err(); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	return out
}

// A call writes its start and how it ended, in this process's file of the
// day it began, and what it was asked and answered in its folder of bodies.
func TestBeginAndEnd(t *testing.T) {
	root := t.TempDir()
	move := clock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local))
	ctx := With(In(context.Background(), root), For{Source: SourceCouncil, Plan: "20261209-tennis"})
	ctx = With(ctx, For{Step: "topic scope documents skeptic", Role: "skeptic"})

	c := Begin(ctx, "claude", ModeQuestion, "sonnet", "high")
	c.Asked("write the documents")
	move(90 * time.Second)
	c.End(Ended{Answer: "# Scope", Usage: Usage{Input: 10, Cached: 140000, Output: 128000, Turns: 2, USD: 2.5}})
	c.End(Ended{Status: StatusError})

	written := lines(t, root)
	if len(written) != 2 || written[0]["kind"] != KindStart || written[1]["kind"] != KindCall {
		t.Fatalf("lines = %v", written)
	}
	file := fileOf(root, time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local))
	if _, err := os.Stat(file); err != nil || !strings.Contains(filepath.ToSlash(file), "/calls/2026-12-09/") {
		t.Errorf("the record is not in the day's folder: %s %v", file, err)
	}
	all, err := Read(root, Query{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("read %d calls", len(all))
	}
	r := all[0]
	if r.V != Version || r.ID != c.ID() || r.Status != StatusOK || r.MS != 90000 || r.Provider != "claude" || r.Mode != ModeQuestion || r.Model != "sonnet" || r.Effort != "high" {
		t.Errorf("record = %+v", r)
	}
	if r.For != (For{Source: SourceCouncil, Plan: "20261209-tennis", Step: "topic scope documents skeptic", Role: "skeptic"}) {
		t.Errorf("for = %+v", r.For)
	}
	if r.Usage == nil || r.Usage.Output != 128000 || r.Usage.USD != 2.5 || !r.Usage.USDKnown || r.By.PID != os.Getpid() {
		t.Errorf("usage = %+v, by %+v", r.Usage, r.By)
	}
	prompt, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Prompt.Kept)))
	if err != nil || string(prompt) != "write the documents" || r.Prompt.Bytes != len(prompt) || len(r.Prompt.SHA256) != 64 {
		t.Errorf("prompt = %+v, %q, %v", r.Prompt, prompt, err)
	}
	answer, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Answer.Kept)))
	if err != nil || string(answer) != "# Scope" || !strings.HasPrefix(r.Answer.Kept, ".ai/state/calls/bodies/2026-12-09/"+r.ID+"/") {
		t.Errorf("answer = %+v, %q, %v", r.Answer, answer, err)
	}
}

// What is kept elsewhere is pointed to, not copied.
func TestKeptAt(t *testing.T) {
	root := t.TempDir()
	kept := filepath.Join(root, ".ai", "state", "council", "p", "calls", "007-topic.md")
	ctx := KeptAt(In(context.Background(), root), kept)
	c := Begin(ctx, "claude", ModeQuestion, "", "")
	c.Asked("a prompt")
	c.End(Ended{Answer: "an answer"})
	r, err := Find(root, c.ID(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Prompt.Kept != ".ai/state/council/p/calls/007-topic.md" || r.Answer.Kept != r.Prompt.Kept || r.Answer.Bytes != len("an answer") {
		t.Errorf("prompt %+v, answer %+v", r.Prompt, r.Answer)
	}
	if _, err := os.Stat(BodiesDir(root)); err == nil {
		t.Error("a copy was kept in the bodies")
	}
}

// A call of no project writes nothing.
func TestNoProject(t *testing.T) {
	c := Begin(context.Background(), "claude", ModeQuestion, "", "")
	c.Asked("x")
	c.End(Ended{})
	var nilCall *Call
	nilCall.End(Ended{})
}

// What a library says a call is for gives way to what its caller said.
func TestWithAndDefault(t *testing.T) {
	ctx := With(context.Background(), For{Source: SourceEval, Issue: 3})
	ctx = Default(ctx, For{Source: SourceGuard, Check: "judge", Issue: 9})
	if f := ForOf(ctx); f.Source != SourceEval || f.Check != "judge" || f.Issue != 3 {
		t.Errorf("default over the caller: %+v", f)
	}
	ctx = With(ctx, For{Step: "pieces", Try: 2})
	if f := ForOf(ctx); f.Source != SourceEval || f.Step != "pieces" || f.Try != 2 {
		t.Errorf("with: %+v", f)
	}
	if RootOf(In(ctx, "D:/p")) != "D:/p" || ForOf(In(ctx, "D:/p")).Check != "judge" {
		t.Error("In loses what the context said")
	}
}

// An error is masked before it is written; a provider that reports no cost
// has it unknown, one that does has it known even at 0.
func TestEndMasksAndCosts(t *testing.T) {
	root := t.TempDir()
	ctx := In(context.Background(), root)
	key := "sk-ant-api03-" + strings.Repeat("A", 90)
	c := Begin(ctx, "codex", ModeAgent, "gpt", "")
	c.End(Ended{Status: StatusError, Error: "codex said: bad key " + key, Usage: Usage{Input: 5}})
	free := Begin(ctx, "claude", ModeQuestion, "", "")
	free.End(Ended{Answer: "ok"})
	all, _ := Read(root, Query{}, nil)
	byID := map[string]Record{}
	for _, r := range all {
		byID[r.ID] = r
	}
	failed := byID[c.ID()]
	if strings.Contains(failed.Error, key) || failed.Redacted == 0 || failed.Usage.USDKnown {
		t.Errorf("failed = %+v", failed)
	}
	if failed.Answer != nil {
		t.Errorf("a failed call with no answer has one: %+v", failed.Answer)
	}
	if u := byID[free.ID()].Usage; !u.USDKnown || u.USD != 0 {
		t.Errorf("claude's 0 is not known: %+v", u)
	}
}

// A call that began and did not end is running while its process is there,
// and lost when it is not.
func TestUnfinished(t *testing.T) {
	root := t.TempDir()
	c := Begin(In(context.Background(), root), "claude", ModeAgent, "", "")
	if all, _ := Read(root, Query{}, func(int, time.Time) bool { return true }); len(all) != 1 || all[0].Status != Running || all[0].Kind != KindStart {
		t.Errorf("running = %+v", all)
	}
	if all, _ := Read(root, Query{}, func(int, time.Time) bool { return false }); all[0].Status != Lost {
		t.Errorf("lost = %+v", all)
	}
	c.End(Ended{})
	if all, _ := Read(root, Query{}, func(int, time.Time) bool { return false }); all[0].Status != StatusOK || all[0].Kind != KindCall {
		t.Errorf("ended = %+v", all)
	}
}

type fakeProvider struct {
	answer provider.Answer
	err    error
	wait   bool
}

func (f fakeProvider) Name() string { return "fake" }
func (f fakeProvider) Ask(ctx context.Context, req provider.Request) (provider.Answer, error) {
	if f.wait {
		<-ctx.Done()
		return provider.Answer{}, provider.ErrStopped
	}
	return f.answer, f.err
}

// Ask records a provider's question: what it used, the model that answered,
// and how it ended.
func TestAsk(t *testing.T) {
	root := t.TempDir()
	ctx := With(In(context.Background(), root), For{Source: SourceLessons, Step: "distill"})
	answered := fakeProvider{answer: provider.Answer{Text: "lesson", Model: "gpt-5.5-mini", Usage: provider.Usage{InputTokens: 100, CachedTokens: 20, OutputTokens: 30, USD: 0.01}}}
	if ans, err := Ask(ctx, answered, provider.Request{Model: "gpt-5.5", Prompt: "distill"}); err != nil || ans.Text != "lesson" {
		t.Fatalf("ask = %+v, %v", ans, err)
	}
	if _, err := Ask(ctx, fakeProvider{err: errors.New("429 too many")}, provider.Request{Prompt: "p"}); err == nil {
		t.Fatal("the provider's error was lost")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = Ask(gone, fakeProvider{wait: true}, provider.Request{Prompt: "p"})
	late, cancelLate := context.WithTimeout(ctx, time.Millisecond)
	defer cancelLate()
	_, _ = Ask(late, fakeProvider{wait: true}, provider.Request{Prompt: "p"})

	all, err := Read(root, Query{}, nil)
	if err != nil || len(all) != 4 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	first := all[0]
	if first.Status != StatusOK || first.AnsweredBy != "gpt-5.5-mini" || first.Usage.Input != 100 || first.Usage.Turns != 1 || first.For.Source != SourceLessons || first.Provider != "fake" {
		t.Errorf("answered = %+v", first)
	}
	got := map[string]int{}
	for _, r := range all[1:] {
		got[r.Status]++
	}
	if got[StatusError] != 1 || got[StatusStopped] != 1 || got[StatusTimeout] != 1 {
		t.Errorf("statuses = %v", got)
	}
	// What the ones that ended badly used was not said: not known, not 0.
	for _, r := range all[1:] {
		if r.Usage != nil {
			t.Errorf("a %s call that said nothing of its use has %+v", r.Status, r.Usage)
		}
	}
	if s := Stats(all, ""); s[0].UnknownUSD != 3 || s[0].USD != 0.01 {
		t.Errorf("totals = %+v", s[0])
	}
	// One that failed after it said what it used keeps it.
	if _, err := Ask(ctx, fakeProvider{answer: provider.Answer{Usage: provider.Usage{InputTokens: 5}}, err: errors.New("no JSON")}, provider.Request{Prompt: "p"}); err == nil {
		t.Fatal("the provider's error was lost")
	}
	if all, _ := Read(root, Query{}, nil); all[len(all)-1].Usage == nil || all[len(all)-1].Usage.Input != 5 {
		t.Errorf("a failed call's use is lost: %+v", all[len(all)-1].Usage)
	}
}

func record(id, source, role, model string, issue int, usd float64, known bool, status string, at time.Time) Record {
	return Record{V: Version, Kind: KindCall, ID: id, At: at, Provider: "claude", Mode: ModeAgent, Model: model, Status: status,
		For:   For{Source: source, Role: role, Issue: issue, Plan: map[bool]string{true: "p1"}[source == SourceCouncil]},
		Usage: &Usage{Input: 10, Output: 5, USD: usd, USDKnown: known}, MS: 1000, Tools: &Tools{Count: 2}}
}

// The record is read by what it holds, and added up by any key.
func TestQueryAndStats(t *testing.T) {
	day := time.Date(2026, 12, 9, 9, 0, 0, 0, time.Local)
	records := []Record{
		record("a", SourceEngine, "implementer", "opus", 7, 1.5, true, StatusOK, day),
		record("b", SourceEngine, "reviewer", "sonnet", 7, 0.5, true, StatusError, day.Add(time.Hour)),
		record("c", SourceCouncil, "skeptic", "sonnet", 0, 2, true, StatusOK, day.Add(2*time.Hour)),
		record("d", SourceEngine, "implementer", "gpt", 8, 0, false, StatusOK, day.Add(24*time.Hour)),
	}
	for _, c := range []struct {
		q    Query
		want string
	}{
		{Query{Source: SourceEngine}, "abd"},
		{Query{Issue: 7}, "ab"},
		{Query{Role: "implementer", Model: "gpt"}, "d"},
		{Query{Plan: "p1"}, "c"},
		{Query{Status: StatusError}, "b"},
		{Query{MinUSD: 1}, "ac"},
		{Query{Since: day.Add(30 * time.Minute), Until: day.Add(24 * time.Hour)}, "bc"},
	} {
		got := ""
		for _, r := range records {
			if c.q.holds(r) {
				got += r.ID
			}
		}
		if got != c.want {
			t.Errorf("%+v = %s, want %s", c.q, got, c.want)
		}
	}

	total := Stats(records, "")
	if len(total) != 1 || total[0].Calls != 4 || total[0].USD != 4 || total[0].UnknownUSD != 1 || total[0].Errors != 1 || total[0].Tools != 8 || total[0].Input != 40 || total[0].MS != 4000 {
		t.Errorf("total = %+v", total)
	}
	byRole := Stats(records, "role")
	if byRole[0].Key != "skeptic" || byRole[1].Key != "implementer" || byRole[1].Calls != 2 || byRole[1].UnknownUSD != 1 {
		t.Errorf("by role = %+v", byRole)
	}
	if byIssue := Stats(records, "issue"); byIssue[len(byIssue)-1].Key != "(none)" && byIssue[0].Key != "(none)" {
		found := false
		for _, g := range byIssue {
			found = found || g.Key == "(none)"
		}
		if !found {
			t.Errorf("a call of no issue has no group: %+v", byIssue)
		}
	}
	if byDay := Stats(records, "day"); len(byDay) != 2 {
		t.Errorf("by day = %+v", byDay)
	}
}

// Find takes an id, or the start of one when it names one call.
func TestFind(t *testing.T) {
	root := t.TempDir()
	ctx := In(context.Background(), root)
	move := clock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	a := Begin(ctx, "claude", ModeQuestion, "", "")
	a.End(Ended{})
	move(time.Hour)
	b := Begin(ctx, "claude", ModeQuestion, "", "")
	b.End(Ended{})
	if r, err := Find(root, b.ID()[:len("20261209T110000")], nil); err != nil || r.ID != b.ID() {
		t.Errorf("by its start: %+v, %v", r, err)
	}
	if _, err := Find(root, "20261209", nil); err == nil || !strings.Contains(err.Error(), "2 calls") {
		t.Errorf("two that start so: %v", err)
	}
	if _, err := Find(root, "nope", nil); err == nil {
		t.Error("found a call that is not there")
	}
}

// Prune removes the days before one, bodies and all; Size counts both.
func TestPruneAndSize(t *testing.T) {
	root := t.TempDir()
	ctx := In(context.Background(), root)
	move := clock(t, time.Date(2026, 12, 7, 12, 0, 0, 0, time.Local))
	for range 3 {
		c := Begin(ctx, "claude", ModeQuestion, "", "")
		c.Asked("prompt")
		c.End(Ended{Answer: "answer"})
		move(24 * time.Hour)
	}
	records, bodies := Size(root)
	if records == 0 || bodies != 3*int64(len("prompt")+len("answer")) {
		t.Errorf("size = %d, %d", records, bodies)
	}
	removed, err := Prune(root, time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local))
	if err != nil || removed != 4 {
		t.Errorf("prune = %d, %v", removed, err)
	}
	all, _ := Read(root, Query{}, nil)
	if len(all) != 1 || all[0].At.Day() != 9 {
		t.Errorf("left %+v", all)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(all[0].Prompt.Kept))); err != nil {
		t.Errorf("the body of a day kept is gone: %v", err)
	}
}

// Calls made at once each write whole lines.
func TestAtOnce(t *testing.T) {
	root := t.TempDir()
	ctx := In(context.Background(), root)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := Begin(With(ctx, For{Issue: i + 1}), "claude", ModeAgent, "", "")
			c.Asked(strings.Repeat("x", 1000))
			c.End(Ended{Answer: "done"})
		}(i)
	}
	wg.Wait()
	if n := len(lines(t, root)); n != 80 {
		t.Errorf("%d lines", n)
	}
	if all, _ := Read(root, Query{}, nil); len(all) != 40 {
		t.Errorf("read %d", len(all))
	}
}

// A line cut short when its process ended is passed over.
func TestACutLine(t *testing.T) {
	root := t.TempDir()
	c := Begin(In(context.Background(), root), "claude", ModeAgent, "", "")
	c.End(Ended{})
	f, err := os.OpenFile(fileOf(root, now()), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"v":1,"kind":"call","id":"x`)
	f.Close()
	if all, err := Read(root, Query{}, nil); err != nil || len(all) != 1 {
		t.Errorf("read %d, %v", len(all), err)
	}
}

// A call is the process's that began it only while that process has run since
// the call began: an id the system gave to a process that started after the
// call is another process's, and the call was lost.
func TestUnfinished_AnIDGivenAgain(t *testing.T) {
	root := t.TempDir()
	c := Begin(In(context.Background(), root), "claude", ModeAgent, "", "")
	var asked time.Time
	all, _ := Read(root, Query{}, func(_ int, since time.Time) bool {
		asked = since
		return false
	})
	if all[0].Status != Lost || !asked.Equal(all[0].At) {
		t.Errorf("asked since %v for a call that began %v: %+v", asked, all[0].At, all[0])
	}
	if _, err := Find(root, c.ID(), func(_ int, since time.Time) bool { return !since.IsZero() }); err != nil {
		t.Error(err)
	}
}
