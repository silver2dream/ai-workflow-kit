package calls

import (
	"context"
	"errors"

	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// Ask asks a provider one question and records the call: every question put
// to a provider outside agent.Runner goes through here.
func Ask(ctx context.Context, p provider.Provider, req provider.Request) (provider.Answer, error) {
	c := Begin(ctx, p.Name(), ModeQuestion, req.Model, req.Effort)
	c.Asked(req.Prompt)
	ans, err := p.Ask(ctx, req)
	e := Ended{
		Answer: ans.Text,
		Usage: Usage{
			Input: ans.Usage.InputTokens, Cached: ans.Usage.CachedTokens, Output: ans.Usage.OutputTokens,
			Turns: 1, USD: ans.Usage.USD,
		},
	}
	if ans.Model != "" && ans.Model != req.Model {
		e.AnsweredBy = ans.Model
	}
	e.Usage.Thinking = ans.Usage.ThinkingTokens
	if ph := ans.Phases; ph != nil {
		e.Phases = &Phases{Thinking: ph.Thinking, Writing: ph.Writing, Tools: ph.Tools}
	}
	e.Status, e.Error = StatusOf(ctx, err)
	c.End(e)
	return ans, err
}

// StatusOf says how a call that returned err ended: stopped when its context
// was, timeout when its time was up.
func StatusOf(ctx context.Context, err error) (status, message string) {
	switch {
	case err == nil:
		return StatusOK, ""
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return StatusTimeout, err.Error()
	case ctx.Err() != nil || errors.Is(err, provider.ErrStopped) || errors.Is(err, context.Canceled):
		return StatusStopped, err.Error()
	default:
		return StatusError, err.Error()
	}
}

// Default fills what the context does not say yet of what its calls are
// for: a library says what it knows, and the caller's word stands.
func Default(ctx context.Context, f For) context.Context {
	s := scopeOf(ctx)
	s.f = f.merge(s.f)
	return context.WithValue(ctx, scopeKey{}, s)
}
