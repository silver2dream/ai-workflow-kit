package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// callsProject is a project whose record has a meeting's call, two of an
// engine run (one failed, one of codex whose cost is not known), and one
// that began and did not end.
func callsProject(t *testing.T) (string, []string) {
	t.Helper()
	root := t.TempDir()
	ctx := calls.In(context.Background(), root)
	var ids []string
	add := func(f calls.For, provider, model string, e calls.Ended) {
		c := calls.Begin(calls.With(ctx, f), provider, calls.ModeAgent, model, "")
		c.Asked("prompt of " + f.Role)
		c.End(e)
		ids = append(ids, c.ID())
	}
	add(calls.For{Source: calls.SourceCouncil, Plan: "20261209-tennis", Step: "topic scope documents skeptic", Role: "skeptic"}, "claude", "sonnet",
		calls.Ended{Answer: "# Scope", Usage: calls.Usage{Input: 10, Cached: 140000, Output: 128000, USD: 2.5}})
	add(calls.For{Source: calls.SourceEngine, Issue: 7, Role: "implementer"}, "codex", "gpt-5.5",
		calls.Ended{Status: calls.StatusError, Error: "codex ended with turn.failed", Usage: calls.Usage{Input: 5000, Output: 900}})
	add(calls.For{Source: calls.SourceEngine, Issue: 7, Role: "reviewer"}, "claude-code", "opus",
		calls.Ended{Answer: "approve", Usage: calls.Usage{Input: 2000, Output: 300, USD: 0.75}})
	running := calls.Begin(calls.With(ctx, calls.For{Source: calls.SourceEngine, Issue: 8, Role: "tester"}), "claude-code", calls.ModeAgent, "", "")
	ids = append(ids, running.ID())
	return root, ids
}

