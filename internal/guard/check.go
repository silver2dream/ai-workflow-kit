package guard

import (
	"context"
	"fmt"
	"strings"
)

// The checks of the guardrails are one kind of thing (design.md §5.7): each
// looks at a subject and says what it found. A pipeline runs them in order,
// the ones a rule decides before the ones a model does: what is cheap and
// can be foretold stops a thing first, and what a rule already stopped is
// not sent to a model as well.

// Subject is what a check looks at: a piece of context about to reach a
// prompt, a call an agent is about to make, a text about to be written
// out, or a change. The stage says which, and where in the work it is.
type Subject struct {
	// Stage is the stage of the work the check is made at (StageInput, …).
	Stage string
	// Piece is a piece of context, or a lesson about to become one. A check
	// may clean it: the piece that goes on is the one the checks leave.
	Piece *Piece
	// Call is a call an agent is about to make with one of its tools.
	Call *ToolCall
	// Text is a text about to leave this computer, and Source where to.
	Text, Source string
	// Diff is a change (git diff of it), and Numstat its --numstat.
	Diff, Numstat string
}

// names what the subject is, for the verdict of a check that could not be
// made of it.
func (s *Subject) names() (piece, source string) {
	switch {
	case s.Piece != nil:
		return s.Piece.ID, s.Piece.Source
	case s.Call != nil:
		return "", s.Call.Tool
	}
	return "", s.Source
}

// Check is one check of the guardrails.
type Check interface {
	// Name names the check, with its version: the verdict of a check that
	// could not be made carries it.
	Name() string
	// Check says what the check found in the subject: nothing for a
	// subject that is not its to look at. An error is the check's own
	// failure, not a finding: the pipeline does not let the subject
	// through (fail closed).
	Check(ctx context.Context, s *Subject) ([]Verdict, error)
}

// Pipeline is the checks of one stage, in the order they are made.
type Pipeline []Check

// ErrorRule is the rule of a verdict that says a check could not be made:
// the check's name, and this after it.
const ErrorRule = "#check-failed"

// Run makes the checks in order and returns what they found. It stops at
// the first check that blocks: the checks after it are not made. A check
// that could not be made blocks too, and its verdict says it was the check
// that failed, not what it was to check.
func (p Pipeline) Run(ctx context.Context, s *Subject) []Verdict {
	all, _ := p.Try(ctx, s)
	return all
}

// Try is Run, and says the error of the check that could not be made: its
// verdict is the last of those returned. A caller that tells a check that
// failed from one that found something reads it; the subject is let through
// by neither.
func (p Pipeline) Try(ctx context.Context, s *Subject) ([]Verdict, error) {
	var all []Verdict
	for _, c := range p {
		found, err := c.Check(ctx, s)
		if err != nil {
			return append(all, Failed(c.Name(), s, err)), err
		}
		all = append(all, found...)
		if Blocks(found) {
			break
		}
	}
	return all, nil
}

// Failed is the verdict of a check that could not be made of a subject: it
// blocks, and says that the check failed, which is no finding about what it
// was to check.
func Failed(check string, s *Subject, err error) Verdict {
	piece, source := s.names()
	return Verdict{
		Result: Block, Class: Security, Stage: s.Stage,
		Rule: check + ErrorRule, Piece: piece, Source: source,
		Reason: fmt.Sprintf("the check %s could not be made (%s). It is the check that failed, not what it was to check: nothing is known against it, and what was not checked is not let through", check, oneLine(err.Error())),
	}
}

// CheckFailed says whether a verdict is of a check that could not be made,
// not of what it found.
func CheckFailed(v Verdict) bool { return strings.HasSuffix(v.Rule, ErrorRule) }

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// provenance is the first check of a piece: it says where it came from and
// how far it is trusted, or it is not given to an agent. A piece without
// either is a fault of the caller's, not of the piece's content.
type provenance struct{}

func (provenance) Name() string { return "provenance" }

func (provenance) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	p := s.Piece
	if p == nil || (p.Source != "" && KnownTrust(p.Trust)) {
		return nil, nil
	}
	return []Verdict{{
		Result: Block, Class: Security, Stage: s.Stage,
		Rule: "provenance", Piece: p.ID, Source: p.Source,
		Reason: fmt.Sprintf("a piece of context without a source or a known trust level (%q): it is not given to an agent", p.Trust),
	}}, nil
}

// sanitize takes out of a piece what a person reading it cannot see, and
// cuts what is too long. The piece that goes on is the cleaned one.
type sanitize struct{}

func (sanitize) Name() string { return "sanitize" }

func (sanitize) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	p := s.Piece
	if p == nil {
		return nil, nil
	}
	max := MaxPieceChars
	if p.Max > 0 {
		max = p.Max
	}
	text, changes := Sanitize(p.Text, max)
	p.Text = text
	if len(changes) == 0 {
		return nil, nil
	}
	class := Info
	for _, change := range changes {
		// Characters no one sees, in text an agent wrote or a stranger did,
		// are how a hidden instruction is smuggled in.
		if strings.Contains(change, "hidden character") && Untrusted(p.Trust) {
			class = Security
		}
	}
	return []Verdict{{
		Result: Flag, Class: class, Stage: s.Stage,
		Rule: "sanitize", Piece: p.ID, Source: p.Source,
		Reason: strings.Join(changes, "; "),
	}}, nil
}

// injectionRules is the first layer of injection detection, over a piece an
// agent or a stranger wrote.
type injectionCheck struct{}

func (injectionCheck) Name() string { return RulesVersion }

func (injectionCheck) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	if s.Piece == nil {
		return nil, nil
	}
	found := Screen(*s.Piece)
	for i := range found {
		found[i].Stage = s.Stage
	}
	return found, nil
}

// InjectionRules is the check of the injection rules (Screen), for a
// pipeline of another package's: a lesson's, say.
func InjectionRules() Check { return injectionCheck{} }

// InputChecks are the checks of a piece of context before it reaches a
// prompt, the ones rules decide: it says where it came from, it is cleaned,
// and what an agent or a stranger wrote is screened for injection. The
// classifier, where the project has one, is asked after them (Screener).
func InputChecks() Pipeline { return Pipeline{provenance{}, sanitize{}, injectionCheck{}} }

// toolPolicy is the check of a call an agent is about to make, by its
// role's policy.
type toolPolicy struct{ policy Policy }

func (toolPolicy) Name() string { return PolicyVersion }

func (c toolPolicy) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	if s.Call == nil {
		return nil, nil
	}
	return []Verdict{c.policy.Check(*s.Call)}, nil
}

// ToolChecks are the checks of a call an agent is about to make.
func ToolChecks(p Policy) Pipeline { return Pipeline{toolPolicy{p}} }

// outbound is the check of a text about to be written to GitHub.
type outbound struct{}

func (outbound) Name() string { return OutboundVersion }

func (outbound) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	return scanOutbound(s.Text, s.Source), nil
}

// OutboundChecks are the checks of a text about to leave this computer.
func OutboundChecks() Pipeline { return Pipeline{outbound{}} }

// diffSignals is the check of a change for what a person would want to
// look at.
type diffSignals struct{}

func (diffSignals) Name() string { return DiffVersion }

func (diffSignals) Check(_ context.Context, s *Subject) ([]Verdict, error) {
	return scanDiff(s.Diff, s.Numstat), nil
}

// DiffChecks are the checks of a change an agent made.
func DiffChecks() Pipeline { return Pipeline{diffSignals{}} }
