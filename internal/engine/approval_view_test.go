package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// What the owner is shown of a change that waits for their approval
// (design.md §10, task 2.5b).

// The files of a change, as a pull request's diff has them: what became of
// each, and the lines it adds and removes. A line of a hunk that looks like
// a header is a line; a header is none.
func TestChangedFiles(t *testing.T) {
	diff := strings.Join([]string{
		"diff --git a/score.go b/score.go",
		"index 1111111..2222222 100644",
		"--- a/score.go",
		"+++ b/score.go",
		"@@ -1,4 +1,5 @@",
		" package score",
		"-func Old() {}",
		"--- a removed line that looks like a header",
		"+func New() {}",
		"+++ an added line that looks like a header",
		"+// third",
		"",
		"@@ -20,2 +21,2 @@ func Score() {",
		"-	return 1",
		"+	return 2",
		`\ No newline at end of file`,
		"diff --git a/db/migrations/0002_users.sql b/db/migrations/0002_users.sql",
		"new file mode 100644",
		"index 0000000..3333333",
		"--- /dev/null",
		"+++ b/db/migrations/0002_users.sql",
		"@@ -0,0 +1,2 @@",
		"+create table users (id int);",
		"+create index users_id on users (id);",
		"diff --git a/old/gone.go b/old/gone.go",
		"deleted file mode 100644",
		"index 4444444..0000000",
		"--- a/old/gone.go",
		"+++ /dev/null",
		"@@ -1,3 +0,0 @@",
		"-package old",
		"-",
		"-func Gone() {}",
		"diff --git a/a/name.go b/b/name.go",
		"similarity index 100%",
		"rename from a/name.go",
		"rename to b/name.go",
		"diff --git a/lib/x.go b/lib/y.go",
		"similarity index 80%",
		"rename from lib/x.go",
		"rename to lib/y.go",
		"index 5555555..6666666 100644",
		"--- a/lib/x.go",
		"+++ b/lib/y.go",
		"@@ -1 +1 @@",
		"-package x",
		"+package y",
		"diff --git a/logo.png b/logo.png",
		"index 7777777..8888888 100644",
		"Binary files a/logo.png and b/logo.png differ",
		// A name with " b/" in it: the header cannot be split; the rename
		// says the names.
		"diff --git a/a b/c.go b/d b/e.go",
		"similarity index 100%",
		"rename from a b/c.go",
		"rename to d b/e.go",
	}, "\r\n")
	got := changedFiles(diff)
	want := []ChangedFile{
		{Path: "score.go", Status: FileModified, Added: 4, Removed: 3},
		{Path: "db/migrations/0002_users.sql", Status: FileAdded, Added: 2},
		{Path: "old/gone.go", Status: FileDeleted, Removed: 3},
		{Path: "b/name.go", From: "a/name.go", Status: FileRenamed},
		{Path: "lib/y.go", From: "lib/x.go", Status: FileRenamed, Added: 1, Removed: 1},
		{Path: "logo.png", Status: FileModified, Binary: true},
		{Path: "d b/e.go", From: "a b/c.go", Status: FileRenamed},
	}
	if len(got) != len(want) {
		t.Fatalf("files:\n%+v\nwant:\n%+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("file %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := changedFiles(""); len(got) != 0 {
		t.Errorf("no diff: %+v", got)
	}
}

// What the owner is shown of a lane: what the review kept (of the pull
// request that waits only), the verdicts on its ticket from every event
// file, the latest first (no pass, no other ticket's, none of a file that
// is no event file), what the owner said of it, and the commands of it the
// engine has not answered.
func TestApprovalOf(t *testing.T) {
	root := t.TempDir()
	if _, ok, err := ApprovalOf(root, 12); ok || err != nil {
		t.Fatalf("no lanes: ok %v, err %v", ok, err)
	}
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	writeView(t, root, nil,
		Lane{Issue: 12, State: AwaitingApproval, PR: 30, Approved: "abc", Since: at},
		Lane{Issue: 13, State: Ready, Since: at},
	)
	if _, ok, err := ApprovalOf(root, 14); ok || err != nil {
		t.Fatalf("no lane of #14: ok %v, err %v", ok, err)
	}

	// Nothing kept yet.
	a, ok, err := ApprovalOf(root, 12)
	if !ok || err != nil || a.Lane.State != AwaitingApproval || a.Request != nil || a.Verdicts == nil || a.Notes == nil || a.Pending == nil || len(a.Problems) != 0 {
		t.Fatalf("nothing kept: %+v, %v, %v", a, ok, err)
	}
	// What was kept of another pull request is not shown.
	if err := SaveApprovalRequest(root, ApprovalRequest{Issue: 12, PR: 28}); err != nil {
		t.Fatal(err)
	}
	if a, _, _ := ApprovalOf(root, 12); a.Request != nil {
		t.Errorf("another pull request's: %+v", a.Request)
	}
	files := []ChangedFile{{Path: "go.mod", Status: FileModified, Added: 1}}
	if err := SaveApprovalRequest(root, ApprovalRequest{Issue: 12, PR: 30, Head: "abc", Score: 9, Summary: "fine", Files: files,
		Reasons: []guard.RiskReason{{Rule: "high-risk/1#dependency", Files: []string{"go.mod"}}}}); err != nil {
		t.Fatal(err)
	}

	flag := guard.Verdict{Result: guard.Flag, Class: guard.Security, Stage: guard.StageInput, Rule: "injection-rules/1:ignore-previous", Reason: "it reads as an instruction"}
	block := guard.Verdict{Result: guard.Block, Class: guard.Quality, Stage: guard.StageOutput, Rule: "scope/1", Reason: "outside its paths"}
	writeEvents(t, root, "principal-20261128-102442-f44cb241",
		verdictEvent(at.Add(time.Minute), 12, flag),
		verdictEvent(at.Add(2*time.Minute), 12, guard.Verdict{Result: guard.Pass, Rule: "r"}),
		verdictEvent(at.Add(3*time.Minute), 13, block),
		trace.Event{Timestamp: at.Add(4 * time.Minute), Component: "worker", Type: "start", IssueID: 12, Data: map[string]any{"note": "guardrail_verdict is no verdict here"}},
	)
	writeEvents(t, root, guard.Session, verdictEvent(at.Add(5*time.Minute), 12, block))
	// An earlier run's file counts: the verdicts are of the ticket, not of
	// a run.
	old := writeEvents(t, root, "principal-20261120-175640-f2021308", verdictEvent(at.Add(-24*time.Hour), 12, block))
	if err := os.Chtimes(old, at.Add(-24*time.Hour), at.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, filepath.FromSlash(layout.StateDir), "events", "notes.txt"), []byte("guardrail_verdict"), 0o644)

	if err := lanenote.Add(root, 12, lanenote.Note{At: at, Kind: lanenote.Returned, By: "awkit lane", Text: "keep it at 1.4"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Send(root, Command{Kind: CommandApprove, Issue: 12, By: "the workbench", At: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := Send(root, Command{Kind: CommandApprove, Issue: 13, By: "the workbench", At: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := Send(root, Command{Kind: CommandStop, By: "awkit stop", At: at}); err != nil {
		t.Fatal(err)
	}

	a, ok, err = ApprovalOf(root, 12)
	if !ok || err != nil || len(a.Problems) != 0 {
		t.Fatalf("ok %v, err %v, problems %v", ok, err, a.Problems)
	}
	if a.Request == nil || a.Request.Score != 9 || len(a.Request.Files) != 1 || a.Request.Files[0] != files[0] {
		t.Errorf("request: %+v", a.Request)
	}
	var said []string
	for _, v := range a.Verdicts {
		said = append(said, v.Rule+"@"+v.At.Format("Jan 2 15:04"))
	}
	if got, want := strings.Join(said, " "), "scope/1@Nov 29 09:05 injection-rules/1:ignore-previous@Nov 29 09:01 scope/1@Nov 28 09:00"; got != want {
		t.Errorf("verdicts:\n%s\nwant:\n%s", got, want)
	}
	if len(a.Notes) != 1 || a.Notes[0].Text != "keep it at 1.4" {
		t.Errorf("notes: %+v", a.Notes)
	}
	if len(a.Pending) != 1 || a.Pending[0].Kind != CommandApprove || a.Pending[0].Issue != 12 {
		t.Errorf("pending: %+v", a.Pending)
	}

	// The JSON a page reads.
	data, _ := json.Marshal(a)
	for _, want := range []string{`"lane":{"issue":12`, `"request":{"issue":12`, `"files":[{"path":"go.mod","status":"modified","added":1,"removed":0}]`, `"verdicts":[{"result":"block"`, `"notes":[{`, `"pending":[{`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON %s has no %s", data, want)
		}
	}

	// Past as many as are listed, the rest are counted.
	var many []trace.Event
	for i := 0; i < MaxVerdicts+3; i++ {
		many = append(many, verdictEvent(at.Add(time.Hour+time.Duration(i)*time.Second), 12, flag))
	}
	writeEvents(t, root, "principal-20261129-110000-a1b2c3d4", many...)
	a, _, _ = ApprovalOf(root, 12)
	if len(a.Verdicts) != MaxVerdicts || a.More != 6 || !a.Verdicts[0].At.Equal(at.Add(time.Hour+time.Duration(MaxVerdicts+2)*time.Second)) {
		t.Errorf("many: %d listed, %d more, the first at %v", len(a.Verdicts), a.More, a.Verdicts[0].At)
	}
}

// What cannot be read is said, and the rest is shown.
func TestApprovalOf_WhatCannotBeRead(t *testing.T) {
	root := t.TempDir()
	writeView(t, root, nil, Lane{Issue: 12, State: AwaitingApproval, PR: 30})
	// An event file with a line longer than an event may be.
	path := writeEvents(t, root, "principal-20261129-090000-a1b2c3d4")
	if err := os.WriteFile(path, []byte(trace.TypeGuardrailVerdict+strings.Repeat("x", 9<<20)), 0o644); err != nil {
		t.Fatal(err)
	}
	// The owner's notes are a folder, not a file.
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(layout.StateDir), "engine", "notes", "12.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, ok, err := ApprovalOf(root, 12)
	if !ok || err != nil || len(a.Problems) != 2 || !strings.HasPrefix(a.Problems[0], "the verdicts cannot be read") ||
		!strings.HasPrefix(a.Problems[1], "the owner's notes cannot be read") || a.Verdicts == nil || a.Notes == nil {
		t.Errorf("%+v, %v, %v", a, ok, err)
	}
}
