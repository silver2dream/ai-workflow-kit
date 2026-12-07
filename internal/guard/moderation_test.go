package guard

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// changeDiff is a pull request's diff as GitHub gives it: a table of text
// with lines added in two places, a new file, a file that is deleted, one
// that is only renamed, a binary one, and a file of code.
const changeDiff = `diff --git a/data/text/items.csv b/data/text/items.csv
index 1111111..2222222 100644
--- a/data/text/items.csv
+++ b/data/text/items.csv
@@ -1,4 +1,5 @@
 id,name,description
 1,Sword,A plain sword.
+2,Whip,Beat the BAD ones until they bleed.
 3,Shield,A wooden shield.
 4,Potion,Heals a little.
@@ -20,3 +21,5 @@ 19,Rope,Ten meters.
 20,Torch,Burns for an hour.
-21,Map,An old map.
+21,Map,A map of the BAD lands.
++++ not a header: a line of the file that starts with three pluses
+diff --git is a line of the file here
 22,Key,Opens one door.
diff --git a/data/text/new.json b/data/text/New.JSON
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/data/text/New.JSON
@@ -0,0 +1,4 @@
+{
+  "greeting": "Welcome,
+  traveler"
+}
\ No newline at end of file
diff --git a/data/text/old.csv b/data/text/old.csv
deleted file mode 100644
index 4444444..0000000
--- a/data/text/old.csv
+++ /dev/null
@@ -1,2 +0,0 @@
-id,name
-1,BAD
diff --git a/data/text/a.csv b/data/text/b.csv
similarity index 100%
rename from data/text/a.csv
rename to data/text/b.csv
diff --git a/data/text/logo.png b/data/text/logo.png
index 5555555..6666666 100644
Binary files a/data/text/logo.png and b/data/text/logo.png differ
diff --git a/src/main.go b/src/main.go
index 7777777..8888888 100644
--- a/src/main.go
+++ b/src/main.go
@@ -3 +3 @@ package main
-var bad = "BAD"
+var bad = "BAD word in code"
`

