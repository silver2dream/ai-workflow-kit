package agent

import (
	"context"
	"strings"
	"testing"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// Each try of a run is a call in the record of model calls: what it was for,
// how it ended, what it used; the run's event names them.
func TestRun_RecordsItsCalls(t *testing.T) {
	r, _ := fake(t,
		fakeReply{Stdout: claudeJSON(map[string]any{"result": `{"count":"four"}`, "total_cost_usd": 0.25, "usage": map[string]any{"input_tokens": 1000, "output_tokens": 50, "cache_read_input_tokens": 400}})},
		fakeReply{Stdout: claudeJSON(map[string]any{"result": `{"count":4}`, "total_cost_usd": 0.5})},
	)
	env := envelope(t, Judge, ClaudeCode, countSchema)
	ctx := modelcalls.With(context.Background(), modelcalls.For{Source: modelcalls.SourceEval, Step: "corpus"})
	res := r.Run(ctx, env)
	if res.Status != StatusOK || len(res.Calls) != 2 {
		t.Fatalf("result: %+v", res)
	}
	all, err := modelcalls.Read(env.StateRoot, modelcalls.Query{}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	first, second := all[0], all[1]
	if first.ID != res.Calls[0] || second.ID != res.Calls[1] {
		t.Errorf("the run names %v, the record has %s and %s", res.Calls, first.ID, second.ID)
	}
	// The caller's source stands; the role, the ticket and the try are the
	// run's.
	want := modelcalls.For{Source: modelcalls.SourceEval, Step: "corpus", Role: "judge", Issue: 12, Try: 1}
	if first.For != want || second.For.Try != 2 {
		t.Errorf("for: %+v, %+v", first.For, second.For)
	}
	if first.Status != modelcalls.StatusError || !strings.Contains(first.Error, "not integer") || second.Status != modelcalls.StatusOK {
		t.Errorf("statuses: %s %q, %s", first.Status, first.Error, second.Status)
	}
	if first.Provider != ClaudeCode || first.Mode != modelcalls.ModeAgent || first.Usage.Input != 1000 || first.Usage.Cached != 400 || first.Usage.USD != 0.25 || !first.Usage.USDKnown {
		t.Errorf("first: %+v usage %+v", first, first.Usage)
	}
	if first.Prompt == nil || first.Prompt.Kept == "" || second.Prompt.Bytes <= first.Prompt.Bytes {
		t.Errorf("prompts: %+v, %+v", first.Prompt, second.Prompt)
	}
	if events := readEvents(t, env.StateRoot); !strings.Contains(events, `"calls":["`+res.Calls[0]+`","`+res.Calls[1]+`"]`) {
		t.Errorf("the run's event does not name its calls: %s", events)
	}

	// A role says what part of awkit it is of when nobody else did.
	r2, _ := fake(t, fakeReply{Stdout: claudeJSON(map[string]any{"result": `{"count":4}`})})
	env2 := envelope(t, Reviewer, ClaudeCode, countSchema)
	r2.Run(context.Background(), env2)
	if all, _ := modelcalls.Read(env2.StateRoot, modelcalls.Query{}, nil); len(all) != 1 || all[0].For.Source != modelcalls.SourceEngine || all[0].For.Role != "reviewer" {
		t.Errorf("the reviewer's call: %+v", all)
	}
}

// How a try ended is how its call did.
func TestRun_CallsEndAsTheRunDoes(t *testing.T) {
	for name, c := range map[string]struct {
		reply fakeReply
		usd   float64
		want  string
	}{
		"failed":       {fakeReply{Stdout: claudeJSON(map[string]any{"subtype": "error_during_execution", "is_error": true, "result": "the API was down"})}, 0, modelcalls.StatusError},
		"budget":       {fakeReply{Stdout: claudeJSON(map[string]any{"subtype": "error_max_budget_usd", "is_error": true})}, 0.5, modelcalls.StatusBudget},
		"spent past":   {fakeReply{Stdout: claudeJSON(map[string]any{"total_cost_usd": 0.9, "result": `{"count":4}`})}, 0.5, modelcalls.StatusBudget},
		"not the JSON": {fakeReply{Stdout: "Error: not logged in", Exit: 1}, 0, modelcalls.StatusError},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := fake(t, c.reply)
			env := envelope(t, Judge, ClaudeCode, countSchema)
			env.Profile.USD = c.usd
			r.Run(context.Background(), env)
			all, _ := modelcalls.Read(env.StateRoot, modelcalls.Query{}, nil)
			if len(all) != 1 || all[0].Status != c.want || all[0].Kind != modelcalls.KindCall {
				t.Errorf("calls: %+v", all)
			}
		})
	}
}

// A provider's tries are calls too, with the model that answered.
func TestRun_ProviderRecordsItsCalls(t *testing.T) {
	r, _ := fake(t)
	r.Providers = map[string]provider.Provider{"cheap": &asking{answers: []provider.Answer{
		{Text: `{"count":4}`, Model: "gpt-small-2026", Usage: provider.Usage{InputTokens: 100, OutputTokens: 10, USD: 0.001}},
	}}}
	env := providerEnvelope(t, Interpreter, countSchema)
	if res := r.Run(context.Background(), env); res.Status != StatusOK || len(res.Calls) != 1 {
		t.Fatalf("result: %+v", res)
	}
	all, _ := modelcalls.Read(env.StateRoot, modelcalls.Query{}, nil)
	if len(all) != 1 {
		t.Fatalf("calls: %+v", all)
	}
	c := all[0]
	if c.Provider != "cheap" || c.Mode != modelcalls.ModeQuestion || c.Model != "gpt-small" || c.AnsweredBy != "gpt-small-2026" || c.For.Source != modelcalls.SourceInterpret || c.Usage.USD != 0.001 || !c.Usage.USDKnown {
		t.Errorf("call: %+v usage %+v", c, c.Usage)
	}
}
