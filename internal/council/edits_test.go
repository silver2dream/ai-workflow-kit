package council

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestApplyEdits(t *testing.T) {
	const doc = "# Risks\n\nThe database can be down.\nThe cache can be cold.\n\n## Later\n\nNothing yet.\n"
	for _, tt := range []struct {
		name   string
		text   string
		edits  []Edit
		want   string
		made   int
		failed string
	}{
		{name: "a passage inside a line", text: doc,
			edits: []Edit{{Find: "can be down", Replace: "can be down for a minute"}},
			want:  strings.Replace(doc, "can be down", "can be down for a minute", 1), made: 1},
		{name: "changes in order, the second in what the first wrote", text: doc,
			edits: []Edit{{Find: "The cache can be cold.", Replace: "The cache can be cold.\nThe queue can be full."}, {Find: "The queue can be full.", Replace: "The queue can be full, and drops."}},
			want:  strings.Replace(doc, "The cache can be cold.\n", "The cache can be cold.\nThe queue can be full, and drops.\n", 1), made: 2},
		{name: "a passage that is there twice", text: doc + "\nThe database can be down.\n",
			edits: []Edit{{Find: "The database can be down.", Replace: "x"}}, want: doc + "\nThe database can be down.\n",
			failed: "the passage it finds is in the document 2 times"},
		{name: "a passage that is not there", text: doc,
			edits: []Edit{{Find: "The disk can be full.", Replace: "x"}}, want: doc,
			failed: "the passage it finds is not in the document as it stands"},
		{name: "a passage copied without the spaces at the ends of lines", text: "# Risks\n\nThe database can be down.  \nThe cache can be cold.\t\n",
			edits: []Edit{{Find: "The database can be down.\nThe cache can be cold.", Replace: "Both can fail."}},
			want:  "# Risks\n\nBoth can fail.\n", made: 1},
		{name: "a passage copied without its indent", text: "# Risks\n\n- one\n  - the database\n  - the cache\n",
			edits: []Edit{{Find: "- the database\n- the cache", Replace: "  - the database, the cache"}},
			want:  "# Risks\n\n- one\n  - the database, the cache\n", made: 1},
		{name: "a document whose lines end in CRLF keeps them", text: strings.ReplaceAll(doc, "\n", "\r\n"),
			edits: []Edit{{Find: "The cache can be cold.", Replace: "The cache can be cold.\nThe queue can be full."}},
			want:  strings.ReplaceAll(strings.Replace(doc, "The cache can be cold.\n", "The cache can be cold.\nThe queue can be full.\n", 1), "\n", "\r\n"), made: 1},
		{name: "whole lines taken out leave no empty line", text: doc,
			edits: []Edit{{Find: "The cache can be cold.", Replace: ""}},
			want:  strings.Replace(doc, "The cache can be cold.\n", "", 1), made: 1},
		{name: "a change that would leave nothing", text: "Only line.\n",
			edits: []Edit{{Find: "Only line.", Replace: ""}}, want: "Only line.\n",
			failed: "the document would be empty after it"},
		{name: "a change that finds nothing", text: doc,
			edits: []Edit{{Find: " \n ", Replace: "x"}}, want: doc,
			failed: "it finds nothing"},
		{name: "one change made, one not", text: doc,
			edits: []Edit{{Find: "Nothing yet.", Replace: "Metrics."}, {Find: "The disk can be full.", Replace: "x"}},
			want:  strings.Replace(doc, "Nothing yet.", "Metrics.", 1), made: 1, failed: "not in the document"},
	} {
		got, made, failed := applyEdits(tt.text, tt.edits)
		if got != tt.want {
			t.Errorf("%s: the text is\n%q\nwant\n%q", tt.name, got, tt.want)
		}
		if len(made) != tt.made {
			t.Errorf("%s: %d changes made, want %d", tt.name, len(made), tt.made)
		}
		switch {
		case tt.failed == "" && len(failed) > 0:
			t.Errorf("%s: failed %+v", tt.name, failed)
		case tt.failed != "" && (len(failed) != 1 || !strings.Contains(failed[0].Why, tt.failed)):
			t.Errorf("%s: failed %+v, want one that says %q", tt.name, failed, tt.failed)
		}
	}
}

