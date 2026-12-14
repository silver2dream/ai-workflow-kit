package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// meetingRecord is a meeting's record as the owner's was: the architect's
// reread thought for most of 21 minutes, and its answer was not used; asked
// again, it was; the skeptic's speech was quick.
func meetingRecord(t *testing.T) (string, []string) {
	t.Helper()
	root := t.TempDir()
	ctx := calls.With(calls.In(context.Background(), root), calls.For{Source: calls.SourceCouncil, Plan: "20261208-three-js"})
	n := func(i int) *int { return &i }
	ms := func(i int64) *int64 { return &i }
	var ids []string
	add := func(step, role string, files []calls.File, e calls.Ended, o calls.Outcome) {
		c, idOf := calls.Noting(calls.Reading(calls.With(ctx, calls.For{Step: step, Role: role}), files))
		call := calls.Begin(c, "claude", calls.ModeQuestion, "opus", "xhigh")
		call.Asked("prompt")
		call.End(e)
		ids = append(ids, idOf())
		if err := calls.Settled(ctx, idOf(), o); err != nil {
			t.Fatal(err)
		}
	}
	workList := []calls.File{{Path: "docs/engineering/work-list.md", Bytes: 41711}}
	add("owner W3, W4 documents architect", "architect", workList,
		calls.Ended{Answer: "x", Usage: calls.Usage{Input: 434000, Output: 157000, Thinking: n(140000), USD: 5.42}, Phases: &calls.Phases{Thinking: ms(1_000_000), Writing: ms(250_000), Tools: ms(0)}},
		calls.Outcome{Why: "docs/engineering/work-list.md is 41711 bytes long; a document stays under 40000 bytes"})
	add("owner W3, W4 documents architect (again)", "architect", workList,
		calls.Ended{Answer: "x", Usage: calls.Usage{Input: 434000, Output: 150000, Thinking: n(130000), USD: 5}},
		calls.Outcome{Used: true, Files: []calls.FileOut{{Path: "docs/engineering/work-list.md", Did: calls.DidChanged, Changes: 3}}})
	add("topic scope skeptic speaks", "skeptic", nil,
		calls.Ended{Answer: "x", Usage: calls.Usage{Input: 1000, Output: 2000, Thinking: n(500), USD: 0.1}}, calls.Outcome{Used: true})
	return root, ids
}

// The calls are added up by the kind of their step, and what could be done
// better is found; one call shows how its time went, what it read and what
// became of its answer.
func TestCmdCalls_KindsAndFindings(t *testing.T) {
	root, ids := meetingRecord(t)
	code, out, errOut := runCallsCmd(t, "stats", "--by", "kind", "--state-root", root)
	if code != 0 {
		t.Fatalf("stats --by kind = %d: %s", code, errOut)
	}
	for _, want := range []string{"KIND", "reread", "speech", "NO USE", "THINKING", "88%"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats --by kind lacks %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCallsCmd(t, "findings", "--state-root", root)
	if code != 0 {
		t.Fatalf("findings = %d: %s", code, errOut)
	}
	for _, want := range []string{"wasted: unused", "why: docs/engineering/work-list.md is 41711 bytes long", "again: reread", ids[0]} {
		if !strings.Contains(out, want) {
			t.Errorf("findings lack %q:\n%s", want, out)
		}
	}
	code, out, _ = runCallsCmd(t, "findings", "--json", "--state-root", root)
	var found []calls.Finding
	if code != 0 || json.Unmarshal([]byte(out), &found) != nil || len(found) == 0 {
		t.Errorf("findings --json = %d: %s", code, out)
	}

	code, out, errOut = runCallsCmd(t, "show", ids[0], "--state-root", root)
	if code != 0 {
		t.Fatalf("show = %d: %s", code, errOut)
	}
	for _, want := range []string{"thinking", "140000 of the 157000 out (89%)", "time went to", "thinking 16m40s", "writing 4m10s", "read", "docs/engineering/work-list.md (40.7 KB)", "answer", "not used: docs/engineering/work-list.md is 41711 bytes long"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	code, out, _ = runCallsCmd(t, "show", ids[1], "--state-root", root)
	if code != 0 || !strings.Contains(out, "used") || !strings.Contains(out, "docs/engineering/work-list.md (changed, 3 change(s))") {
		t.Errorf("show of the used answer = %d:\n%s", code, out)
	}
	// A record with nothing to find says so.
	empty, _ := callsProject(t)
	if code, out, _ := runCallsCmd(t, "findings", "--state-root", empty); code != 0 || !strings.Contains(out, "wasted") {
		t.Errorf("the project of a failed call = %d:\n%s", code, out)
	}
	if code, out, _ := runCallsCmd(t, "findings", "--state-root", t.TempDir()); code != 0 || !strings.Contains(out, "Nothing the calls show could be done better.") {
		t.Errorf("no calls = %d:\n%s", code, out)
	}
}
