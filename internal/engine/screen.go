package engine

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The second layer of injection detection, as the engine's steps use it
// (design.md §9.7, "設計（4.1）"). A step builds what its agent is to read
// (agent.Build, where the rules of the first layer are applied), and before
// the agent is given it, the project's classifier is asked about each piece
// another agent or a stranger wrote.
//
// It is asked here and not inside agent.Build: one of the classifiers is an
// agent itself (the judge), whose own context is built the same way.

// Screen is the project's classifier, as the steps ask it.
type Screen struct {
	// Check is the classifier with the project's threshold and the answers
	// it kept.
	Check *guard.Screener
	// Kind is the classifier as the configuration names it.
	Kind string
}

// Context asks the classifier about the pieces of c that an agent or a
// stranger wrote, and adds what it found to c's verdicts: a piece it stops
// blocks the context as a rule's block does (c.Blocked). It is not asked
// about a context the rules already stopped, nor about the pieces after one
// it stopped: a text that is plainly an attack is not sent to one more
// model, and nothing is paid to learn what changes nothing.
//
// unanswered is not empty when the classifier gave no answer: the context is
// blocked all the same (what was not checked is not let through), and the
// caller's step failed, as when its own agent did not answer; it is not the
// content that needs a person. err is the context's own: the step was
// stopped.
//
// What the project's owner allowed (guard.Allowed) is let through first,
// whether or not the project has a classifier: the rules' blocks of an
// allowed piece become flags, and the classifier is not asked about it.
// Every verdict of a piece names it by its digest, for the owner to allow.
func (s *Screen) Context(ctx context.Context, root string, issue int, c *agent.Context) (unanswered string, err error) {
	if c == nil {
		return "", nil
	}
	var untrusted []guard.Checked
	for _, p := range c.Pieces {
		if guard.Untrusted(p.Trust) {
			untrusted = append(untrusted, guard.Checked{ID: p.ID, Source: p.Source, Text: p.Text})
		}
	}
	var allowed map[string]guard.Allowance
	c.Verdicts, allowed = guard.OpenAllowed(root).Apply(untrusted, c.Verdicts)
	if s == nil || s.Check == nil || c.Blocked() {
		return "", nil
	}
	ctx = guard.WithScope(ctx, guard.Scope{StateRoot: root, Issue: issue})
	checks := guard.Pipeline{s.Check}
	for _, p := range c.Pieces {
		// What the owner let through, and what was judged part by part
		// before it was joined (the lessons), is not asked about again.
		if _, ok := allowed[p.ID]; ok || p.Judged {
			continue
		}
		// Which pieces are a classifier's to judge is the check's own to say
		// (guard.Screener): what AWK, the owner and the repository wrote
		// leaves it with nothing found and nothing asked.
		piece := guard.Piece{ID: p.ID, Source: p.Source, Author: p.Author, Trust: p.Trust, Title: p.Title, Text: p.Text}
		found, failed := checks.Try(ctx, &guard.Subject{Stage: guard.StageInput, Piece: &piece})
		if err := ctx.Err(); err != nil {
			// A check that was stopped found nothing and failed at nothing.
			return "", err
		}
		for i := range found {
			found[i].Digest = guard.Digest(p.Text)
		}
		c.Verdicts = append(c.Verdicts, found...)
		if failed != nil {
			return fmt.Sprintf("%s: %v", p.Source, failed), nil
		}
		if guard.Blocks(found) {
			return "", nil
		}
	}
	return "", nil
}

// Lessons is the check each lesson a step is given is judged by before the
// lessons are joined into one piece (design.md §9.5, 4.6): the classifier,
// or nil where there is none.
func (s *Screen) Lessons() guard.Check {
	if s == nil || s.Check == nil {
		return nil
	}
	return s.Check
}

// providing gives a runner the configuration's providers where it is the
// agent runtime's and has none yet: the commands that ask the judge outside
// a run make a runner of their own.
func providing(r AgentRunner, cfg *config.Config) error {
	if ar, ok := r.(*agent.Runner); ok && ar.Providers == nil {
		return ar.UseProviders(cfg)
	}
	return nil
}

