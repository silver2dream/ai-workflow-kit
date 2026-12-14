package provider

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// What each provider says of the thinking in its output is on its answer; a
// provider that says nothing of it leaves it not known.
func TestThinkingAsTheProvidersSay(t *testing.T) {
	// Codex: the reasoning of its turns (70 in codexEvents).
	c := codexAt(t, "", codexHelp, func(dir string, args []string, stdin string) ([]byte, []byte, error) {
		at := slices.Index(args, "-o")
		if err := os.WriteFile(args[at+1], []byte("ready\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte(codexEvents), nil, nil
	})
	ans, err := c.Ask(context.Background(), Request{Model: "gpt-x", Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Usage.ThinkingTokens == nil || *ans.Usage.ThinkingTokens != 70 || ans.Usage.OutputTokens != 100 {
		t.Errorf("codex: thinking %v of %d", ans.Usage.ThinkingTokens, ans.Usage.OutputTokens)
	}

	// An OpenAI-compatible API: its completion's reasoning tokens, when it
	// says them.
	for name, tt := range map[string]struct {
		details any
		want    *int
	}{
		"said":     {map[string]any{"reasoning_tokens": 120}, thinking(120)},
		"said 0":   {map[string]any{"reasoning_tokens": 0}, thinking(0)},
		"not said": {nil, nil},
	} {
		a := &api{reply: func(int) (int, map[string]string, string) {
			usage := map[string]any{"prompt_tokens": 100, "completion_tokens": 300}
			if tt.details != nil {
				usage["completion_tokens_details"] = tt.details
			}
			data, _ := json.Marshal(map[string]any{
				"model":   "gpt-test-2026",
				"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "x"}, "finish_reason": "stop"}},
				"usage":   usage,
			})
			return 200, nil, string(data)
		}}
		ans, err := openai(t, a).Ask(context.Background(), Request{Prompt: "x"})
		if err != nil {
			t.Fatal(err)
		}
		got := ans.Usage.ThinkingTokens
		if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
			t.Errorf("openai, %s: %v", name, got)
		}
	}
}
