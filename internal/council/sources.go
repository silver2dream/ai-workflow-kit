package council

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Where a plan comes from (design.md §9.4, "設計（4.3）").
//
// A table of models adds things: a feature nobody asked for, something "the
// owner wants" that the owner never said. So every decision and every ticket
// names its sources: a line of the brief (B3), what the owner answered before
// the meeting (Q2) or said while it went on (W1), a decision (D7), an
// assumption (A3), a document of the project. Whether each is there is
// checked here, with no model. Whether they carry what rests on them is read
// once, by a reader who takes no side, when the work list is laid out. What
// names none, names what is not there, or is not carried by what it names is
// marked for the owner where the plan is approved.
//
// It marks, and stops nothing: no meeting fails over a source, no answer is
// asked for again because of one, and no approval waits on one.

// The kinds of a source.
const (
	SourceBrief      = "brief"
	SourceAnswer     = "answer"
	SourceWord       = "word"
	SourceDecision   = "decision"
	SourceAssumption = "assumption"
	SourceDocument   = "document"
	SourceUnknown    = "unknown"
)

// Source is one thing a decision or a ticket names as where it comes from,
// and whether it is there.
type Source struct {
	// Name is the source as it is named: B3, Q2, W1, D7, A3, or a path.
	Name string `json:"name"`
	Kind string `json:"kind"`
	// There says the thing it names exists: the brief has the line, the
	// owner answered the question, the decision is on record, the file is
	// there.
	There bool `json:"there"`
	// ReplacedBy and Withdrawn say what became of a decision of this plan
	// that no longer stands: the decision that took its place, or why it was
	// taken back.
	ReplacedBy string `json:"replaced_by,omitempty"`
	Withdrawn  string `json:"withdrawn,omitempty"`
	// Open says an assumption still waits for the owner's answer.
	Open bool `json:"open,omitempty"`
	// Says is what the source says, for a person to read: the line, the
	// answer, the decision.
	Says string `json:"says,omitempty"`
}

// stands reports whether a source can carry anything: it is there, and it
// was not replaced or taken back.
func (s Source) stands() bool { return s.There && s.ReplacedBy == "" && s.Withdrawn == "" }

// What a decision or a ticket rests on, as the owner is shown it.
const (
	// GroundedOK: it names sources, each is there, and the reader found
	// nothing (or did not read it: see Grounded.Unread).
	GroundedOK = "ok"
	// GroundedNone: it names no source. It is the table's own.
	GroundedNone = "none"
	// GroundedMissing: it names a source that is not there, or a decision
	// that no longer stands.
	GroundedMissing = "missing"
	// GroundedAssumed: all it names are assumptions the owner has not
	// answered.
	GroundedAssumed = "assumed"
	// GroundedUnsupported: the reader found that what it names does not
	// carry it.
	GroundedUnsupported = "unsupported"
)

// Why the reader's word on an item is not there.
const (
	// UnreadReader: the reader read nothing (Grounding.Note says why).
	UnreadReader = "reader"
	// UnreadChanged: the item was changed after the reader read it.
	UnreadChanged = "changed"
	// UnreadDocument: it names a document the reader was not shown: one too
	// long to show whole, one more than a question carries, or one the item
	// was made to name after the reader read.
	UnreadDocument = "document"
)

// Grounded is a decision or a ticket with where it comes from.
type Grounded struct {
	// Item is the decision's name (D7) or the ticket's key.
	Item    string   `json:"item"`
	Title   string   `json:"title"`
	Sources []Source `json:"sources"`
	// State is one of the Grounded constants.
	State string `json:"state"`
	// Point is what the reader said the sources do not carry, when State is
	// GroundedUnsupported.
	Point string `json:"point,omitempty"`
	// Unread says why the reader's word is not there for an item whose
	// sources are all there: one of the Unread constants; empty when the
	// reader read it as it stands.
	Unread string `json:"unread,omitempty"`
}

// Marked reports whether the item is one to show the owner.
func (g Grounded) Marked() bool { return g.State != GroundedOK }

// Names lists the sources the item names, as they are named.
func (g Grounded) Names() []string {
	names := make([]string, len(g.Sources))
	for i, source := range g.Sources {
		names[i] = source.Name
	}
	return names
}