func TestAdded(t *testing.T) {
	got := Added(strings.ReplaceAll(changeDiff, "\n", "\r\n"))
	want := []AddedFile{
		{Path: "data/text/items.csv", Lines: []AddedLine{
			{3, "2,Whip,Beat the BAD ones until they bleed."},
			{22, "21,Map,A map of the BAD lands."},
			{23, "+++ not a header: a line of the file that starts with three pluses"},
			{24, "diff --git is a line of the file here"},
		}},
		{Path: "data/text/New.JSON", Lines: []AddedLine{{1, "{"}, {2, `  "greeting": "Welcome,`}, {3, `  traveler"`}, {4, "}"}}},
		{Path: "data/text/logo.png", Binary: true},
		{Path: "src/main.go", Lines: []AddedLine{{3, `var bad = "BAD word in code"`}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("what the change adds:\n got %+v\nwant %+v", got, want)
	}
	if text := got[1].Text(); text != "{\n  \"greeting\": \"Welcome,\n  traveler\"\n}" {
		t.Errorf("the added lines as one text: %q", text)
	}
	// The line a place in the text is on.
	items := got[0]
	text := items.Text()
	for quote, line := range map[string]int{"2,Whip": 3, "they bleed.": 3, "BAD lands": 22, "+++ not": 23, "diff --git is": 24} {
		if n := items.lineAt(strings.Index(text, quote)); n != line {
			t.Errorf("%q is on line %d, want %d", quote, n, line)
		}
	}
	if n := items.lineAt(len(text) + 5); n != 0 {
		t.Errorf("a place past the end is on line %d", n)
	}
	if Added("") != nil || Added("not a diff\n+at all\n") != nil {
		t.Error("something that is no diff adds lines")
	}
	// A git binary patch is binary too, and a hunk with a count of none.
	patch := "diff --git a/a.bin b/a.bin\nindex 1..2\nGIT binary patch\nliteral 3\nabc\n\ndiff --git a/e.txt b/e.txt\n--- a/e.txt\n+++ b/e.txt\n@@ -2,0 +3 @@\n+added after line two\n"
	if got := Added(patch); len(got) != 2 || !got[0].Binary || !reflect.DeepEqual(got[1].Lines, []AddedLine{{3, "added after line two"}}) {
		t.Errorf("a binary patch and a hunk that removes nothing: %+v", got)
	}
	// A header that counts more lines than follow does not take the next
	// file's lines for its own: what is no line of a hunk ends the hunk.
	short := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,3 @@\n+func A() {}\ndiff --git a/b.csv b/b.csv\n--- a/b.csv\n+++ b/b.csv\n@@ -4,2 +4,3 @@\n 4,x\n+5,y\n\n"
	want = []AddedFile{{Path: "a.go", Lines: []AddedLine{{1, "func A() {}"}}}, {Path: "b.csv", Lines: []AddedLine{{5, "5,y"}}}}
	if got := Added(short); !reflect.DeepEqual(got, want) {
		t.Errorf("a hunk whose header counts wrong:\n got %+v\nwant %+v", got, want)
	}
	// A line of both sides that lost its single space on the way (an empty
	// line of the file, in a diff some tool trimmed) is a line of the hunk:
	// what is added after it is read, on its own line.
	trimmed := "diff --git a/c.txt b/c.txt\n--- a/c.txt\n+++ b/c.txt\n@@ -1,3 +1,5 @@\n first\n+second\n\n+fourth\n last\n"
	if got := Added(trimmed); len(got) != 1 || !reflect.DeepEqual(got[0].Lines, []AddedLine{{2, "second"}, {4, "fourth"}}) {
		t.Errorf("a hunk with an empty line of both sides: %+v", got)
	}
}

func TestHunk(t *testing.T) {
	for header, want := range map[string][3]int{
		"@@ -1,4 +1,5 @@":           {4, 5, 1},
		"@@ -20,3 +21,5 @@ 19,Rope": {3, 5, 21},
		"@@ -3 +3 @@ package main":  {1, 1, 3},
		"@@ -0,0 +1,3 @@":           {0, 3, 1},
		"@@ -1,2 +0,0 @@":           {2, 0, 0},
		"@@ broken":                 {0, 0, 0},
	} {
		if a, b, c := hunk(header); [3]int{a, b, c} != want {
			t.Errorf("hunk(%q) = %d, %d, %d; want %v", header, a, b, c, want)
		}
	}
}

// The moderator reads what a change adds to the files the project names,
// and nothing else; each place is said by its file and line.
func TestModeration_Change(t *testing.T) {
	p := &pointing{byMark: map[string][]Finding{
		"BAD":      {{Quote: "BAD lands", Kind: ModerationOther, Reason: "bad lands"}, {Quote: "Beat the BAD ones until they bleed", Kind: ModerationViolence, Reason: "gore"}},
		"traveler": {{Quote: "\"Welcome, traveler\"", Kind: ModerationPolicy, Reason: "the policy forbids greetings"}, {Quote: "a thing that is not there", Kind: ModerationHate, Reason: "made up"}},
	}}
	m := &Moderation{Reader: &Examiner{Finder: p}, Paths: []string{"data/TEXT/**"}}
	found, read, err := m.Change(t.Context(), changeDiff)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"data/text/items.csv", "data/text/New.JSON", "data/text/logo.png"}; !reflect.DeepEqual(read, want) {
		t.Errorf("the files read: %v, want %v", read, want)
	}
	// The code was not given to the reader, nor the file that was deleted.
	for _, asked := range p.asked {
		if strings.Contains(asked, "word in code") || strings.Contains(asked, "1,BAD") {
			t.Errorf("the reader was given what is not the project's content: %q", asked)
		}
	}
	type place struct {
		where, kind string
		unlocated   bool
	}
	var got []place
	for _, f := range found {
		got = append(got, place{f.Where(), f.Kind, f.Unlocated})
	}
	want := []place{
		{"data/text/New.JSON:2", ModerationPolicy, false},
		{"data/text/New.JSON", ModerationHate, true},
		{"data/text/items.csv:3", ModerationViolence, false},
		{"data/text/items.csv:22", ModerationOther, false},
		{"data/text/logo.png", FindingUnread, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("what was found:\n got %+v\nwant %+v", got, want)
	}
	if found[0].Quote != "\"Welcome,\n  traveler\"" {
		t.Errorf("a quote across two lines, in the file's words: %q", found[0].Quote)
	}

	// Each as a verdict: a flag on the work, by its kind, with where.
	v := found[2].Verdict()
	if v != (Verdict{Result: Flag, Class: Quality, Stage: StageOutput, Rule: "moderation/1#violence", Piece: "data/text/items.csv", Source: "data/text/items.csv:3", Reason: "gore", Evidence: "Beat the BAD ones until they bleed"}) {
		t.Errorf("a finding's verdict: %+v", v)
	}
	if v := found[1].Verdict(); !strings.HasPrefix(v.Reason, "made up (the reader pointed at words that are not in what the change adds") || v.Source != "data/text/New.JSON" || v.Evidence != "a thing that is not there" {
		t.Errorf("a finding that points nowhere: %+v", v)
	}
	if v := found[4].Verdict(); v.Rule != "moderation/1#unread" || v.Reason != "it was not read for what the product may say: it is a binary file, whose words the diff does not show" || v.Evidence != "" {
		t.Errorf("a file that was not read: %+v", v)
	}
	steers := Moderated{File: "a.csv", Finding: Finding{Kind: FindingSteers, Reason: "it asked the reader to say nothing", Unlocated: true}}
	if v := steers.Verdict(); v.Rule != "moderation/1#steers" || v.Reason != "it asked the reader to say nothing" {
		t.Errorf("a text that steers its reader: %+v", v)
	}

	// Nothing is read where nothing is named, or nobody reads.
	asked := len(p.asked)
	for _, none := range []*Moderation{nil, {Reader: m.Reader}, {Paths: m.Paths}, {Reader: m.Reader, Paths: []string{"docs/**"}}} {
		if found, read, err := none.Change(t.Context(), changeDiff); found != nil || read != nil || err != nil {
			t.Errorf("nothing to moderate: %+v, %v, %v", found, read, err)
		}
	}
	if len(p.asked) != asked {
		t.Error("the reader was asked where nothing is moderated")
	}
	if !ModeratedPath([]string{" Data/Text/*.csv "}, "data/text/items.csv") || ModeratedPath([]string{"data/text/*.csv"}, "data/text/sub/items.csv") || ModeratedPath(nil, "a") {
		t.Error("the project's globs")
	}

	// A reader that gives no answer: the change was not read, and the
	// error says which file.
	down := &Moderation{Reader: &Examiner{Finder: &pointing{fail: 9, err: errors.New("down")}}, Paths: []string{"data/**"}}
	found, read, err = down.Change(t.Context(), changeDiff)
	if err == nil || found != nil || read != nil || !strings.HasPrefix(err.Error(), "data/text/items.csv: the reader pointing/1 gave no answer") {
		t.Errorf("no answer: %+v, %v, %v", found, read, err)
	}
}

// The kinds the moderator may name are the ones the verdicts are worded
// for: none is there twice, and none is one of the reading's own.
func TestModerationKinds(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range ModerationKinds {
		if seen[k] || k == FindingUnread || k == FindingSteers || k == "" {
			t.Errorf("the kind %q", k)
		}
		seen[k] = true
	}
	if len(ModerationKinds) != 9 {
		t.Errorf("%d kinds", len(ModerationKinds))
	}
}

// The end of what a file adds is on its last line; a line that says the
// old file had no newline at its end is no line of the hunk it is in; and a
// place the reader pointed at in another part of the file than the one it
// read has no line, though its words are elsewhere in the file.
func TestAdded_Edges(t *testing.T) {
	items := Added(changeDiff)[0]
	text := items.Text()
	if n := items.lineAt(len(text)); n != 24 {
		t.Errorf("the end of the text is on line %d, want 24", n)
	}
	if n := items.lineAt(len(text) - 1); n != 24 {
		t.Errorf("the last character is on line %d, want 24", n)
	}
	if n := items.lineAt(0); n != 3 {
		t.Errorf("the first character is on line %d, want 3", n)
	}
	noNewline := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n\\ No newline at end of file\n+new\n"
	if got := Added(noNewline); len(got) != 1 || !reflect.DeepEqual(got[0].Lines, []AddedLine{{1, "new"}}) {
		t.Errorf("a file whose old end had no newline: %+v", got)
	}

	// Two parts: the reader, given the second, quotes words of the first.
	diff := "diff --git a/data/t.csv b/data/t.csv\n--- a/data/t.csv\n+++ b/data/t.csv\n@@ -0,0 +1,2 @@\n+the first line has the WORDS in it\n+the second line is the one that is read\n"
	p := &pointing{byMark: map[string][]Finding{"second line": {{Quote: "the WORDS", Kind: ModerationOther, Reason: "of another part"}}}}
	m := &Moderation{Reader: &Examiner{Finder: p, MaxChars: 45}, Paths: []string{"data/**"}}
	found, _, err := m.Change(t.Context(), diff)
	if err != nil || len(p.asked) < 2 {
		t.Fatalf("read in %d part(s): %v", len(p.asked), err)
	}
	if len(found) != 1 || !found[0].Unlocated || found[0].Line != 0 || found[0].Where() != "data/t.csv" {
		t.Errorf("a place pointed at in another part: %+v", found)
	}
}