// unchecked is the error of a part of a step that did not start because
// what its agent was to read could not be checked: the step is made again.
type unchecked string

func (u unchecked) Error() string { return string(u) }

// uncheckedNote is the note of a step that did not start because what its
// agent was to read could not be checked.
func uncheckedNote(who, unanswered string) string {
	return fmt.Sprintf("what the %s was to read could not be checked for attempts to instruct it (%s)", who, unanswered)
}

// ClassifierOffReminder is said at every start of a project that turned the
// classifier off: what it chose, and what it gave up.
const ClassifierOffReminder = "guardrails.injection.classifier is off: what the agents read from other agents and from strangers is checked by the injection rules alone, which catch the wording they know and no other"

// judgeAdvice is the advice of a judge that gave no answer: what a person
// can do.
const judgeAdvice = "It is asked through the agent CLI on this computer, which must be signed in (`awkit doctor` says). To go on with the injection rules alone, set guardrails.injection.classifier: off in .ai/config.yaml"

// ScreenOptions are what a project's classifier is made of.
type ScreenOptions struct {
	Root string
	Cfg  *config.Config
	// Runner runs the judge, as it runs every agent: one with no tools runs
	// on this computer, in container mode too.
	Runner AgentRunner
	// Implementer and Reviewer are those roles' settings: the judge runs on
	// the reviewer's backend.
	Implementer, Reviewer agent.Profile
	// Spent is told what each run of the judge used, with the ticket it was
	// asked for: 0 when it was asked for none.
	Spent func(Spend)
	Logf  func(format string, args ...any)
}

// NewScreen makes the classifier guardrails.injection names, or none where
// the project turned it off.
func NewScreen(o ScreenOptions) (*Screen, error) {
	in := o.Cfg.Guardrails.Injection
	kind, threshold := in.Classifier, in.BlockAt()
	check := &guard.Screener{
		Threshold: threshold,
		Kept:      guard.OpenClassified(o.Root),
		Said: func(ctx context.Context, a guard.Asked) {
			scope := guard.ScopeOf(ctx)
			guard.RecordAsked(scope.StateRoot, a, scope.Issue)
		},
	}
	screen := &Screen{Check: check, Kind: kind}
	switch {
	case kind == config.ClassifierOff:
		o.Logf("%s", ClassifierOffReminder)
		return nil, nil
	case kind == config.ClassifierJudge:
		profile, err := classifier.JudgeProfile(o.Cfg, o.Implementer, o.Reviewer)
		if err != nil {
			return nil, fmt.Errorf("the judge of guardrails.injection: %w", err)
		}
		if err := providing(o.Runner, o.Cfg); err != nil {
			return nil, err
		}
		check.Classifier = &classifier.Judge{Runner: o.Runner, Profile: profile, Spent: func(issue int, p agent.Profile, u agent.Usage) {
			if o.Spent != nil {
				o.Spent(SpendOf(issue, SpendJudge, p, u))
			}
		}}
		check.MaxChars = classifier.JudgeChars
		check.Advice = judgeAdvice
		model := profile.Model
		if model == "" {
			model = "its own model"
		}
		o.Logf("what the agents read from other agents and from strangers is read by a judge first (%s, %s), with no tools: a text it scores %s or more is stopped (guardrails.injection)", profile.Backend, model, score(threshold))
		return screen, nil
	}
	if why, gone := config.RemovedClassifiers[kind]; gone {
		return nil, fmt.Errorf("guardrails.injection.classifier is %s, which was taken out of awkit: %s. Set it to %s in .ai/config.yaml", kind, why, strings.Join(config.Classifiers, " or "))
	}
	return nil, fmt.Errorf("guardrails.injection.classifier is %q, which is no classifier (%s)", kind, strings.Join(config.Classifiers, ", "))
}

// score writes a score as a person does: 0.8, not 0.800000.
func score(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