// Why says, in a line, why the item is one to show the owner; empty when it
// is not.
func (g Grounded) Why() string {
	switch g.State {
	case GroundedNone:
		return "names no source: it is the table's own"
	case GroundedAssumed:
		return "rests only on what is assumed until the owner answers (" + strings.Join(g.Names(), ", ") + ")"
	case GroundedUnsupported:
		return "is not carried by what it names (" + strings.Join(g.Names(), ", ") + "): " + g.Point
	case GroundedMissing:
		var gone []string
		for _, source := range g.Sources {
			switch {
			case !source.There:
				gone = append(gone, source.Name+" is not there")
			case source.ReplacedBy != "":
				gone = append(gone, source.Name+" was replaced by "+source.ReplacedBy)
			case source.Withdrawn != "":
				gone = append(gone, source.Name+" was withdrawn")
			}
		}
		return "names what it cannot rest on: " + strings.Join(gone, "; ")
	}
	return ""
}

// Grounding is where the decisions that stand and the tickets of a plan come
// from.
type Grounding struct {
	Decisions []Grounded `json:"decisions"`
	Tickets   []Grounded `json:"tickets"`
	// Read says the reader read the sources; Note says why it did not.
	Read bool   `json:"read"`
	Note string `json:"note,omitempty"`
}

// Marked returns the decisions and the tickets to show the owner: the ones
// that are not carried by sources that are there.
func (g *Grounding) Marked() (decisions, tickets []Grounded) {
	if g == nil {
		return nil, nil
	}
	for _, item := range g.Decisions {
		if item.Marked() {
			decisions = append(decisions, item)
		}
	}
	for _, item := range g.Tickets {
		if item.Marked() {
			tickets = append(tickets, item)
		}
	}
	return decisions, tickets
}

// Unread names the items the reader's word is not there for, for one reason
// (an Unread constant): the decisions, then the tickets.
func (g *Grounding) Unread(why string) []string {
	if g == nil {
		return nil
	}
	var out []string
	for _, item := range append(append([]Grounded{}, g.Decisions...), g.Tickets...) {
		if item.Unread == why {
			out = append(out, item.Item)
		}
	}
	return out
}

// SourceReading is what the reader made of one item: the sum of what it was
// shown of it, and what it found; an empty point is no finding.
type SourceReading struct {
	Sum   string `json:"sum"`
	Point string `json:"point,omitempty"`
}

// SourceCheck is what reading the sources of a plan came to. A plan held
// before sources were asked for has none.
type SourceCheck struct {
	// Read says the reader read them; Note says why it did not.
	Read bool   `json:"read"`
	Note string `json:"note,omitempty"`
	// Decisions and Tickets are the items the reader read, by name and key.
	Decisions map[string]SourceReading `json:"decisions,omitempty"`
	Tickets   map[string]SourceReading `json:"tickets,omitempty"`
	// Documents are the documents the reader was shown, each with the sum of
	// what it said then: an item that names one that says something else now
	// was not read as it stands.
	Documents map[string]string `json:"documents,omitempty"`
}

var (
	sourceName = regexp.MustCompile(`^([BQWDA])\s*#?\s*([1-9][0-9]*)$`)
	briefWord  = regexp.MustCompile(`(?i)^(?:the\s+)?brief\s*,?\s*(?:line\s*)?#?\s*([1-9][0-9]*)$`)
)

