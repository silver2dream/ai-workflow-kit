package council

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// handing is a step at which a role hands in documents.
type handing struct {
	step string
	role *Role
	// asked are the documents the role may hand in; must are the ones it
	// has to answer for, with the document, its changes, or the line that
	// leaves it as it is.
	asked, must []string
	// prompt is the question, for these of the asked documents as they
	// stand.
	prompt func(docs []string) string
	// missing says why a document of must has to be answered for.
	missing func(doc string) string
	// stale, when set, says what a document of asked still says after the
	// answer that it should not; "" when nothing.
	stale func(text string) string
}

// leftItem is what of an answer could not be done: the document, why, and
// the change it was, when it was one.
type leftItem struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	Edit *Edit  `json:"edit,omitempty"`
	// Missing says the document was not answered for, and has to be.
	Missing bool `json:"missing,omitempty"`
}

// takenIn is what was done with an answer: what became of each document it
// answered for, and what could not be done.
type takenIn struct {
	written []WrittenDocument
	left    []leftItem
}

// restSuffix names the step that asks a role for what its answer left
// undone.
const restSuffix = " (the rest)"

// handIn settles an answer that holds a role's documents. What can be done
// of it is done: documents it does not own are turned away, the changes it
// makes are made, the documents it hands in whole are written. What cannot
// (a change whose passage is not found, a document it did not answer for,
// one too long to be handed in whole) is asked for once more, alone, of the
// documents as they stand then. What that answer still cannot do is on
// record, and the documents keep what was made.
//
// An answer that cannot be read at all (no document in it, a block not
// ended) is asked for again whole, as any answer is.
func (p *planner) handIn(ctx context.Context, h handing) ([]WrittenDocument, error) {
	var first takenIn
	err := p.session.settle(ctx, h.step, h.role.Voice(), h.prompt(h.asked), func(answer string, replay bool) error {
		taken, err := p.takeIn(h, answer, replay)
		if err != nil {
			return err
		}
		if !replay {
			p.session.did(h.step, taken.filesOut())
			if h.stale != nil {
				taken.left = append(taken.left, p.staleIn(h)...)
			}
			if err := p.session.keepLeft(h.step, taken.left); err != nil {
				return broken{err}
			}
		}
		first = taken
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !p.session.wasAsked(h.step) {
		// What a remembered answer left undone was worked out when it was
		// given: its changes are made by now, and cannot be found again.
		if left, ok := p.session.leftBy(h.step); ok {
			first.forget(left)
		}
	}
	if len(first.left) == 0 {
		return first.written, nil
	}

	docs := pathsOf(first.left)
	p.session.say("  %s: %d point(s) of the answer could not be done; asking for them alone", h.step, len(first.left))
	rest := h
	rest.step, rest.must, rest.stale = h.step+restSuffix, docs, nil
	var second takenIn
	err = p.session.settle(ctx, rest.step, h.role.Voice(), h.prompt(docs)+restText(first.left), func(answer string, replay bool) error {
		taken, err := p.takeIn(rest, answer, replay)
		if err != nil {
			return err
		}
		var missing []string
		for _, item := range taken.left {
			if item.Missing {
				missing = append(missing, item.Why)
			}
		}
		if len(missing) > 0 {
			return errors.New(strings.Join(missing, "; "))
		}
		if !replay {
			p.session.did(rest.step, taken.filesOut())
			if err := p.session.keepLeft(rest.step, taken.left); err != nil {
				return broken{err}
			}
		}
		second = taken
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !p.session.wasAsked(rest.step) {
		if left, ok := p.session.leftBy(rest.step); ok {
			second.forget(left)
		}
	}
	return joinRest(h.role.ID, first.written, second.written, second.left), nil
}

// takeIn does what an answer of a step can do: it reads the documents of the
// answer, turns away what the role may not write, makes the changes and
// writes the documents handed in whole. An answer of an earlier run is not
// acted on again: it was then, and what is on disk now may have been
// changed by hand since.
func (p *planner) takeIn(h handing, answer string, replay bool) (takenIn, error) {
	docs, err := parseDocuments(answer)
	if err != nil {
		return takenIn{}, err
	}
	// A role that writes game data writes it whole: a schema it hands in
	// defines tables, and each reads a file of the role's that the topic may
	// not have named.
	data := slices.ContainsFunc(h.asked, p.isGameData)
	mayWrite := func(doc string) bool {
		return contains(h.asked, doc) || data && p.isGameData(doc)
	}
	var t takenIn
	type write struct{ path, content string }
	var writes []write
	leave := func(doc, why string) { t.left = append(t.left, leftItem{Path: doc, Why: why}) }
	handedIn := map[string]bool{}
	for _, doc := range docs {
		switch {
		case !h.role.OwnsDocument(doc.Path):
			// Not an error of form: the document is left out and the
			// minutes say so. A role does not get to write what another
			// role owns, however it asks.
			t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID,
				Refused: fmt.Sprintf("%s does not own this document", h.role.ID)})
			continue
		case !contains(h.asked, doc.Path) && p.tooLong(doc.Path) != "":
			continue // too long to be changed: it stays, and is on record as left
		case !mayWrite(doc.Path):
			// Its own, and not what this step is about: it stays as it is.
			t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID,
				Refused: "this topic does not end in it"})
			continue
		case handedIn[doc.Path]:
			return takenIn{}, fmt.Errorf("%s was answered for twice: give one <<<DOCUMENT>>> block, or its <<<EDIT>>> blocks, or one <<<UNCHANGED>>> line", doc.Path)
		}
		handedIn[doc.Path] = true
		written := p.exists(doc.Path)
		switch {
		case doc.Unchanged && !written:
			leave(doc.Path, "it is not written yet, so it cannot stay as it is: hand it in whole")
		case doc.Unchanged:
			t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID, Unchanged: true})
		case len(doc.Edits) > 0 && !written:
			leave(doc.Path, "it is not written yet, so there is nothing in it to change: hand it in whole")
		case len(doc.Edits) > 0 && replay:
			t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID, Changes: len(doc.Edits), Edits: doc.Edits})
		case len(doc.Edits) > 0:
			text, made, failed := applyEdits(p.read(doc.Path), doc.Edits)
			for _, f := range failed {
				e := f.Edit
				t.left = append(t.left, leftItem{Path: doc.Path, Why: "a change could not be made: " + f.Why, Edit: &e})
			}
			if len(made) > 0 {
				writes = append(writes, write{doc.Path, text})
				t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID, Changes: len(made), Edits: made})
			}
		case strings.TrimSpace(doc.Content) == "":
			leave(doc.Path, "it was handed in empty")
		case len(doc.Content) > maxDocument && written:
			leave(doc.Path, fmt.Sprintf("it was handed in whole, %d bytes long; a document handed in whole is at most %d bytes: hand in the changes to it instead", len(doc.Content), maxDocument))
		case len(doc.Content) > maxDocument:
			leave(doc.Path, fmt.Sprintf("it is %d bytes long; a document handed in whole is at most %d bytes: shorten it", len(doc.Content), maxDocument))
		default:
			writes = append(writes, write{doc.Path, doc.Content})
			t.written = append(t.written, WrittenDocument{Path: doc.Path, Owner: h.role.ID})
		}
	}
	for _, owned := range h.must {
		if !handedIn[owned] {
			t.left = append(t.left, leftItem{Path: owned, Why: h.missing(owned), Missing: true})
		}
	}
	if replay {
		return t, nil
	}
	for _, w := range writes {
		if err := p.writeFile(w.path, w.content); err != nil {
			return takenIn{}, broken{err}
		}
	}
	return t, nil
}

