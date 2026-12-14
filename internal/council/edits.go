package council

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// A role changes a document that is written by handing in what changes in
// it, not the whole of it: the passage it changes, copied from the document
// as it stands, and what that passage becomes. It reads the whole document,
// all the same; only what it writes is the change. A document that is not
// written yet is handed in whole.

// Edit is a change a role makes to a document as it stands: the passage it
// finds, and what that passage becomes ("" takes it out).
type Edit struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// editFailure is a change that could not be made, and why.
type editFailure struct {
	Edit Edit
	Why  string
}

// applyEdits makes changes to a text, in order: each one finds its passage
// in the text as the ones before it left it. It returns the text, the
// changes it made, and the ones it could not make and why; a change that
// cannot be made leaves the text as it was. A text that ends its lines with
// \r\n keeps doing so.
func applyEdits(text string, edits []Edit) (string, []Edit, []editFailure) {
	crlf := strings.Contains(text, "\r\n")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var made []Edit
	var failed []editFailure
	for _, e := range edits {
		find := strings.ReplaceAll(e.Find, "\r\n", "\n")
		replace := strings.ReplaceAll(e.Replace, "\r\n", "\n")
		if strings.TrimSpace(find) == "" {
			failed = append(failed, editFailure{e, "it finds nothing: copy the passage it changes after <<<FIND>>>"})
			continue
		}
		start, end, found := locate(text, find)
		switch {
		case found == 0:
			failed = append(failed, editFailure{e, "the passage it finds is not in the document as it stands: copy it exactly, in whole lines"})
			continue
		case found > 1:
			failed = append(failed, editFailure{e, fmt.Sprintf("the passage it finds is in the document %d times: copy more of the lines around it, so that it is there once", found)})
			continue
		}
		next := text[:start] + replace + text[end:]
		// Whole lines taken out take their line break with them.
		if replace == "" && (start == 0 || text[start-1] == '\n') && end < len(text) && text[end] == '\n' {
			next = text[:start] + text[end+1:]
		}
		if strings.TrimSpace(next) == "" {
			failed = append(failed, editFailure{e, "the document would be empty after it"})
			continue
		}
		text = next
		made = append(made, e)
	}
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, made, failed
}

// locate finds a passage in a text: where it starts and ends, and how many
// times it is there. A passage that is not there as it is written is looked
// for line by line, first with the spaces at the ends of lines left out, then
// with the spaces at both ends: a model copying a passage drops a trailing
// space, or the indent of a list. Only a passage that is there once is
// found.
func locate(text, find string) (start, end, found int) {
	switch n := strings.Count(text, find); {
	case n == 1:
		i := strings.Index(text, find)
		return i, i + len(find), 1
	case n > 1:
		return 0, 0, n
	}
	lines := strings.Split(text, "\n")
	offsets := make([]int, len(lines))
	at := 0
	for i, line := range lines {
		offsets[i] = at
		at += len(line) + 1
	}
	wanted := strings.Split(strings.Trim(find, "\n"), "\n")
	for _, same := range []func(string) string{
		func(s string) string { return strings.TrimRight(s, " \t") },
		strings.TrimSpace,
	} {
		blank := true
		for _, w := range wanted {
			if same(w) != "" {
				blank = false
			}
		}
		if blank {
			return 0, 0, 0
		}
		first, count := -1, 0
		for i := 0; i+len(wanted) <= len(lines); i++ {
			match := true
			for j, w := range wanted {
				if same(lines[i+j]) != same(w) {
					match = false
					break
				}
			}
			if match {
				if first < 0 {
					first = i
				}
				count++
			}
		}
		switch {
		case count == 1:
			last := first + len(wanted) - 1
			return offsets[first], offsets[last] + len(lines[last]), 1
		case count > 1:
			return 0, 0, count
		}
	}
	return 0, 0, 0
}

// supersededNames are the decisions and assumptions of a plan that a
// document should no longer name, and why: the decisions another took the
// place of, the ones taken back, and the assumptions the owner answered.
func supersededNames(plan *Plan) map[string]string {
	names := map[string]string{}
	replaced := func(decisions []Decision) {
		for _, d := range decisions {
			if d.Replaces != "" {
				names[d.Replaces] = d.ID + " took its place"
			}
		}
	}
	for i := range plan.Topics {
		replaced(plan.Topics[i].Decisions)
	}
	for i := range plan.Revisions {
		review := &plan.Revisions[i]
		replaced(review.Decisions)
		for _, w := range review.Withdrawn {
			names[w.ID] = "it was taken back"
		}
		for _, a := range review.Answered {
			names[a.ID] = "the owner answered it"
		}
	}
	return names
}

// namesLeft says where a text still names any of names, a line at a time:
// what a role may have left as it was when it should have changed it. An
// empty answer says it names none of them.
func namesLeft(text string, names map[string]string) string {
	if len(names) == 0 {
		return ""
	}
	ids := make([]string, 0, len(names))
	for id := range names {
		ids = append(ids, regexp.QuoteMeta(id))
	}
	sort.Strings(ids)
	// An ID is a word of its own: D4 is not in D40 or in AD4.
	pattern := regexp.MustCompile(`(?:^|[^A-Za-z0-9_])(` + strings.Join(ids, "|") + `)(?:[^A-Za-z0-9_]|$)`)
	var found []string
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		// Each match is looked for from the end of the ID before it, not of
		// the match: two IDs share the character between them ("D4/D5").
		var named []string
		for i := 0; i < len(line); {
			m := pattern.FindStringSubmatchIndex(line[i:])
			if m == nil {
				break
			}
			if id := line[i+m[2] : i+m[3]]; !contains(named, id) {
				named = append(named, id)
			}
			i += m[3]
		}
		for _, id := range named {
			found = append(found, fmt.Sprintf("line %d names %s (%s): %q", n+1, id, names[id], shortLine(line)))
		}
	}
	return strings.Join(found, "; ")
}

// shortLine is a line of a document, cut down to what a question can quote.
func shortLine(line string) string {
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= 160 {
		return line
	}
	r := []rune(line)
	return string(r[:160]) + "…"
}