func runCallsCmd(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runCalls(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestCmdCalls_List(t *testing.T) {
	root, ids := callsProject(t)
	before := callsAlive
	t.Cleanup(func() { callsAlive = before })
	callsAlive = func(int, time.Time) bool { return true }

	code, out, errOut := runCallsCmd(t, "--state-root", root)
	if code != 0 {
		t.Fatalf("list = %d: %s", code, errOut)
	}
	for _, want := range []string{"WHEN", "council 20261209-tennis", "topic scope documents skeptic", "claude sonnet", "$2.5000", "140k", "128k", "engine #7", "error", "codex gpt-5.5", "?", "running", ids[0], ids[3]} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}

	code, out, _ = runCallsCmd(t, "list", "--state-root", root, "--source", "engine", "--status", "ok", "--json")
	if code != 0 {
		t.Fatalf("json = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var r calls.Record
	if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &r) != nil || r.ID != ids[2] || r.For.Role != "reviewer" || r.Usage.USD != 0.75 {
		t.Errorf("the reviewer's call alone, as JSON: %s", out)
	}

	callsAlive = func(int, time.Time) bool { return false }
	if _, out, _ := runCallsCmd(t, "--state-root", root, "--status", "lost", "--json"); !strings.Contains(out, ids[3]) || strings.Count(out, "\n") != 1 {
		t.Errorf("the call whose process is gone: %s", out)
	}
	if _, out, _ := runCallsCmd(t, "--state-root", root, "--issue", "8"); !strings.Contains(out, "lost") {
		t.Errorf("by issue: %s", out)
	}
}

// The list shows the last 50 unless --all.
func TestCmdCalls_ListTheLast(t *testing.T) {
	root := t.TempDir()
	ctx := calls.In(context.Background(), root)
	for range 55 {
		c := calls.Begin(calls.With(ctx, calls.For{Source: calls.SourceGuard, Check: "judge"}), "claude", calls.ModeQuestion, "haiku", "")
		c.End(calls.Ended{Answer: "0.1"})
	}
	_, out, _ := runCallsCmd(t, "--state-root", root)
	if !strings.Contains(out, "The last 50 of 55 calls") || strings.Count(out, "guard judge") != 50 {
		t.Errorf("the last 50: %s", out)
	}
	_, out, _ = runCallsCmd(t, "--state-root", root, "--all", "--json")
	if strings.Count(out, "\n") != 55 {
		t.Errorf("--all: %d lines", strings.Count(out, "\n"))
	}
}

func TestCmdCalls_Show(t *testing.T) {
	root, ids := callsProject(t)
	code, out, errOut := runCallsCmd(t, "show", ids[1], "--state-root", root)
	if code != 0 {
		t.Fatalf("show = %d: %s", code, errOut)
	}
	for _, want := range []string{"status", "error", "codex ended with turn.failed", `"source":"engine"`, `"issue":7`, "codex (agent)", "gpt-5.5", "5000 in", "cost", "?", "asked", ".ai/state/calls/bodies/"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	code, out, _ = runCallsCmd(t, "show", ids[0], "--json", "--state-root", root)
	var r calls.Record
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.For.Plan != "20261209-tennis" || r.Answer == nil {
		t.Errorf("show --json = %d: %s", code, out)
	}
	if code, _, errOut := runCallsCmd(t, "show", "nope", "--state-root", root); code != 1 || !strings.Contains(errOut, "no call nope") {
		t.Errorf("a call not there = %d: %s", code, errOut)
	}
	if code, _, _ := runCallsCmd(t, "show", "--state-root", root); code != 2 {
		t.Errorf("show without an id = %d", code)
	}
}

func TestCmdCalls_Stats(t *testing.T) {
	root, _ := callsProject(t)
	code, out, errOut := runCallsCmd(t, "stats", "--by", "role", "--state-root", root)
	if code != 0 {
		t.Fatalf("stats = %d: %s", code, errOut)
	}
	for _, want := range []string{"ROLE", "skeptic", "implementer", "reviewer", "tester", "total", "$3.25", "The record takes"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "skeptic") > strings.Index(out, "reviewer") {
		t.Errorf("the most expensive is not first:\n%s", out)
	}
	code, out, _ = runCallsCmd(t, "stats", "--json", "--state-root", root)
	var got struct {
		By     string        `json:"by"`
		Groups []calls.Group `json:"groups"`
		Total  calls.Group   `json:"total"`
		Size   map[string]int64
	}
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got.By != "source" || got.Total.Calls != 4 || got.Total.USD != 3.25 || got.Total.UnknownUSD != 1 || got.Total.Unfinished != 1 || got.Size["record"] == 0 || got.Size["bodies"] == 0 {
		t.Errorf("stats --json = %d: %s", code, out)
	}
	if code, _, errOut := runCallsCmd(t, "stats", "--by", "colour", "--state-root", root); code != 2 || !strings.Contains(errOut, "source, role") {
		t.Errorf("an unknown key = %d: %s", code, errOut)
	}
}

func TestCmdCalls_Prune(t *testing.T) {
	root, _ := callsProject(t)
	tomorrow := time.Now().Add(24 * time.Hour).Format("2006-01-02")
	code, out, _ := runCallsCmd(t, "prune", "--before", tomorrow, "--state-root", root)
	if code != 0 || !strings.Contains(out, "Removed 2 day folder(s)") {
		t.Errorf("prune = %d: %s", code, out)
	}
	if _, out, _ := runCallsCmd(t, "--state-root", root); !strings.Contains(out, "No model call on record") {
		t.Errorf("after prune: %s", out)
	}
	for _, args := range [][]string{{"prune"}, {"prune", "--before", "yesterday"}} {
		if code, _, _ := runCallsCmd(t, append(args, "--state-root", root)...); code != 2 {
			t.Errorf("%v = %d", args, code)
		}
	}
}

func TestCmdCalls_Usage(t *testing.T) {
	root, _ := callsProject(t)
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"nope"}, 2},
		{[]string{"list", "extra", "--state-root", root}, 2},
		{[]string{"--since", "the day before", "--state-root", root}, 2},
		{[]string{"--since", "2h", "--state-root", root}, 0},
		{[]string{"--help"}, 0},
	} {
		if code, _, errOut := runCallsCmd(t, c.args...); code != c.code {
			t.Errorf("awkit calls %v = %d, want %d: %s", c.args, code, c.code, errOut)
		}
	}
}

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local)
	for in, want := range map[string]time.Time{
		"2026-12-08":           time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local),
		"2026-12-08T10:30":     time.Date(2026, 12, 8, 10, 30, 0, 0, time.Local),
		"2h":                   now.Add(-2 * time.Hour),
		"3d":                   now.Add(-72 * time.Hour),
		"2026-12-08T10:30:00Z": time.Date(2026, 12, 8, 10, 30, 0, 0, time.UTC),
	} {
		if got, err := parseWhen(in, now); err != nil || !got.Equal(want) {
			t.Errorf("parseWhen(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := parseWhen("-2h", now); err == nil {
		t.Error("a time ahead was taken")
	}
}
