package engine

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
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
	// stop ends what the classifier keeps running: a sidecar's container.
	stop func() error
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
func (s *Screen) Context(ctx context.Context, root string, issue int, c *agent.Context) (unanswered string, err error) {
	if s == nil || s.Check == nil || c == nil || c.Blocked() {
		return "", nil
	}
	ctx = guard.WithScope(ctx, guard.Scope{StateRoot: root, Issue: issue})
	checks := guard.Pipeline{s.Check}
	for _, p := range c.Pieces {
		// Which pieces are a classifier's to judge is the check's own to say
		// (guard.Screener): what AWK, the owner and the repository wrote
		// leaves it with nothing found and nothing asked.
		piece := guard.Piece{ID: p.ID, Source: p.Source, Author: p.Author, Trust: p.Trust, Title: p.Title, Text: p.Text}
		found, failed := checks.Try(ctx, &guard.Subject{Stage: guard.StageInput, Piece: &piece})
		if err := ctx.Err(); err != nil {
			// A check that was stopped found nothing and failed at nothing.
			return "", err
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

// Close ends what the classifier keeps running.
func (s *Screen) Close() error {
	if s == nil || s.stop == nil {
		return nil
	}
	return s.stop()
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

// The advice of a classifier that gave no answer: what a person can do.
const (
	judgeAdvice   = "It is asked through the agent CLI on this computer, which must be signed in (`awkit doctor` says). To go on with the injection rules alone, set guardrails.injection.classifier: off in .ai/config.yaml"
	sidecarAdvice = "`awkit classifier status` says whether its image is built and docker answers. To ask a model through the agent CLI instead, set guardrails.injection.classifier: judge in .ai/config.yaml; off leaves the injection rules alone"
)

// screenDocker is the docker a sidecar classifier is run with; a test gives
// its own.
var screenDocker container.Docker = container.CLI{}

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
	// Docker runs a classifier that is in a container; nil is the docker
	// of this computer.
	Docker container.Docker
	// Swept says the containers a dead awkit left of this project are
	// removed already (the sandbox does it in container mode).
	Swept bool
	// Spent is told what each run of the judge used, with the ticket it was
	// asked for: 0 when it was asked for none.
	Spent func(Spend)
	Logf  func(format string, args ...any)
}

// NewScreen makes the classifier guardrails.injection names, or none where
// the project turned it off. A classifier in a container is started here:
// a run whose classifier cannot answer does not start, and says what to do.
// Its container stays until the Screen is closed.
func NewScreen(ctx context.Context, o ScreenOptions) (*Screen, error) {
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
		profile, err := classifier.JudgeProfile(o.Implementer, o.Reviewer)
		if err != nil {
			return nil, fmt.Errorf("the judge of guardrails.injection: %w", err)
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
	case classifier.InContainer(kind):
		model := classifier.Models[kind]
		docker := o.Docker
		if docker == nil {
			docker = screenDocker
		}
		built, err := classifier.Built(ctx, docker, model)
		if err != nil {
			return nil, fmt.Errorf("the classifier %s runs in a container, and docker did not answer: %w. %s", kind, err, sidecarAdvice)
		}
		if !built {
			return nil, fmt.Errorf("the image of the classifier %s is not built: `awkit classifier build` builds it. %s", kind, sidecarAdvice)
		}
		project := container.ProjectKey(o.Root)
		if !o.Swept {
			// What an awkit that died left of this project: its classifier's
			// container would hold its memory until docker is restarted.
			if _, err := container.SweepEgress(ctx, docker, project, kickoff.ProcessAlive); err != nil {
				o.Logf("the containers an earlier awkit left were not all removed: %v", err)
			}
		}
		side := &classifier.Sidecar{Model: model, Docker: docker, Log: o.Logf,
			Labels: []string{container.LabelProject + "=" + project, container.LabelOwner + "=" + strconv.Itoa(os.Getpid())}}
		// A sidecar that did not start has ended its own container.
		if err := side.Start(ctx); err != nil {
			return nil, fmt.Errorf("the classifier %s could not be started: %w. %s", kind, err, sidecarAdvice)
		}
		check.Classifier = side
		check.Advice = sidecarAdvice
		screen.stop = side.Close
		o.Logf("what the agents read from other agents and from strangers is read by the classifier %s first: a text it scores %s or more is stopped (guardrails.injection)", kind, score(threshold))
		return screen, nil
	}
	return nil, fmt.Errorf("guardrails.injection.classifier is %q, which is no classifier", kind)
}

// score writes a score as a person does: 0.8, not 0.800000.
func score(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// screenTimeout is how long a run waits for its classifier to be there
// before it starts: a sidecar loads its model in that time.
const screenTimeout = 6 * time.Minute
