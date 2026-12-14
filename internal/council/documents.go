package council

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/gamedata"
)

// seat is one role's turn at the documents of a topic: what it is asked for,
// the rules that hold for those files, and what came of it.
type seat struct {
	role *Role
	// asked are the documents of the topic the role owns and the council can
	// write.
	asked []string
	book  rulebook
	// written is what became of each document.
	written []WrittenDocument
	// check is what reading them against the rules came to; nil when nothing
	// was read.
	check *RuleCheck
	// keys are the text keys the tables written before this role's turn
	// hold and the text tables lack, and tables those tables: the text the
	// role writes is for them.
	keys   []gamedata.Finding
	tables []string
}

// writeDown has the owners write the documents a topic ends in, by the
// project's rules for those files. What a role wrote is read against the
// rules, and the role puts right what was found, once. Only this function
// writes the documents, and only to the paths the role owns.
func (p *planner) writeDown(ctx context.Context, plan *Plan, r *TopicRecord) error {
	if err := p.point(ctx, plan, r.step("documents"), "", ""); err != nil {
		return err
	}
	// What each role is asked for: its documents of the topic, without the
	// ones that are too long for the council to write.
	var seats []*seat
	for i := range p.roster.Roles {
		role := &p.roster.Roles[i]
		at := &seat{role: role}
		for _, doc := range r.Topic.Writes {
			if !role.OwnsDocument(doc) {
				continue
			}
			if reason := p.tooLong(doc); reason != "" {
				at.written = append(at.written, WrittenDocument{Path: doc, Owner: role.ID, Refused: reason})
				continue
			}
			at.asked = append(at.asked, doc)
		}
		if len(at.asked)+len(at.written) == 0 {
			continue
		}
		at.book = p.rulesFor(at.asked)
		seats = append(seats, at)
	}

	r.Rules, r.RulesLeft = nil, nil
	for _, at := range seats {
		for _, rule := range at.book.shown {
			if !contains(r.Rules, rule.File) {
				r.Rules = append(r.Rules, rule.File)
			}
		}
		for _, rule := range at.book.left {
			if !contains(r.RulesLeft, rule.File) {
				r.RulesLeft = append(r.RulesLeft, rule.File)
			}
		}
	}
	sort.Strings(r.Rules)
	sort.Strings(r.RulesLeft)

	if len(r.Rules) == 0 {
		p.session.say("  documents: %s", strings.Join(r.Topic.Writes, ", "))
	} else {
		p.session.say("  documents: %s, by %d rule(s) of the project", strings.Join(r.Topic.Writes, ", "), len(r.Rules))
	}
	if len(r.RulesLeft) > 0 {
		p.session.say("  not passed on, the rules together being longer than one question carries: %s", strings.Join(r.RulesLeft, ", "))
	}

	// The tables of the game data are written before the text of the keys
	// they hold: the role that writes the text is told which keys those are.
	var err error
	var done []*seat
	for i, wave := range p.waves(seats) {
		if i > 0 {
			var written []WrittenDocument
			for _, at := range done {
				written = append(written, at.written...)
			}
			if err = p.keysFor(wave, p.writtenData(written)); err != nil {
				break
			}
		}
		err = p.session.each(len(wave), func(i int) error {
			return p.write(ctx, plan, r, wave[i])
		})
		done = append(done, wave...)
		if err != nil {
			break
		}
	}

	// What was written is on record, also when a role's turn failed.
	r.Documents, r.RuleChecks, r.DataCheck = nil, nil, nil
	for _, at := range seats {
		r.Documents = append(r.Documents, at.written...)
		if at.check != nil {
			r.RuleChecks = append(r.RuleChecks, *at.check)
		}
	}
	if err != nil {
		return err
	}
	return p.checkData(ctx, plan, r)
}

// write is one role's turn at the documents of a topic: it writes them, they
// are read against the rules, it puts right what was found, and the reader
// says which of the findings still stand.
func (p *planner) write(ctx context.Context, plan *Plan, r *TopicRecord, at *seat) error {
	role := at.role
	if len(at.asked) == 0 {
		return nil
	}
	// What the role wrote is told once its turn is over, with what the
	// check of the rules came to.
	defer func() {
		p.tell(Entry{Step: r.step("documents " + role.ID), Topic: r.Topic.ID, Kind: EntryDocuments, Role: role.ID,
			Data: DocumentsEntry{Documents: at.written, Check: at.check}})
	}()
	written, err := p.handIn(ctx, handing{step: r.step("documents " + role.ID), role: role, asked: at.asked, must: at.asked,
		prompt: func(docs []string) string {
			these := *at
			these.asked = docs
			return p.documentsPrompt(role, plan, r, &these)
		},
		missing: func(string) string {
			return "it was not handed in; this topic ends in it, and it is yours"
		}})
	if err != nil {
		return err
	}
	at.written = append(at.written, written...)
	// A table a schema defines, written with it though the topic did not name
	// it, is the role's to answer for from here on, like the others.
	for _, doc := range writtenBy(written) {
		if !contains(at.asked, doc) {
			at.asked = append(at.asked, doc)
		}
	}

	// Only what this meeting wrote is read against the rules: a document its
	// owner left as it was is not this meeting's.
	read := writtenBy(written)
	if len(at.book.shown) == 0 || len(read) == 0 {
		return nil
	}
	at.check = &RuleCheck{Owner: role.ID}
	found, err := p.checkRules(ctx, r.step("rules check "+role.ID), role, plan, read, at.book)
	if err != nil {
		return err
	}
	at.check.Found = found
	if len(found) == 0 {
		at.check.Settled = true
		return nil
	}

	p.session.say("  %s: %d point(s) at odds with the rules; %s puts them right", role.ID, len(found), role.ID)
	revised, err := p.handIn(ctx, handing{step: r.step("documents revised " + role.ID), role: role, asked: at.asked, must: documentsOf(found),
		prompt: func(docs []string) string {
			return p.revisionPrompt(role, plan, r, docs, at.book, findingsAbout(found, docs))
		},
		missing: answerForFinding})
	if err != nil {
		return err
	}
	changed := slices.ContainsFunc(revised, func(doc WrittenDocument) bool { return doc.Refused == "" && !doc.Unchanged })
	at.written = addWritten(at.written, revised)
	if !changed {
		// The owner left every document as it was: what was found stands.
		at.check.Open, at.check.Settled = found, true
		return nil
	}
	open, err := p.recheckRules(ctx, r.step("rules recheck "+role.ID), role, plan, writtenBy(at.written), at.book, found)
	if err != nil {
		return err
	}
	at.check.Open, at.check.Settled = open, true
	if len(open) > 0 {
		p.session.say("  %s: %d point(s) still at odds with the rules", role.ID, len(open))
	}
	return nil
}

// answerForFinding says why a document a finding names has to be answered
// for.
func answerForFinding(doc string) string {
	return fmt.Sprintf("it was not answered for, and a finding names it: answer with its changes, or leave it as it is with <<<UNCHANGED %s>>>", doc)
}

// findingsAbout are the findings about these documents.
func findingsAbout(findings []RuleFinding, docs []string) []RuleFinding {
	var about []RuleFinding
	for _, f := range findings {
		if contains(docs, f.Document) {
			about = append(about, f)
		}
	}
	return about
}

// writtenBy lists the documents a meeting wrote: not the ones left as they
// were, and not the ones that were turned away.
func writtenBy(written []WrittenDocument) []string {
	var docs []string
	for _, doc := range written {
		if doc.Refused == "" && !doc.Unchanged && !contains(docs, doc.Path) {
			docs = append(docs, doc.Path)
		}
	}
	return docs
}