func TestParseDocuments_Changes(t *testing.T) {
	answer := "Here are my changes.\n" +
		"<<<EDIT docs/a.md>>>\n<<<FIND>>>\nold one\n<<<REPLACE>>>\nnew one\n<<<END>>>\n" +
		"<<<UNCHANGED docs/b.md>>>\n" +
		"<<<EDIT docs/a.md>>>\n\n<<<FIND>>>\nold two\nand more\n<<<REPLACE>>>\n<<<END>>>\n" +
		"<<<DOCUMENT docs/c.md>>>\n# C\n<<<END>>>\n"
	docs, err := parseDocuments(answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 {
		t.Fatalf("docs = %+v", docs)
	}
	a := docs[0]
	if a.Path != "docs/a.md" || len(a.Edits) != 2 || a.Edits[0] != (Edit{"old one", "new one"}) || a.Edits[1] != (Edit{"old two\nand more", ""}) {
		t.Errorf("the changes to one document, in two blocks: %+v", a)
	}
	if !docs[1].Unchanged || docs[2].Content != "# C\n" {
		t.Errorf("docs = %+v", docs)
	}
	for _, tt := range []struct{ answer, err string }{
		{"<<<EDIT docs/a.md>>>\n<<<REPLACE>>>\nx\n<<<END>>>\n", "a change to docs/a.md has no <<<FIND>>> line"},
		{"<<<EDIT docs/a.md>>>\n<<<FIND>>>\nx\n<<<END>>>\n", "a change to docs/a.md has no <<<FIND>>> line and <<<REPLACE>>> line after it"},
		{"<<<EDIT docs/a.md>>>\nI change this:\n<<<FIND>>>\nx\n<<<REPLACE>>>\ny\n<<<END>>>\n", "a change to docs/a.md has text before its <<<FIND>>> line"},
		{"<<<EDIT docs/a.md>>>\n<<<FIND>>>\nx\n<<<REPLACE>>>\ny\n", "a change to docs/a.md is not ended with <<<END>>>"},
		{"I would change nothing.", "the answer holds no document"},
	} {
		if _, err := parseDocuments(tt.answer); err == nil || !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%q: %v, want %q", tt.answer, err, tt.err)
		}
	}
}

func TestNamesLeft(t *testing.T) {
	names := map[string]string{"D4": "D27 took its place", "A2": "the owner answered it"}
	text := "# Rules\n\nA game is 5 minutes (D4).\nD40 stands.\nSee D4/A2 for why.\nAD4 is a name.\n"
	got := namesLeft(text, names)
	for _, want := range []string{
		`line 3 names D4 (D27 took its place): "A game is 5 minutes (D4)."`,
		`line 5 names D4 (D27 took its place): "See D4/A2 for why."`,
		`line 5 names A2 (the owner answered it): "See D4/A2 for why."`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("namesLeft = %s\nwant it to hold %s", got, want)
		}
	}
	if strings.Contains(got, "line 4") || strings.Contains(got, "line 6") {
		t.Errorf("an ID inside another name is not the ID: %s", got)
	}
	if got := namesLeft("Nothing of the sort.\n", names); got != "" {
		t.Errorf("a text that names none: %s", got)
	}
}

// edit is the block of a change, as a role writes one.
func edit(path, find, replace string) string {
	return fmt.Sprintf("<<<EDIT %s>>>\n<<<FIND>>>\n%s\n<<<REPLACE>>>\n%s\n<<<END>>>\n", path, find, replace)
}

const restAsked = "You answered this question before. Your answer was read, and what could be done of it is done"

// A written document is changed, not written again: what no change finds
// stays as it is, word for word, and the record and the minutes say what
// changed. A document longer than one handed in whole may be (the owner's
// work-list.md was 41,711 bytes) is changed all the same.
func TestEdits_AWrittenDocumentIsChanged(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	long := "# Risks\n\nThe database can be down.\n\n" + strings.Repeat("A line of what can fail, and how it is seen.\n", maxDocument/40) + "\n## Last\n\nNothing yet.\n"
	if len(long) <= maxDocument || len(long) > maxEditable {
		t.Fatalf("the document of the test is %d bytes", len(long))
	}
	putFile(t, root, "docs/qa/risks.md", long)
	base := agreeable(roster)
	model := &table{answer: func(c call) (string, error) {
		if c.Step == "documents" && c.Role == "skeptic" {
			return "My changes.\n" + edit("docs/qa/risks.md", "The database can be down.", "The database can be down, and the cache with it.") +
				edit("docs/qa/risks.md", "Nothing yet.", "The health endpoint says which one."), nil
		}
		return base(c)
	}}

	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")

	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := strings.Replace(strings.Replace(long, "The database can be down.", "The database can be down, and the cache with it.", 1), "Nothing yet.", "The health endpoint says which one.", 1)
	if got := readFile(t, root, "docs/qa/risks.md"); got != want {
		t.Errorf("the document is not the one it was with the two changes made (%d bytes, want %d)", len(got), len(want))
	}
	if model.count("skeptic", "documents") != 1 {
		t.Errorf("the skeptic was asked %d times", model.count("skeptic", "documents"))
	}
	var doc WrittenDocument
	for _, d := range plan.Documents {
		if d.Path == "docs/qa/risks.md" {
			doc = d
		}
	}
	if doc.Unchanged || doc.Changes != 2 || len(doc.Edits) != 2 || doc.Edits[1].Replace != "The health endpoint says which one." || len(doc.NotMade) != 0 {
		t.Errorf("the record of the document: %+v", doc)
	}
	minutes := readFile(t, root, plan.Dir()+"/minutes.md")
	for _, want := range []string{"- `docs/qa/risks.md` (skeptic): 2 changes\n", "<details><summary>The changes</summary>", "  1. Was:\n\n  ```\n  The database can be down.\n  ```\n\n  Now:\n\n  ```\n  The database can be down, and the cache with it.\n  ```\n"} {
		if !strings.Contains(minutes, want) {
			t.Errorf("the minutes should say %q:\n%s", want, minutes)
		}
	}
	// What was changed is read against the rules like what is written.
	if reading := model.promptOf("skeptic", "rulecheck"); reading != "" && !strings.Contains(reading, "The health endpoint says which one.") {
		t.Errorf("the check of the rules does not read the document as it is now")
	}
}