// cleanSources tidies what a role wrote as sources: each trimmed and out of
// its quotes, a name written loosely ("d7", "B 3", "brief line 3") written
// as the name it is, nothing twice, the order kept. What is no name stays as
// it was written: it is checked as a document, and shown as not there.
func cleanSources(sources []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, source := range sources {
		source = strings.TrimSpace(strings.Trim(strings.TrimSpace(source), "`\"'"))
		if match := sourceName.FindStringSubmatch(strings.ToUpper(source)); match != nil {
			source = match[1] + match[2]
		} else if match := briefWord.FindStringSubmatch(source); match != nil {
			source = "B" + match[1]
		} else {
			source = strings.TrimPrefix(strings.ReplaceAll(source, `\`, "/"), "./")
		}
		if source == "" || seen[source] {
			continue
		}
		seen[source] = true
		out = append(out, source)
	}
	return out
}

// BriefLines returns the lines of a brief that say something, in order: B1
// names the first.
func BriefLines(brief string) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(brief, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// recorded is a decision as the decision log holds it.
type recorded struct {
	title, decision string
}

var (
	loggedDecision   = regexp.MustCompile(`(?m)^- \*\*(D[0-9]+)(?: (.*?))?\*\*: (.*)$`)
	loggedAssumption = regexp.MustCompile(`(?m)^- \*\*(A[0-9]+)\*\* (.*)$`)
)

// loggedDecisions reads the decisions of a decision log, by name.
func loggedDecisions(log string) map[string]recorded {
	out := map[string]recorded{}
	for _, match := range loggedDecision.FindAllStringSubmatch(strings.ReplaceAll(log, "\r\n", "\n"), -1) {
		out[match[1]] = recorded{title: strings.TrimSpace(match[2]), decision: strings.TrimSpace(match[3])}
	}
	return out
}

// loggedAssumptions reads the assumptions of a decision log, by name: what
// each asks, or what it assumes where it asks nothing.
func loggedAssumptions(log string) map[string]string {
	out := map[string]string{}
	for _, match := range loggedAssumption.FindAllStringSubmatch(strings.ReplaceAll(log, "\r\n", "\n"), -1) {
		out[match[1]] = strings.TrimSpace(match[2])
	}
	return out
}

// grounds is what a source can name: everything the owner said, and
// everything that is decided.
type grounds struct {
	brief   []string
	answers []OwnerAnswer
	words   []OwnerWord
	// decisions are those of this plan, each with what became of it; logged
	// are the ones on record, of this plan and of earlier ones.
	decisions   []DecisionState
	logged      map[string]recorded
	assumptions []AssumptionState
	// assumed are the assumptions on record, of this plan and of earlier
	// ones: one of an earlier plan is an assumption still, for all this plan
	// knows.
	assumed map[string]string
	// read returns a document of the project as it stands; empty when it is
	// not there.
	read func(doc string) string
}

// document is a document of the project as it stands; empty when there is
// none, and when it is empty.
func (g grounds) document(doc string) string {
	if g.read == nil {
		return ""
	}
	return g.read(doc)
}

// readOnce reads each document once: what is grounded is grounded on the
// documents as they were at one moment.
func readOnce(read func(doc string) string) func(doc string) string {
	seen := map[string]string{}
	return func(doc string) string {
		content, ok := seen[doc]
		if !ok {
			content = read(doc)
			seen[doc] = content
		}
		return content
	}
}

// resolve says what a source names, and whether it is there.
func (g grounds) resolve(name string) Source {
	source := Source{Name: name, Kind: SourceUnknown}
	match := sourceName.FindStringSubmatch(name)
	if match == nil {
		if checkReadPath(name) == nil {
			source.Kind = SourceDocument
			source.There = strings.TrimSpace(g.document(name)) != ""
		}
		return source
	}
	n, _ := strconv.Atoi(match[2])
	switch match[1] {
	case "B":
		source.Kind = SourceBrief
		if n <= len(g.brief) {
			source.There, source.Says = true, g.brief[n-1]
		}
	case "Q":
		source.Kind = SourceAnswer
		if n <= len(g.answers) && strings.TrimSpace(g.answers[n-1].Answer) != "" {
			source.There, source.Says = true, oneLine(g.answers[n-1].Question)+" → "+oneLine(g.answers[n-1].Answer)
		}
	case "W":
		source.Kind = SourceWord
		for _, word := range g.words {
			if word.ID == name {
				source.There, source.Says = true, oneLine(word.Text)
			}
		}
	case "D":
		source.Kind = SourceDecision
		for _, decision := range g.decisions {
			if decision.ID == name {
				source.There, source.ReplacedBy, source.Withdrawn = true, decision.ReplacedBy, decision.Withdrawn
				source.Says = oneLine(firstNonEmpty(decision.Title, decision.Decision.Decision))
				return source
			}
		}
		if logged, ok := g.logged[name]; ok {
			source.There, source.Says = true, oneLine(firstNonEmpty(logged.title, logged.decision))
		}
	case "A":
		source.Kind = SourceAssumption
		for _, assumption := range g.assumptions {
			if assumption.ID == name {
				source.There, source.Open = true, strings.TrimSpace(assumption.Answer) == ""
				source.Says = oneLine(firstNonEmpty(assumption.Assumption.Assumption, assumption.Question))
				return source
			}
		}
		if says, ok := g.assumed[name]; ok {
			source.There, source.Open, source.Says = true, true, oneLine(says)
		}
	}
	return source
}

// of says where one item comes from: its sources, each resolved, and what
// that makes of it before the reader's word.
func (g grounds) of(item, title string, sources []string) Grounded {
	grounded := Grounded{Item: item, Title: oneLine(title), Sources: []Source{}, State: GroundedOK}
	assumed := 0
	for _, name := range cleanSources(sources) {
		source := g.resolve(name)
		grounded.Sources = append(grounded.Sources, source)
		if !source.stands() {
			grounded.State = GroundedMissing
		}
		// Only an assumption is open: one the owner has not answered.
		if source.Open {
			assumed++
		}
	}
	switch {
	case len(grounded.Sources) == 0:
		grounded.State = GroundedNone
	case assumed == len(grounded.Sources):
		// An open assumption is there and stands: nothing else is wrong.
		grounded.State = GroundedAssumed
	}
	return grounded
}

// readable reports whether the reader is asked about an item: its sources
// are all there, and each document among them is one of shown, the documents
// the reader is shown.
func (g Grounded) readable(shown map[string]string) bool {
	if g.State != GroundedOK && g.State != GroundedAssumed {
		return false
	}
	for _, source := range g.Sources {
		if _, ok := shown[source.Name]; source.Kind == SourceDocument && !ok {
			return false
		}
	}
	return true
}

// documentsToShow picks the documents the reader is shown, in the order the
// items name them, each with the sum of what it says. A document is shown
// whole or not at all: of a part, the reader would find that it does not ask
// for what the rest of it asks for. So one longer than the council writes a
// document is not shown, and an item is taken with every document it names,
// or with none: when they no longer fit in one question, the item is left
// unread and the room is kept for the items after it.
func (g grounds) documentsToShow(items []Grounded) (order []string, shown map[string]string) {
	shown = map[string]string{}
	room := maxReading
	for _, item := range items {
		// What rests on assumptions alone is read too, and names no document.
		if item.State != GroundedOK {
			continue
		}
		var more []string
		size := 0
		for _, source := range item.Sources {
			if _, ok := shown[source.Name]; source.Kind != SourceDocument || ok {
				continue
			}
			content := g.document(source.Name)
			if len(content) > maxDocument {
				size = room + 1
				break
			}
			more = append(more, source.Name)
			size += len(content)
		}
		if size > room {
			continue
		}
		room -= size
		for _, doc := range more {
			order = append(order, doc)
			shown[doc] = sumOf(g.document(doc))
		}
	}
	return order, shown
}

// documentsChanged reports whether a document an item names says something
// else than it did when the reader was shown it.
func (g grounds) documentsChanged(item Grounded, shown map[string]string) bool {
	for _, source := range item.Sources {
		if source.Kind == SourceDocument && sumOf(g.document(source.Name)) != shown[source.Name] {
			return true
		}
	}
	return false
}

// sumOf is the sum of what the reader is shown of an item: a change to it
// after the reader read is seen by its sum.
func sumOf(shown string) string {
	sum := sha256.Sum256([]byte(shown))
	return hex.EncodeToString(sum[:8])
}

// decisionShown is a decision as the reader is shown it.
func decisionShown(decision Decision) string {
	return fmt.Sprintf("%s. %s: %s\n    Sources: %s\n", decision.ID, oneLine(decision.Title), oneLine(decision.Decision), sourcesShown(decision.Sources))
}

// ticketShown is a ticket as the reader is shown it.
func ticketShown(ticket Ticket) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n    %s\n", ticket.Key, oneLine(ticket.Title), oneLine(ticket.Summary))
	for _, entry := range nonEmpty(ticket.Scope) {
		fmt.Fprintf(&b, "    Scope: %s\n", oneLine(entry))
	}
	for _, criterion := range nonEmpty(ticket.Acceptance) {
		fmt.Fprintf(&b, "    Accepted when: %s\n", oneLine(criterion))
	}
	fmt.Fprintf(&b, "    Sources: %s\n", sourcesShown(ticket.Sources))
	return b.String()
}

func sourcesShown(sources []string) string {
	if clean := cleanSources(sources); len(clean) > 0 {
		return strings.Join(clean, ", ")
	}
	return "(none)"
}

// withReader puts the reader's word on an item whose sources are all there.
func (g grounds) withReader(grounded Grounded, shown string, check *SourceCheck, readings map[string]SourceReading) Grounded {
	if grounded.State != GroundedOK && grounded.State != GroundedAssumed {
		return grounded
	}
	reading, read := readings[grounded.Item]
	switch {
	case check == nil || !check.Read:
		grounded.Unread = UnreadReader
	case !grounded.readable(check.Documents):
		grounded.Unread = UnreadDocument
	case !read || reading.Sum != sumOf(shown) || g.documentsChanged(grounded, check.Documents):
		grounded.Unread = UnreadChanged
	case strings.TrimSpace(reading.Point) != "":
		grounded.State, grounded.Point = GroundedUnsupported, oneLine(reading.Point)
	}
	return grounded
}

// ground says where the decisions that stand and the tickets come from.
func (g grounds) ground(tickets []Ticket, check *SourceCheck) *Grounding {
	out := &Grounding{Decisions: []Grounded{}, Tickets: []Grounded{}}
	if check != nil {
		out.Read, out.Note = check.Read, check.Note
	}
	for _, decision := range g.decisions {
		if decision.ReplacedBy != "" || decision.Withdrawn != "" {
			continue
		}
		grounded := g.of(decision.ID, firstNonEmpty(decision.Title, decision.Decision.Decision), decision.Sources)
		var readings map[string]SourceReading
		if check != nil {
			readings = check.Decisions
		}
		out.Decisions = append(out.Decisions, g.withReader(grounded, decisionShown(decision.Decision), check, readings))
	}
	for _, ticket := range tickets {
		grounded := g.of(ticket.Key, ticket.Title, ticket.Sources)
		var readings map[string]SourceReading
		if check != nil {
			readings = check.Tickets
		}
		out.Tickets = append(out.Tickets, g.withReader(grounded, ticketShown(ticket), check, readings))
	}
	return out
}

// groundsOf gathers what a plan's sources can name, as the meeting holds it.
func (p *planner) groundsOf(plan *Plan) grounds {
	log := p.read(DecisionsPath)
	g := grounds{brief: BriefLines(plan.Brief), answers: plan.Answers, words: plan.Words,
		logged: loggedDecisions(log), assumed: loggedAssumptions(log), read: readOnce(p.read)}
	for _, topic := range plan.Topics {
		for _, decision := range topic.Decisions {
			g.decisions = append(g.decisions, p.decisionState(plan, decision, topic.Topic.ID))
		}
		for _, assumption := range topic.Assumptions {
			answer, _ := plan.answered(assumption.ID)
			g.assumptions = append(g.assumptions, AssumptionState{Assumption: assumption, Topic: topic.Topic.ID, Answer: answer})
		}
	}
	for _, review := range plan.Revisions {
		for _, decision := range review.Decisions {
			g.decisions = append(g.decisions, p.decisionState(plan, decision, ""))
		}
	}
	return g
}

// grounding says where a plan's decisions and tickets come from, as the
// meeting holds them.
func (p *planner) grounding(plan *Plan) *Grounding {
	return p.groundsOf(plan).ground(plan.Tickets, plan.Sources)
}

// GroundingOf says where the decisions and the tickets of a plan come from,
// as they stand on disk: the record of its meeting, and its work list as the
// owner may have changed it. It returns nil for a plan held before sources
// were asked for, and for one whose meeting left no record.
func GroundingOf(root, id string) (*Grounding, error) {
	record, err := ReadRecord(root, id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if record.Sources == nil {
		return nil, nil
	}
	read := readOnce(func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return ""
		}
		return string(data)
	})
	g := grounds{brief: BriefLines(read(PlansDir + "/" + id + "/brief.md")), answers: record.Answers, words: record.Words,
		decisions: record.Decisions, assumptions: record.Assumptions, logged: loggedDecisions(read(DecisionsPath)), assumed: loggedAssumptions(read(DecisionsPath)),
		read: read}
	tickets := record.Tickets
	if list, err := LoadWorkList(root, id); err == nil {
		tickets = list.Tickets
	}
	return g.ground(tickets, record.Sources), nil
}

// sourcesKey tells a role what a source can be, by name: the brief a line at
// a time, what the owner answered and said, and how what is decided is named.
func (p *planner) sourcesKey(plan *Plan) string {
	var b strings.Builder
	b.WriteString("- a line of the brief:\n")
	for i, line := range BriefLines(plan.Brief) {
		fmt.Fprintf(&b, "    B%d  %s\n", i+1, line)
	}
	answered := false
	for i, answer := range plan.Answers {
		if strings.TrimSpace(answer.Answer) == "" {
			continue
		}
		if !answered {
			b.WriteString("- what the owner answered before the meeting:\n")
			answered = true
		}
		fmt.Fprintf(&b, "    Q%d  %s The owner: %s\n", i+1, oneLine(answer.Question), oneLine(answer.Answer))
	}
	if len(plan.Words) > 0 {
		b.WriteString("- what the owner said while the meeting went on, by its name above: " + wordIDs(plan.Words) + "\n")
	}
	b.WriteString("- a decision, of this meeting or on record from an earlier plan, by its name: D7\n")
	b.WriteString("- an assumption of this meeting, by its name: A2\n")
	b.WriteString("- a document of the project, by its path\n")
	return b.String()
}

// sourcesOfDecisions tells the deciding role to say where each decision
// comes from.
func (p *planner) sourcesOfDecisions(plan *Plan) string {
	return "\nWhere each decision comes from. Give every decision its sources: what it rests on, by these names.\n" + p.sourcesKey(plan) +
		"Name what the decision really rests on, and only what is there. A decision that is the table's own, which nothing the owner said and nothing decided before asks for, names nothing: its sources are an empty list. That is no fault: the owner is shown which decisions rest on what they said and which are the table's own, and a source that does not carry its decision is found when the sources are read.\n"
}

// sourcesOfTickets tells the planning role to say where each ticket comes
// from.
func (p *planner) sourcesOfTickets(plan *Plan) string {
	return "\nWhere each ticket comes from. Give every ticket its sources: the decisions it carries out, and what else it rests on, by these names.\n" + p.sourcesKey(plan) +
		"Name what the ticket really rests on, and only what is there. A ticket for work nothing decided and nothing the owner said asks for names nothing: its sources are an empty list. That is no fault: the owner is shown which tickets are the table's own before approving the list.\n"
}

// sourceReaderFrame opens the question to the reader of the sources. Like the
// reader of the rules it is played with the roster's model and has no stance.
const sourceReaderFrame = "You check where the decisions and the tickets of a plan come from. You have no opinion on whether the plan is good: a table of roles argued that out and decided. You say where a decision or a ticket does, or asks for, something that what it names as its sources does not ask for, and nothing else."

// sourcesStep names the reading of the sources in what the meeting
// remembers: the list is read again when the owner's word laid it out again.
func sourcesStep(plan *Plan) string {
	var words []OwnerWord
	for _, review := range plan.Revisions {
		words = append(words, review.Words...)
	}
	if len(words) == 0 {
		return "sources read"
	}
	return "sources read after the owner " + wordIDs(words)
}

// sourceReadPrompt asks the reader which of the items its sources do not
// carry. decisions and tickets are the ones it is asked about.
func (p *planner) sourceReadPrompt(plan *Plan, g grounds, decisions []Decision, tickets []Ticket, docs []string) string {
	var b strings.Builder
	b.WriteString(sourceReaderFrame + "\n\n")
	if p.roster.Language != "" {
		b.WriteString(p.languageLine())
	} else {
		b.WriteString("Write in the language the brief is written in. JSON keys, names and keys stay as they are.")
	}
	b.WriteString("\n\nThe brief of the plan, a line at a time:\n")
	for i, line := range g.brief {
		fmt.Fprintf(&b, "B%d  %s\n", i+1, line)
	}
	answered := false
	for i, answer := range g.answers {
		if strings.TrimSpace(answer.Answer) == "" {
			continue
		}
		if !answered {
			b.WriteString("\nWhat the owner of the project answered before the meeting:\n")
			answered = true
		}
		fmt.Fprintf(&b, "Q%d  %s The owner: %s\n", i+1, oneLine(answer.Question), oneLine(answer.Answer))
	}
	if len(g.words) > 0 {
		b.WriteString("\nWhat the owner said while the meeting went on:\n" + wordsText(g.words))
	}

	standing, _ := plan.standing(len(plan.Topics))
	b.WriteString("\nThe decisions of the meeting that stand, each with what it names as its sources:\n")
	named := map[string]bool{}
	for _, decision := range standing {
		b.WriteString(decisionShown(decision))
		named[decision.ID] = true
	}
	for _, assumption := range g.assumptions {
		named[assumption.ID] = true
	}
	// What an earlier plan decided or assumed is shown where an item to read
	// names it: the reader reads what a source says, not its name. The items
	// to read name only what stands, so what is on record and is not this
	// meeting's is an earlier plan's.
	var earlier, assumed []string
	note := func(sources []string) {
		for _, name := range cleanSources(sources) {
			if named[name] {
				continue
			}
			named[name] = true
			if logged, ok := g.logged[name]; ok {
				earlier = append(earlier, fmt.Sprintf("%s. %s: %s\n", name, oneLine(logged.title), oneLine(logged.decision)))
			} else if says, ok := g.assumed[name]; ok {
				assumed = append(assumed, fmt.Sprintf("%s. %s\n", name, oneLine(says)))
			}
		}
	}
	for _, decision := range decisions {
		note(decision.Sources)
	}
	for _, ticket := range tickets {
		note(ticket.Sources)
	}
	if len(earlier) > 0 {
		b.WriteString("\nDecisions of earlier plans that are named as sources:\n" + strings.Join(earlier, ""))
	}
	// The assumptions of the meeting: what is assumed still, and what the
	// owner answered since, which is the owner's word.
	if len(g.assumptions) > 0 {
		b.WriteString("\nWhat the meeting assumed where only the owner of the project could say:\n")
		for _, assumption := range g.assumptions {
			says := oneLine(firstNonEmpty(assumption.Assumption.Assumption, assumption.Question))
			if answer := strings.TrimSpace(assumption.Answer); answer != "" {
				fmt.Fprintf(&b, "%s. %s The owner answered since: %s\n", assumption.ID, says, oneLine(answer))
			} else {
				fmt.Fprintf(&b, "%s. %s (assumed until the owner says otherwise)\n", assumption.ID, says)
			}
		}
	}
	if len(assumed) > 0 {
		b.WriteString("\nAssumptions of earlier plans that are named as sources:\n" + strings.Join(assumed, ""))
	}
	if len(plan.Tickets) > 0 {
		b.WriteString("\nThe tickets of the work list, each with what it names as its sources:\n")
		for _, ticket := range plan.Tickets {
			b.WriteString(ticketShown(ticket))
		}
	}
	if len(docs) > 0 {
		b.WriteString("\nThe documents of the project that are named as sources, whole and as they stand:\n")
		for _, doc := range docs {
			fmt.Fprintf(&b, "===== %s\n%s\n", doc, strings.TrimRight(g.document(doc), "\n"))
		}
	}

	var decisionIDs, ticketKeys []string
	for _, decision := range decisions {
		decisionIDs = append(decisionIDs, decision.ID)
	}
	for _, ticket := range tickets {
		ticketKeys = append(ticketKeys, ticket.Key)
	}
	b.WriteString("\nYour task: of the items named here, say which are not carried by what they name as their sources.\n")
	if len(decisionIDs) > 0 {
		b.WriteString("- decisions: " + strings.Join(decisionIDs, ", ") + "\n")
	}
	if len(ticketKeys) > 0 {
		b.WriteString("- tickets: " + strings.Join(ticketKeys, ", ") + "\n")
	}
	b.WriteString(`The others are not yours to read: they name no source, or one that is not shown to you.

Read what a source says, not its name. Sources carry an item when they ask for what it does, or when it is a way of doing what they ask: a choice of how something is built is carried by the line that asks for the thing, and a ticket is carried by the decision it carries out. An assumption carries what it assumes, and a document what it sets out. Sources do not carry an item when it does, or requires, something none of them asks for: a feature nobody asked for, a rule of the product nobody stated, a number or a limit that comes from nowhere, something said to be the owner's wish that the owner did not say.

Do not look for points: most items are carried, and when all are, both lists are empty.

` + jsonOnly + `
{"decisions": [{"id": "D7", "point": "what it does or asks for that its sources do not ask for"}],
 "tickets": [{"key": "t3", "point": "what it does or asks for that its sources do not ask for"}]}
`)
	return b.String()
}

// readSources has the reader read whether the sources carry what rests on
// them, once the work list is laid out, and keeps what it found with the
// plan. It fails no meeting: a reader that could not be asked, or whose
// answer could not be used, leaves the sources unread, and says why. Only a
// meeting that was stopped is stopped here too.
func (p *planner) readSources(ctx context.Context, plan *Plan) error {
	g := p.groundsOf(plan)
	before := g.ground(plan.Tickets, nil)
	named := 0
	for _, item := range append(append([]Grounded{}, before.Decisions...), before.Tickets...) {
		named += len(item.Sources)
	}
	if named == 0 {
		// Not one decision or ticket names a source: the plan was held
		// before sources were asked for, and is gone on with now. It is
		// left as such a plan, with nothing marked: to mark all of it would
		// say nothing of any of it.
		plan.Sources = nil
		return nil
	}
	check := &SourceCheck{Decisions: map[string]SourceReading{}, Tickets: map[string]SourceReading{}}
	plan.Sources = check

	// What the reader said in an earlier run stands with the sums of what
	// it read then: the owner may have changed a ticket since, and an
	// answer that is replayed says nothing of the ticket as it is now.
	step := sourcesStep(plan)
	if p.session.isRemembered(step) {
		if record, err := ReadRecord(p.root, plan.ID); err == nil && record.Sources != nil {
			plan.Sources = record.Sources
			p.session.say("  %s: kept from the earlier run", step)
			return nil
		}
	}

	standing, _ := plan.standing(len(plan.Topics))
	byID := map[string]Decision{}
	for _, decision := range standing {
		byID[decision.ID] = decision
	}
	byKey := map[string]Ticket{}
	for _, ticket := range plan.Tickets {
		byKey[ticket.Key] = ticket
	}
	docs, shown := g.documentsToShow(append(append([]Grounded{}, before.Decisions...), before.Tickets...))
	var decisions []Decision
	for _, item := range before.Decisions {
		if item.readable(shown) {
			decisions = append(decisions, byID[item.Item])
		}
	}
	var tickets []Ticket
	for _, item := range before.Tickets {
		if item.readable(shown) {
			tickets = append(tickets, byKey[item.Item])
		}
	}
	if len(decisions)+len(tickets) == 0 {
		// Nothing names a source the reader could read: there is nothing
		// to ask, and nothing unread.
		check.Read = true
		return nil
	}

	type finding struct {
		ID    string `json:"id"`
		Key   string `json:"key"`
		Point string `json:"point"`
	}
	type answer struct {
		Decisions []finding `json:"decisions"`
		Tickets   []finding `json:"tickets"`
	}
	asked := map[string]bool{}
	for _, decision := range decisions {
		asked["decision "+decision.ID] = true
	}
	for _, ticket := range tickets {
		asked["ticket "+ticket.Key] = true
	}
	p.session.say("Sources: a reader reads whether %d decision(s) and %d ticket(s) are carried by what they name, and is shown %d document(s) they name", len(decisions), len(tickets), len(docs))
	got, err := settleJSON(ctx, p.session, step, p.roster.Voice(), p.sourceReadPrompt(plan, g, decisions, tickets, docs), func(got *answer) error {
		for _, item := range got.Decisions {
			if !asked["decision "+strings.TrimSpace(item.ID)] {
				return fmt.Errorf("a finding names the decision %q, which is not one of the decisions to read", item.ID)
			}
			if strings.TrimSpace(item.Point) == "" {
				return fmt.Errorf("the finding on %s has no point", item.ID)
			}
		}
		for _, item := range got.Tickets {
			if !asked["ticket "+strings.TrimSpace(item.Key)] {
				return fmt.Errorf("a finding names the ticket %q, which is not one of the tickets to read", item.Key)
			}
			if strings.TrimSpace(item.Point) == "" {
				return fmt.Errorf("the finding on %s has no point", item.Key)
			}
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The step's own name says nothing to the owner.
		check.Note = strings.TrimPrefix(strings.TrimPrefix(oneLine(err.Error()), step+" (again): "), step+": ")
		p.session.say("  the sources were not read: %s", check.Note)
		return nil
	}
	check.Read, check.Documents = true, shown
	for _, decision := range decisions {
		check.Decisions[decision.ID] = SourceReading{Sum: sumOf(decisionShown(decision))}
	}
	for _, ticket := range tickets {
		check.Tickets[ticket.Key] = SourceReading{Sum: sumOf(ticketShown(ticket))}
	}
	for _, item := range got.Decisions {
		id := strings.TrimSpace(item.ID)
		check.Decisions[id] = SourceReading{Sum: check.Decisions[id].Sum, Point: oneLine(item.Point)}
	}
	for _, item := range got.Tickets {
		key := strings.TrimSpace(item.Key)
		check.Tickets[key] = SourceReading{Sum: check.Tickets[key].Sum, Point: oneLine(item.Point)}
	}
	p.session.say("  %d decision(s) and %d ticket(s) are not carried by what they name", len(got.Decisions), len(got.Tickets))
	return nil
}
