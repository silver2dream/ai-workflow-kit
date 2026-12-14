package claudecli

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// The samples are streams the CLI wrote (claude 2.1.332, 2026-12-14), with
// this computer's paths and the session's ids taken out: a run that read a
// file, ran a command, had two commands denied and grepped; a run held to a
// schema; a run stopped at its spend limit.
func sample(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReadStream(t *testing.T) {
	s, err := ReadStream(sample(t, "tools.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	r := s.Result
	if r.Type != "result" || r.Subtype != "success" || r.NumTurns != 6 || r.Usage.OutputTokens != 1063 || r.DurationMS != 10665 || len(r.PermissionDenials) != 2 {
		t.Errorf("result: %+v", r)
	}
	if n, ok := r.Thinking(); !ok || n != 376 {
		t.Errorf("thinking: %d %v", n, ok)
	}
	// What each thinking block took; the gaps before the model's other
	// blocks; the gaps before the tools' results.
	if p := s.Phases; !p.Known || p.Thinking != 2108 || p.Writing != 4506 || p.Tools != 1461 {
		t.Errorf("phases: %+v", p)
	}
	// The events are kept, with what a tool call and a denial say.
	var uses, denied int
	for _, e := range s.Events {
		if e.Type == "assistant" && e.Message != nil {
			for _, b := range e.Message.Content {
				if b.Type == "tool_use" {
					uses++
				}
			}
		}
		if e.Type == "system" && e.Subtype == "permission_denied" {
			denied++
			if e.ToolName != "Bash" || e.DeniedMessage == "" || e.DecisionReasonType == "" {
				t.Errorf("a denial: %+v", e)
			}
		}
	}
	if uses != 5 || denied != 2 {
		t.Errorf("%d tool calls, %d denied", uses, denied)
	}

	// Held to a schema: its answer is in the result, as with the JSON form.
	s, err = ReadStream(sample(t, "schema.jsonl"))
	var out struct{ Answer string }
	if err != nil || json.Unmarshal(s.Result.StructuredOutput, &out) != nil || out.Answer != "Hello!" {
		t.Errorf("schema: %s, %v", s.Result.StructuredOutput, err)
	}
	// Stopped at its spend limit: the result says so.
	s, err = ReadStream(sample(t, "budget.jsonl"))
	if err != nil || s.Result.Subtype != "error_max_budget_usd" || !s.Result.IsError {
		t.Errorf("budget: %+v, %v", s.Result, err)
	}
	// A stream with no result.
	if _, err := ReadStream([]byte(`{"type":"system","subtype":"init"}` + "\n")); !errors.Is(err, ErrNoResult) {
		t.Errorf("no result: %v", err)
	}
	// The one JSON object of --output-format json reads the same.
	if r, err := ReadResult([]byte(`{"type":"result","subtype":"success","result":"x","usage":{"output_tokens":3}}`)); err != nil || r.Result != "x" {
		t.Errorf("a JSON result: %+v, %v", r, err)
	}
	if _, ok := (Result{}).Thinking(); ok {
		t.Error("a result that says nothing of thinking")
	}
}