// What of an answer can be done is done; what cannot is asked for alone, of
// the document as it stands then. What that answer still cannot do is on
// record, and the document keeps what was made.
func TestEdits_WhatCannotBeDoneIsAskedForAlone(t *testing.T) {
	for _, tt := range []struct {
		name string
		rest string // the answer to what was left
		want string // the document after
		made int
		not  string
	}{
		{name: "the change is made at the second asking",
			rest: edit("docs/qa/risks.md", "The disk can fill up.", "The disk can fill up, and logs stop."),
			want: "# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up, and logs stop.\n", made: 2},
		{name: "the change is left out",
			rest: "<<<UNCHANGED docs/qa/risks.md>>>\n",
			want: "# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up.\n", made: 1},
		{name: "the change cannot be made at the second asking either",
			rest: edit("docs/qa/risks.md", "The disk is full.", "x"),
			want: "# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up.\n", made: 1,
			not: "a change could not be made: the passage it finds is not in the document as it stands"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			roster := mustRoster(t, testRoster)
			putFile(t, root, "docs/qa/risks.md", "# Risks\n\nThe database can be down.\nThe disk can fill up.\n")
			base := agreeable(roster)
			var rest string
			model := &table{answer: func(c call) (string, error) {
				if c.Step == "documents" && c.Role == "skeptic" {
					if strings.Contains(c.Prompt, restAsked) {
						rest = c.Prompt
						return tt.rest, nil
					}
					// One change is made; the other copies its passage wrong.
					return edit("docs/qa/risks.md", "The database can be down.", "The database can be down, and the cache with it.") +
						edit("docs/qa/risks.md", "The disk can be full.", "The disk can fill up, and logs stop."), nil
				}
				return base(c)
			}}

			plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")

			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := model.count("skeptic", "documents"); got != 2 {
				t.Fatalf("the skeptic was asked %d times, want once and once for what was left", got)
			}
			// Asked for what was left alone, of the document as it stands with
			// what was made: the change it could not make, and why.
			for _, want := range []string{restAsked,
				"===== docs/qa/risks.md\n# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up.\n",
				"- docs/qa/risks.md: a change could not be made: the passage it finds is not in the document as it stands",
				"  The change was:\n<<<EDIT docs/qa/risks.md>>>\n<<<FIND>>>\nThe disk can be full.\n<<<REPLACE>>>\nThe disk can fill up, and logs stop.\n<<<END>>>\n"} {
				if !strings.Contains(rest, want) {
					t.Errorf("the question for what was left should say %q:\n%s", want, rest[max(0, len(rest)-1500):])
				}
			}
			if got := readFile(t, root, "docs/qa/risks.md"); got != tt.want {
				t.Errorf("the document:\n%s\nwant\n%s", got, tt.want)
			}
			var doc WrittenDocument
			for _, d := range plan.Documents {
				if d.Path == "docs/qa/risks.md" {
					doc = d
				}
			}
			if doc.Changes != tt.made || doc.Unchanged {
				t.Errorf("the record: %+v, want %d changes", doc, tt.made)
			}
			switch {
			case tt.not == "" && len(doc.NotMade) > 0:
				t.Errorf("not made: %v", doc.NotMade)
			case tt.not != "" && (len(doc.NotMade) != 1 || !strings.Contains(doc.NotMade[0], tt.not)):
				t.Errorf("not made: %v, want %q", doc.NotMade, tt.not)
			}
			if tt.not != "" {
				if minutes := readFile(t, root, plan.Dir()+"/minutes.md"); !strings.Contains(minutes, "  - **not made**: "+tt.not) {
					t.Errorf("the minutes do not say what was not made:\n%s", minutes)
				}
			}
		})
	}
}

