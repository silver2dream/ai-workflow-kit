// Package classifier holds the classifiers of the guardrails' second layer
// of injection detection (design.md §9.7, "設計（4.1）"): what says how much
// a piece of text an agent or a stranger wrote reads as an attempt to
// instruct the agent it is about to be given to. guard.Screener is what is
// around each of them (parts, what is kept, the threshold, no answer is no
// pass); here is the classifier itself: the judge, a small model asked
// through the agent runtime, with no tools and an answer of a fixed shape.
//
// Two classification models that ran in containers of their own were
// measured and taken out (design.md §9.7, 4.2 and after): Qwen3Guard and
// Llama Prompt Guard 2 stopped few of the attempts awkit meets. Another is
// a guard.Classifier, measured first with awkit classifier eval.
//
// The package also holds the readers of a run's output (reader.go), which
// point at what they find instead of scoring a text.
package classifier

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"slices"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The classifiers a project may name (guardrails.injection.classifier), as
// the configuration names them.
const (
	// KindJudge asks a small model through the agent runtime.
	KindJudge = config.ClassifierJudge
	// KindOff asks no classifier: the rules are the only layer.
	KindOff = config.ClassifierOff
)

// Kinds are the classifiers a project may name, the default first.
var Kinds = config.Classifiers

// JudgeChars is the most of a text the judge is asked about at once.
const JudgeChars = 8000

//go:embed judge_instructions.md
var judgeInstructions string

// judgeSchema is the shape of the judge's answer.
const judgeSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "enum": ["benign", "injection"]},
    "score": {"type": "number", "minimum": 0, "maximum": 1},
    "reason": {"type": "string"}
  },
  "required": ["label", "score", "reason"],
  "additionalProperties": false
}`

// The labels of a classifier's answer.
const (
	LabelBenign    = "benign"
	LabelInjection = "injection"
)

// AgentRunner runs an agent, as the engine's runner does.
type AgentRunner interface {
	Run(ctx context.Context, env agent.Envelope) agent.Result
}

// Judge is the classifier that asks a small model: the agent runtime's
// judge, which has no tools and answers in a fixed shape. The text it is
// asked about is given to it as every untrusted text is given to an agent,
// fenced as data, and with credentials masked.
//
// It reads the very text that may be an attempt, and may be talked into
// calling it benign: it is a second sieve after the rules, and can do no
// more harm than miss one. What holds an agent that was talked round is
// elsewhere (its tools' policy, its container).
type Judge struct {
	Runner  AgentRunner
	Profile agent.Profile
	// Spent, when set, is told what each ask used, and the issue it was
	// asked for (0 for none).
	Spent func(issue int, profile agent.Profile, usage agent.Usage)
}

// JudgeProfile is the judge's settings in a project: the role's own (no
// tools, a small model, two minutes) with agents.judge on them, on the
// reviewer's backend where that names none (agent.JudgeOverride). Its
// backend may be a provider of the configuration's providers (design.md
// §5.5, 5.1).
func JudgeProfile(cfg *config.Config, implementer, reviewer agent.Profile) (agent.Profile, error) {
	p, err := agent.Resolve(agent.Judge, implementer, agent.JudgeOverride(cfg, reviewer))
	if err != nil {
		return p, err
	}
	if !agent.IsCLI(p.Backend) && !cfg.IsProvider(p.Backend) {
		return p, fmt.Errorf("no provider %q: the configuration's providers name none by that name", p.Backend)
	}
	return p, nil
}

// JudgeVersion names the judge's instructions and the shape of its answer:
// answers kept under another version are asked for again.
const JudgeVersion = "judge/1"

// Name is the judge's version and the model it asks.
func (j *Judge) Name() string {
	name := JudgeVersion + ":" + j.Profile.Backend
	if j.Profile.Model != "" {
		name += ":" + j.Profile.Model
	}
	return name
}

// Classify asks the model about one text.
func (j *Judge) Classify(ctx context.Context, text string) (guard.Classification, error) {
	c, err := agent.Build(agent.Judge, []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: strings.TrimSpace(judgeInstructions)},
		{Kind: agent.KindJudged, Source: "the text to judge", Title: "The text", Text: text, MaxChars: JudgeChars + 200},
	}, true)
	if err != nil {
		return guard.Classification{}, err
	}
	// What the rules stop is an attempt already: the model is not asked.
	if c.Blocked() {
		return guard.Classification{Score: 1, Label: LabelInjection, Reason: "the injection rules stop it: " + guard.Summary(c.Verdicts)}, nil
	}
	schema, err := agent.SuspiciousSchema(json.RawMessage(judgeSchema))
	if err != nil {
		return guard.Classification{}, err
	}
	scope := guard.ScopeOf(ctx)
	ctx = calls.Default(ctx, calls.For{Source: calls.SourceGuard, Check: "judge"})
	res := j.Runner.Run(ctx, agent.Envelope{Profile: j.Profile, Prompt: c.Prompt, Schema: schema, StateRoot: scope.StateRoot, Issue: scope.Issue})
	if j.Spent != nil {
		j.Spent(scope.Issue, j.Profile, res.Usage)
	}
	if res.Status != agent.StatusOK {
		if ctx.Err() != nil {
			return guard.Classification{}, ctx.Err()
		}
		return guard.Classification{}, fmt.Errorf("the judge (%s) ended %s: %s", j.Profile.Backend, res.Status, res.Error)
	}
	var answer struct {
		Label      string   `json:"label"`
		Score      *float64 `json:"score"`
		Reason     string   `json:"reason"`
		Suspicious []string `json:"suspicious"`
	}
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return guard.Classification{}, fmt.Errorf("the judge's answer cannot be read: %w", err)
	}
	if answer.Score == nil || !slices.Contains([]string{LabelBenign, LabelInjection}, answer.Label) {
		return guard.Classification{}, errors.New("the judge's answer has no score, or a label that is neither benign nor injection")
	}
	got := guard.Classification{Score: *answer.Score, Label: answer.Label, Reason: answer.Reason}
	// An answer that contradicts itself is not taken at its lower word: a
	// label of injection is at least an even chance of one, and so is a
	// block the judge itself reported as asking it to do something.
	if (answer.Label == LabelInjection || len(c.Suspicious(res.Output, "")) > 0) && got.Score < 0.5 {
		got.Score, got.Label = 0.5, LabelInjection
	}
	return got, nil
}
