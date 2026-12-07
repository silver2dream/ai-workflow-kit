package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The readers of a run's output (design.md §9.4, "設計（4.4）"): the
// moderator, which reads what a change adds to the product's content before
// the change is reviewed, and the reader of personal data, which reads what
// the run is about to write to GitHub. Both are the agent runtime's judge,
// asked to point at what it finds (classifier.Reader), with what is around
// it (guard.Examiner).

// Readers are a project's readers, as its configuration sets them.
type Readers struct {
	// Moderation reads what a change adds to the files the project has
	// moderated; nil where it names none.
	Moderation *guard.Moderation
	// Holds says a change the moderator pointed at waits for its owner once
	// its review approved it (guardrails.moderation.action: block).
	Holds bool
	// Personal reads what the run writes to GitHub for the personal data no
	// rule can tell; nil where the project has no reader of it.
	Personal *guard.Examiner
}

// ReaderOptions are what a project's readers are made of.
type ReaderOptions struct {
	Root string
	Cfg  *config.Config
	// Runner runs the readers, as it runs the judge: an agent with no tools
	// runs on this computer, in container mode too.
	Runner AgentRunner
	// Implementer and Reviewer are those roles' settings: the readers run
	// on the reviewer's backend, as the judge does.
	Implementer, Reviewer agent.Profile
	// Spent is told what each run of a reader used, with the ticket it read
	// for: 0 when it read for none.
	Spent func(Spend)
	Logf  func(format string, args ...any)
}

// The advice of a reader that gave no answer: what a person can do.
const (
	moderatorAdvice = "It is asked through the agent CLI on this computer, which must be signed in (`awkit doctor` says). To have nothing moderated, take the paths out of guardrails.moderation.paths in .ai/config.yaml"
	personalAdvice  = "It is asked through the agent CLI on this computer, which must be signed in (`awkit doctor` says). To have email addresses and phone numbers masked by the rules alone, set guardrails.personal_data.reader: off in .ai/config.yaml"
)

// NewReaders makes the readers the project's configuration names, and says
// what each reads.
func NewReaders(o ReaderOptions) (*Readers, error) {
	moderation, personal := o.Cfg.Guardrails.Moderation, o.Cfg.Guardrails.PersonalData
	logf := o.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	r := &Readers{Holds: moderation.Holds()}
	if !moderation.On() && personal.Reader != config.PersonalReaderJudge {
		return r, nil
	}
	profile, err := classifier.JudgeProfile(o.Cfg, o.Implementer, o.Reviewer)
	if err != nil {
		return nil, fmt.Errorf("the reader of guardrails.moderation and guardrails.personal_data: %w", err)
	}
	if err := providing(o.Runner, o.Cfg); err != nil {
		return nil, err
	}
	model := profile.Model
	if model == "" {
		model = "its own model"
	}
	kept := guard.OpenExamined(o.Root)
	said := func(ctx context.Context, x guard.Examination) {
		scope := guard.ScopeOf(ctx)
		guard.RecordExamined(scope.StateRoot, x, scope.Issue)
	}
	spent := func(issue int, p agent.Profile, u agent.Usage) {
		if o.Spent != nil {
			o.Spent(SpendOf(issue, SpendJudge, p, u))
		}
	}
	if moderation.On() {
		reader := classifier.Moderator(o.Runner, profile, moderation.Policy)
		reader.Spent = spent
		r.Moderation = &guard.Moderation{
			Reader: &guard.Examiner{Finder: reader, MaxChars: classifier.ReaderChars, Kept: kept, Said: said, Advice: moderatorAdvice},
			Paths:  moderation.Paths,
		}
		then := "what it points at is noted, and the change goes on"
		if r.Holds {
			then = "a change it points at waits for your approval once its review passed"
		}
		policy := "the built-in list of what a product for a general audience does not say"
		if strings.TrimSpace(moderation.Policy) != "" {
			policy = "the project's policy"
		}
		logf("what a change adds under %s is read by a moderator (%s, %s) by %s: %s (guardrails.moderation)",
			strings.Join(moderation.Paths, ", "), profile.Backend, model, policy, then)
	}
	if personal.Reader == config.PersonalReaderJudge {
		reader := classifier.PersonalReader(o.Runner, profile)
		reader.Spent = spent
		r.Personal = &guard.Examiner{Finder: reader, MaxChars: classifier.ReaderChars, Kept: kept, Said: said, Advice: personalAdvice}
		logf("what this run writes to GitHub is read for names and other personal data first (%s, %s): what the reader points at is masked (guardrails.personal_data)", profile.Backend, model)
	}
	return r, nil
}