// filesOut says what an answer did to each file it was about, for the
// record of model calls: changed (and how many of its changes could not be
// made), written whole, left as it was, turned away; or left undone (not
// answered for, or answered for in a way that could not be taken).
func (t takenIn) filesOut() []modelcalls.FileOut {
	var out []modelcalls.FileOut
	at := map[string]int{}
	add := func(f modelcalls.FileOut) int {
		if i, ok := at[f.Path]; ok {
			return i
		}
		at[f.Path] = len(out)
		out = append(out, f)
		return len(out) - 1
	}
	for _, w := range t.written {
		f := modelcalls.FileOut{Path: w.Path}
		switch {
		case w.Refused != "":
			f.Did = modelcalls.DidRefused
		case w.Unchanged:
			f.Did = modelcalls.DidUnchanged
		case w.Edits != nil:
			f.Did, f.Changes = modelcalls.DidChanged, w.Changes
		default:
			f.Did = modelcalls.DidWritten
		}
		add(f)
	}
	for _, item := range t.left {
		switch {
		case item.Edit != nil:
			i := add(modelcalls.FileOut{Path: item.Path, Did: modelcalls.DidChanged})
			out[i].NotMade++
		case item.Missing:
			add(modelcalls.FileOut{Path: item.Path, Did: modelcalls.DidMissing})
		default:
			add(modelcalls.FileOut{Path: item.Path, Did: modelcalls.DidLeft})
		}
	}
	return out
}

