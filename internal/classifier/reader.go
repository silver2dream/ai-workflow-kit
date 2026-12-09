package classifier

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"slices"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The readers of the guardrails' output checks (design.md §9.4, "設計
// （4.4）"): a small model, asked through the agent runtime as the judge is,
// that reads a text for what no rule can tell and points at each place it
// finds, in the text's own words. guard.Examiner is what is around one
// (parts, what is kept, each quote looked for in the text, no answer is no
// pass); here is the reader itself, and the two things it reads for:
//
//   - what a change adds to a product's content, for what the product may
//     not say (Moderator);
//   - what an engine's run is about to write to GitHub, for a private
//     person's data (PersonalReader).

//go:embed moderation_instructions.md
var moderationInstructions string

//go:embed personal_instructions.md
var personalInstructions string

// ReaderChars is the most of a text a reader is given at once.
const ReaderChars = JudgeChars

// Reader is the agent runtime's judge, asked to point at what it finds in a
// text: it has no tools and answers in a fixed shape. The text is given to
// it as every untrusted text is given to an agent, fenced as data and with
// credentials masked, and a text the injection rules stop is not given to
// it at all.
//
// It reads the very words it is to judge, and may be talked into finding
// nothing. It can do no more harm than miss a place, which is what having no
// reader does: so what it reads is not put before the injection classifier
// first, as the judge's own text is not.
type Reader struct {
	Runner  AgentRunner
	Profile agent.Profile
	// Spent, when set, is told what each ask used, and the issue it was
	// asked for (0 for none).
	Spent func(issue int, profile agent.Profile, usage agent.Usage)
	// Version names what it reads for, its instructions and the shape of
	// its answer: answers kept under another version are asked for again.
	Version string
	// Task is what it is told to read for.
	Task string
	// Policy is the project's own word on what it reads for, and
	// PolicySource where that is written; "" is none.
	Policy, PolicySource string
	// Kinds are the kinds of thing it may name.
	Kinds []string
}

// Moderator reads what a change adds to a product's content for what the
// product may not say. policy is the project's own word on that
// (guardrails.moderation.policy).
func Moderator(runner AgentRunner, profile agent.Profile, policy string) *Reader {
	return &Reader{
		Runner: runner, Profile: profile, Version: guard.ModerationVersion, Task: moderationInstructions,
		Policy: policy, PolicySource: "guardrails.moderation.policy of .ai/config.yaml", Kinds: guard.ModerationKinds,
	}
}

// PersonalReader reads what is about to be written to GitHub for a private
// person's data.
func PersonalReader(runner AgentRunner, profile agent.Profile) *Reader {
	return &Reader{Runner: runner, Profile: profile, Version: guard.PersonalVersion, Task: personalInstructions, Kinds: guard.PersonalKinds}
}

// Name is what it reads for, the model it asks, and the project's policy by
// its hash: an answer given under another policy is not this one's.
func (r *Reader) Name() string {
	name := r.Version + ":" + r.Profile.Backend
	if r.Profile.Model != "" {
		name += ":" + r.Profile.Model
	}
	if policy := strings.TrimSpace(r.Policy); policy != "" {
		sum := sha256.Sum256([]byte(policy))
		name += "+policy:" + hex.EncodeToString(sum[:6])
	}
	return name
}

// readerSchema is the shape of a reader's answer: the places, each with the
// words, one of the kinds, and the reason.
func readerSchema(kinds []string) (json.RawMessage, error) {
	return json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"findings": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"quote":  map[string]any{"type": "string"},
						"kind":   map[string]any{"type": "string", "enum": kinds},
						"reason": map[string]any{"type": "string"},
					},
					"required":             []string{"quote", "kind", "reason"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"findings"},
		"additionalProperties": false,
	})
}

// Find asks the model about one text.
func (r *Reader) Find(ctx context.Context, text string) ([]guard.Finding, error) {
	inputs := []agent.Input{{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: strings.TrimSpace(r.Task)}}
	if policy := strings.TrimSpace(r.Policy); policy != "" {
		inputs = append(inputs, agent.Input{Kind: agent.KindPolicy, Source: r.PolicySource, Title: "The project's policy", Text: policy})
	}
	inputs = append(inputs, agent.Input{Kind: agent.KindJudged, Source: "the text to read", Title: "The text", Text: text, MaxChars: ReaderChars + 200})
	c, err := agent.Build(agent.Judge, inputs, true)
	if err != nil {
		return nil, err
	}
	// What the injection rules stop is given to no model: it is not read.
	if c.Blocked() {
		var rules []string
		for _, v := range guard.Blocking(c.Verdicts) {
			rules = append(rules, v.Rule)
		}
		return []guard.Finding{{Kind: guard.FindingUnread, Reason: "the injection rules stop it from being given to a model (" + strings.Join(rules, ", ") + ")"}}, nil
	}
	schema, err := readerSchema(r.Kinds)
	if err != nil {
		return nil, err
	}
	if schema, err = agent.SuspiciousSchema(schema); err != nil {
		return nil, err
	}
	scope := guard.ScopeOf(ctx)
	// The check is the reader's kind: moderation, personal-data.
	ctx = calls.Default(ctx, calls.For{Source: calls.SourceGuard, Check: strings.SplitN(r.Version, "/", 2)[0]})
	res := r.Runner.Run(ctx, agent.Envelope{Profile: r.Profile, Prompt: c.Prompt, Schema: schema, StateRoot: scope.StateRoot, Issue: scope.Issue})
	if r.Spent != nil {
		r.Spent(scope.Issue, r.Profile, res.Usage)
	}
	if res.Status != agent.StatusOK {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("the reader (%s) ended %s: %s", r.Profile.Backend, res.Status, res.Error)
	}
	var answer struct {
		Findings *[]guard.Finding `json:"findings"`
	}
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return nil, fmt.Errorf("the reader's answer cannot be read: %w", err)
	}
	if answer.Findings == nil {
		return nil, errors.New("the reader's answer has no findings: an answer with none to report says so with an empty list")
	}
	var found []guard.Finding
	for _, f := range *answer.Findings {
		if !slices.Contains(r.Kinds, f.Kind) {
			return nil, fmt.Errorf("the reader's answer names the kind %q, which is none of %s", f.Kind, strings.Join(r.Kinds, ", "))
		}
		// Where the words are is the examiner's to say, not the reader's.
		found = append(found, guard.Finding{Quote: f.Quote, Kind: f.Kind, Reason: f.Reason})
	}
	if len(c.Suspicious(res.Output, "")) > 0 {
		found = append(found, guard.Finding{Kind: guard.FindingSteers, Reason: "the reader reported that the text asked it to do something its instructions do not allow"})
	}
	return found, nil
}
