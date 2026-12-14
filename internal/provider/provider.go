// Package provider is how awkit asks a model a one-shot question: a text in,
// a text out, with no tools (design.md §5.5, "設計（5.1）"). The council's
// roles, the distiller of lessons and the judges of the guardrails ask this
// way; so will the triage and the interpreter. A provider is the Claude CLI
// on this computer, or the API of another vendor.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Request is one question.
type Request struct {
	// Model names the model; "" is the provider's own default, where it
	// has one.
	Model string
	// Effort is how hard the model thinks (low, medium, high…); "" is its
	// own default.
	Effort string
	// Prompt is the whole question: the instructions and what they are
	// about.
	Prompt string
	// Schema, when set, is the JSON schema the answer is to have: a
	// provider that can hold a model to one asks for it. The caller checks
	// the answer all the same.
	Schema json.RawMessage
}

// Usage is what one question took.
type Usage struct {
	// InputTokens are the input tokens not read from the provider's cache;
	// CachedTokens those that were.
	InputTokens  int
	OutputTokens int
	CachedTokens int
	// ThinkingTokens are how many of the output tokens were thinking, as the
	// provider said; nil when it did not say.
	ThinkingTokens *int
	// USD is what it cost, 0 when it is not known.
	USD float64
}

// Phases are how a question's time went, in milliseconds, as far as the
// provider said: the model thinking, writing, and waiting for tools. What is
// nil is not known.
type Phases struct {
	Thinking, Writing, Tools *int64
}

// Answer is a model's answer.
type Answer struct {
	Text string
	// Model is the model that answered, as the provider says it.
	Model  string
	Usage  Usage
	Took   time.Duration
	Phases *Phases
}

// thinking is a count of thinking tokens a provider said.
func thinking(n int) *int { return &n }

// Provider asks a model.
type Provider interface {
	// Name is how the configuration names it.
	Name() string
	Ask(ctx context.Context, req Request) (Answer, error)
}

// ErrStopped is the error of a question its context stopped.
var ErrStopped = errors.New("the question was stopped before it was answered")

// stopped says why a question its context ended was not answered.
func stopped(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("the question was not answered in time")
	}
	return ErrStopped
}
