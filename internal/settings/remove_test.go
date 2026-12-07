package settings

import (
	"strings"
	"testing"
)

// A key taken out leaves the comment above it above the key that follows:
// the comment above a file's first key is often the file's own (found on the
// way of design.md §5.5, 5.2: the roster's model taken out on agy took the
// roster's header with it).
func TestRemove_KeepsTheCommentAbove(t *testing.T) {
	const file = "# The council of the demo.\n# Two roles.\nmodel: sonnet\n\n# How far a plan goes.\nlimits:\n  topics: 2\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	roster := readRoster(t, file)
	roster.Model = ""
	out, err := ApplyRoster([]byte(file), *roster)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if strings.Contains(got, "model:") || !strings.HasPrefix(got, "# The council of the demo.\n# Two roles.\n") || !strings.Contains(got, "# How far a plan goes.\nlimits:") {
		t.Errorf("the comments:\n%s", got)
	}

	// Of a mapping: the first key's comment stays above the mapping; another
	// key's joins the next key's own; the last key's goes with it, as there is
	// no key after it.
	doc, err := parse([]byte("# one\na: 1\n# two\nb: 2\n# three\nc: 3\n# four\nd: 4\n"))
	if err != nil {
		t.Fatal(err)
	}
	top := document(doc)
	remove(top, "a")
	if top.HeadComment != "# one" || top.Content[0].Value != "b" || top.Content[0].HeadComment != "# two" {
		t.Errorf("after a: %q, %q %q", top.HeadComment, top.Content[0].Value, top.Content[0].HeadComment)
	}
	remove(top, "c")
	if top.Content[2].Value != "d" || top.Content[2].HeadComment != "# three\n\n# four" {
		t.Errorf("after c: %q %q", top.Content[2].Value, top.Content[2].HeadComment)
	}
	remove(top, "d")
	remove(top, "none")
	if len(top.Content) != 2 || top.Content[0].HeadComment != "# two" || top.HeadComment != "# one" {
		t.Errorf("after d: %d keys, %q, %q", len(top.Content)/2, top.Content[0].HeadComment, top.HeadComment)
	}
	// The mapping's comment of before is kept, the first key's after it.
	doc, _ = parse([]byte("x: 1\ny: 2\n"))
	top = document(doc)
	top.HeadComment, top.Content[0].HeadComment = "# file", "# x"
	remove(top, "x")
	if top.HeadComment != "# file\n\n# x" {
		t.Errorf("a mapping's own comment: %q", top.HeadComment)
	}
}
