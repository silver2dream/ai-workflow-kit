package calls

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// What a question carried, how its time went, how much of it was thinking,
// and what became of its answer are on the record of its call; the one that
// asked learns the call's id.
func TestTheRecordOfVersion2(t *testing.T) {
	root := t.TempDir()
	move := clock(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local))
	ctx := With(In(context.Background(), root), For{Source: SourceCouncil, Plan: "p1", Step: "topic t documents architect", Role: "architect"})
	ctx = Reading(ctx, []File{{Path: "docs/a.md", Bytes: 4000}, {Path: "docs/b.md", Bytes: 40000, Cut: true}})
	ctx, idOf := Noting(ctx)
	if idOf() != "" {
		t.Error("an id before any call began")
	}
	thinking, think, write, tools := 900, int64(60000), int64(20000), int64(0)
	ans := provider.Answer{Text: "x", Usage: provider.Usage{InputTokens: 10, OutputTokens: 1000, ThinkingTokens: &thinking, USD: 0.5},
		Phases: &provider.Phases{Thinking: &think, Writing: &write, Tools: &tools}}
	if _, err := Ask(ctx, stepProvider{answer: ans, move: move}, provider.Request{Model: "opus", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	id := idOf()
	if id == "" {
		t.Fatal("the one that asked does not learn the call's id")
	}
	// Its outcome comes a day later, in another file of the record.
	move(24 * time.Hour)
	if err := Settled(ctx, id, Outcome{Used: true, Files: []FileOut{{Path: "docs/a.md", Did: DidChanged, Changes: 2, NotMade: 1}}}); err != nil {
		t.Fatal(err)
	}
	all, err := Read(root, Query{}, nil)
	if err != nil || len(all) != 1 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	r := all[0]
	if r.V != 2 || r.Usage.Thinking == nil || *r.Usage.Thinking != 900 || r.Phases == nil || *r.Phases.Thinking != 60000 || *r.Phases.Writing != 20000 {
		t.Errorf("the call: v%d usage %+v phases %+v", r.V, r.Usage, r.Phases)
	}
	if len(r.Files) != 2 || r.Files[1] != (File{Path: "docs/b.md", Bytes: 40000, Cut: true}) {
		t.Errorf("files = %+v", r.Files)
	}
	if o := r.Outcome; o == nil || !o.Used || len(o.Files) != 1 || o.Files[0] != (FileOut{Path: "docs/a.md", Did: DidChanged, Changes: 2, NotMade: 1}) {
		t.Errorf("outcome = %+v", r.Outcome)
	}
	// The start line said what it read too: a running call shows it.
	entries, _ := os.ReadDir(Dir(root))
	days := 0
	for _, e := range entries {
		if e.Name() != filepath.Base(BodiesDir(root)) {
			days++
		}
	}
	if days != 2 {
		t.Errorf("the record's days: %d, want the day of the call and the day of its outcome", days)
	}

	// An answer that could not be used says why, its credentials masked.
	if err := Settled(ctx, id, Outcome{Why: "docs/x.md is 41711 bytes; key sk-ant-api03-" + strings.Repeat("a", 90)}); err != nil {
		t.Fatal(err)
	}
	all, _ = Read(root, Query{}, nil)
	if o := all[0].Outcome; o == nil || o.Used || !strings.HasPrefix(o.Why, "docs/x.md is 41711 bytes") || strings.Contains(o.Why, "aaaaaaaaaa") {
		t.Errorf("the later outcome: %+v", all[0].Outcome)
	}
	// No project, or no id: nothing is written.
	if err := Settled(context.Background(), id, Outcome{Used: true}); err != nil {
		t.Error(err)
	}
	if err := Settled(ctx, "", Outcome{Used: true}); err != nil {
		t.Error(err)
	}
}

// stepProvider answers so, and moves the clock on as it does.
type stepProvider struct {
	answer provider.Answer
	move   func(time.Duration)
}

func (stepProvider) Name() string { return "claude" }
func (p stepProvider) Ask(context.Context, provider.Request) (provider.Answer, error) {
	p.move(90 * time.Second)
	return p.answer, nil
}

// A record of version 1 is read as it is: what it lacks is not known.
func TestReadingVersion1(t *testing.T) {
	root := t.TempDir()
	day := filepath.Join(Dir(root), "2026-12-09")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"v":1,"kind":"call","id":"old","at":"2026-12-09T09:00:00Z","ms":1000,"by":{"command":"plan","pid":1},"for":{"source":"council"},"provider":"claude","mode":"question","status":"ok","usage":{"input":1,"cached":0,"output":2,"usd":0.1,"usd_known":true}}` + "\n"
	if err := os.WriteFile(filepath.Join(day, "090000-1.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	all, err := Read(root, Query{}, nil)
	if err != nil || len(all) != 1 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	if r := all[0]; r.V != 1 || r.Usage.Thinking != nil || r.Phases != nil || r.Outcome != nil || r.Files != nil {
		t.Errorf("an old call: %+v", r)
	}
	g := Stats(all, "")[0]
	if g.ThinkingOf != 0 || g.PhasedMS != 0 || g.Wasted != 0 {
		t.Errorf("an old call adds up to %+v", g)
	}
}

// The totals say what thinking took of the calls that said, how their time
// went, and what was of no use: failed, stopped, lost, or not used.
func TestStats_ThinkingPhasesAndWaste(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	n := func(i int) *int { return &i }
	ms := func(i int64) *int64 { return &i }
	a := record("a", SourceCouncil, "architect", "opus", 0, 5, true, StatusOK, at)
	a.MS, a.Usage.Output, a.Usage.Thinking = 1_290_000, 157_000, n(140_000)
	a.Phases = &Phases{Thinking: ms(1_000_000), Writing: ms(200_000), Tools: ms(0)}
	a.Outcome = &Outcome{Why: "docs/engineering/work-list.md is 41711 bytes"}
	b := record("b", SourceCouncil, "skeptic", "opus", 0, 2, true, StatusOK, at)
	b.MS, b.Usage.Output, b.Usage.Thinking = 600_000, 100_000, n(60_000)
	b.Outcome = &Outcome{Used: true}
	c := record("c", SourceCouncil, "skeptic", "opus", 0, 0, false, StatusStopped, at)
	c.Usage, c.MS = nil, 300_000
	d := record("d", SourceCouncil, "skeptic", "opus", 0, 0, false, Running, at)
	d.Kind, d.Usage, d.MS = KindStart, nil, 0
	e := record("e", SourceCouncil, "skeptic", "opus", 0, 0, false, Lost, at)
	e.Kind, e.Usage, e.MS = KindStart, nil, 0
	g := Stats([]Record{a, b, c, d, e}, "")[0]
	if g.Thinking != 200_000 || g.ThinkingOf != 257_000 {
		t.Errorf("thinking %d of %d", g.Thinking, g.ThinkingOf)
	}
	if g.ThinkingMS != 1_000_000 || g.WritingMS != 200_000 || g.ToolsMS != 0 || g.PhasedMS != 1_290_000 {
		t.Errorf("phases %+v", g)
	}
	if g.Wasted != 3 || g.Unused != 1 || g.WastedMS != 1_590_000 || g.WastedUSD != 5 {
		t.Errorf("waste: %d (%d unused), %d ms, $%v", g.Wasted, g.Unused, g.WastedMS, g.WastedUSD)
	}
	// Added up by what a function says of each call.
	byRole := StatsBy([]Record{a, b, c}, func(r Record) string { return r.For.Role })
	if len(byRole) != 2 || byRole[0].Key != "architect" || byRole[1].Calls != 2 {
		t.Errorf("by role: %+v", byRole)
	}
	// Some calls by their ids.
	q := Query{IDs: []string{"b", "e"}}
	held := ""
	for _, r := range []Record{a, b, c, d, e} {
		if q.Holds(r) {
			held += r.ID
		}
	}
	if held != "be" {
		t.Errorf("by ids: %s", held)
	}
}