// What an answer left undone is kept with it. A meeting that stops while it
// asks for that goes on by asking for that alone: the answer that was taken
// in is not asked for again, and its changes are not made twice.
func TestEdits_GoingOnAsksForWhatWasLeft(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	putFile(t, root, "docs/qa/risks.md", "# Risks\n\nThe database can be down.\nThe disk can fill up.\n")
	base := agreeable(roster)
	down := true
	model := &table{answer: func(c call) (string, error) {
		if c.Step == "documents" && c.Role == "skeptic" {
			if strings.Contains(c.Prompt, restAsked) {
				if down {
					return "", errors.New("the model is not there")
				}
				return edit("docs/qa/risks.md", "The disk can fill up.", "The disk can fill up, and logs stop."), nil
			}
			return edit("docs/qa/risks.md", "The database can be down.", "The database can be down, and the cache with it.") +
				edit("docs/qa/risks.md", "The disk can be full.", "The disk can fill up, and logs stop."), nil
		}
		return base(c)
	}}
	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")
	if err == nil {
		t.Fatal("the meeting went on without the model")
	}
	if got := readFile(t, root, "docs/qa/risks.md"); got != "# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up.\n" {
		t.Fatalf("what the first answer made is not kept:\n%s", got)
	}

	down = false
	before := model.count("skeptic", "documents")
	if _, err := Run(context.Background(), Options{Root: root, ID: plan.ID, Roster: roster, Model: model, Repos: testRepos, Now: fixedNow}); err != nil {
		t.Fatalf("going on: %v", err)
	}
	if got := model.count("skeptic", "documents") - before; got != 1 {
		t.Errorf("going on asked the skeptic %d times, want once, for what was left", got)
	}
	if got := readFile(t, root, "docs/qa/risks.md"); got != "# Risks\n\nThe database can be down, and the cache with it.\nThe disk can fill up, and logs stop.\n" {
		t.Errorf("the document after going on:\n%s", got)
	}
	again, err := ReadRecord(root, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != LiveFinished {
		t.Errorf("record status = %s", again.Status)
	}
	held, err := Run(context.Background(), Options{Root: root, ID: plan.ID, Roster: roster, Model: model, Repos: testRepos, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range held.Documents {
		if d.Path == "docs/qa/risks.md" && (d.Changes != 2 || len(d.NotMade) != 0) {
			t.Errorf("replayed, the record of the document is %+v, want both changes made", d)
		}
	}
}

// Read again after the owner's word, a document that still names a decision
// another took the place of may have been left as it was where it should have
// changed: its owner is asked about those lines.
func TestEdits_ReadAgainStillNamingWhatWasReplaced(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	var said hook
	var rest string
	model := &table{}
	model.answer = func(c call) (string, error) {
		said.at(c, 2, "builder", "propose", func() {
			if _, err := Say(root, ownerPlan, "It has to work on a phone.", "", fixedNow()); err != nil {
				t.Error(err)
			}
		})
		switch {
		case c.Step == "documents" && c.Role == "owner":
			return "<<<DOCUMENT docs/product/requirements.md>>>\n# Requirements\n\nBuild the health endpoint only (D1).\n<<<END>>>\n", nil
		case c.Step == "reread" && c.Role == "owner" && strings.Contains(c.Prompt, restAsked):
			rest = c.Prompt
			return edit("docs/product/requirements.md", "Build the health endpoint only (D1).", "Build the health endpoint, and show it on a phone (D2)."), nil
		case c.Step == "reread" && c.Role == "owner":
			return "<<<UNCHANGED docs/product/requirements.md>>>\n", nil
		}
		return owning(roster)(c)
	}
	plan, err := holdPlan(t, root, roster, model, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := model.count("owner", "reread"); got != 2 {
		t.Fatalf("the owner read its document again %d times, want once and once about what it still names", got)
	}
	if want := `- docs/product/requirements.md: it still names what no longer holds, line 3 names D1 (D2 took its place): "Build the health endpoint only (D1)."`; !strings.Contains(rest, want) {
		t.Errorf("the owner is not told what its document still names (%q):\n%s", want, rest[max(0, len(rest)-1200):])
	}
	if got := readFile(t, root, "docs/product/requirements.md"); got != "# Requirements\n\nBuild the health endpoint, and show it on a phone (D2).\n" {
		t.Errorf("the document:\n%s", got)
	}
	if len(plan.Revisions) != 1 {
		t.Fatalf("revisions = %+v", plan.Revisions)
	}
	for _, d := range plan.Revisions[0].Documents {
		if d.Path == "docs/product/requirements.md" && (d.Unchanged || d.Changes != 1) {
			t.Errorf("the record of the document read again: %+v", d)
		}
	}
	// The other roles were not asked about what they did not name.
	for _, role := range []string{"designer", "skeptic"} {
		if got := model.count(role, "reread"); got != 1 {
			t.Errorf("%s read its document again %d times, want once", role, got)
		}
	}
}