// staleIn looks at each document a step asked for, as the answer left it,
// for what it should no longer say.
func (p *planner) staleIn(h handing) []leftItem {
	var left []leftItem
	for _, doc := range h.asked {
		if !p.exists(doc) {
			continue
		}
		if why := h.stale(p.read(doc)); why != "" {
			left = append(left, leftItem{Path: doc, Why: why})
		}
	}
	return left
}

// forget takes what an answer of an earlier run left undone as it was worked
// out then: the changes that could not be made are not counted as made.
func (t *takenIn) forget(left []leftItem) {
	t.left = left
	for _, item := range left {
		if item.Edit == nil {
			continue
		}
		for i := range t.written {
			w := &t.written[i]
			if w.Path != item.Path {
				continue
			}
			for j, e := range w.Edits {
				if e == *item.Edit {
					w.Edits = append(w.Edits[:j:j], w.Edits[j+1:]...)
					w.Changes = len(w.Edits)
					break
				}
			}
		}
	}
	kept := t.written[:0]
	for _, w := range t.written {
		if w.Edits != nil && w.Changes == 0 {
			continue // none of its changes was made
		}
		kept = append(kept, w)
	}
	t.written = kept
}

// pathsOf lists the documents of what was left undone, each once, in order.
func pathsOf(left []leftItem) []string {
	var docs []string
	for _, item := range left {
		if !contains(docs, item.Path) {
			docs = append(docs, item.Path)
		}
	}
	return docs
}

// restText tells a role what its answer left undone, to answer for alone.
func restText(left []leftItem) string {
	var b strings.Builder
	b.WriteString(`
You answered this question before. Your answer was read, and what could be done of it is done: the documents above are as they stand now, with it. What follows could not be done. Answer for it alone, in the form above:
`)
	for _, item := range left {
		fmt.Fprintf(&b, "- %s: %s\n", item.Path, item.Why)
		if e := item.Edit; e != nil {
			fmt.Fprintf(&b, "  The change was:\n<<<EDIT %s>>>\n<<<FIND>>>\n%s\n<<<REPLACE>>>\n%s\n<<<END>>>\n", item.Path, e.Find, e.Replace)
		}
	}
	b.WriteString(`
A change that could not be made: find its passage again in the document as it stands now, and make the change; or leave it out, when the document already says what it should. Answer for each document named here, with its changes or with the line that leaves it as it is, and for no other.
`)
	return b.String()
}

// joinRest puts together what became of a role's documents at the first
// answer of a step and at the answer that was asked for what it left undone;
// left is what that answer still could not do.
func joinRest(owner string, first, second []WrittenDocument, left []leftItem) []WrittenDocument {
	out := append([]WrittenDocument(nil), first...)
	at := func(path string) int {
		for i := range out {
			if out[i].Path == path && out[i].Refused == "" {
				return i
			}
		}
		return -1
	}
	for _, w := range second {
		i := at(w.Path)
		switch {
		case w.Refused != "" || i < 0:
			out = append(out, w)
		case w.Unchanged:
			// What the first answer made stays made.
		case w.Edits == nil:
			out[i] = w // written whole
		default:
			out[i].Unchanged = false
			out[i].Changes += w.Changes
			out[i].Edits = append(out[i].Edits, w.Edits...)
		}
	}
	for _, item := range left {
		i := at(item.Path)
		if i < 0 {
			// Nothing of it was made: it stands as it was.
			out = append(out, WrittenDocument{Path: item.Path, Owner: owner, Unchanged: true})
			i = len(out) - 1
		}
		out[i].NotMade = append(out[i].NotMade, item.Why)
	}
	return out
}
