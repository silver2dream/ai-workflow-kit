package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

const key = "sk-test-0123456789abcdef"

// api stands in for an OpenAI provider: each request it is sent is kept, and
// answered by reply.
type api struct {
	mu    sync.Mutex
	asked []map[string]any
	auth  []string
	reply func(n int) (status int, header map[string]string, body string)
}

func (a *api) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "not the API", http.StatusNotFound)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		a.mu.Lock()
		a.asked = append(a.asked, body)
		a.auth = append(a.auth, r.Header.Get("Authorization"))
		n := len(a.asked)
		a.mu.Unlock()
		status, header, text := a.reply(n)
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func completion(content string) string {
	data, _ := json.Marshal(map[string]any{
		"model":   "gpt-test-2026",
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 1200, "completion_tokens": 300, "prompt_tokens_details": map[string]any{"cached_tokens": 200}},
	})
	return string(data)
}

func openai(t *testing.T, a *api) *OpenAI {
	srv := a.serve(t)
	return &OpenAI{
		ID: "cheap", BaseURL: srv.URL + "/v1/", KeyEnv: "AWKIT_TEST_KEY", Model: "gpt-default",
		getenv: func(name string) string {
			if name == "AWKIT_TEST_KEY" {
				return key
			}
			return ""
		},
		sleep: func(context.Context, time.Duration) bool { return true },
	}
}

// A question is one user message to the model asked for (or the provider's
// own), with its effort; a schema asks for a strict JSON answer; the key goes
// in the header alone; the answer has its text, model and usage, and the
// cost the prices say.
func TestOpenAI_Ask(t *testing.T) {
	a := &api{reply: func(int) (int, map[string]string, string) { return 200, nil, completion(`{"label":"benign"}`) }}
	o := openai(t, a)
	o.Prices = &Prices{Input: 1, Output: 4, Cached: 0.5}
	schema := json.RawMessage(`{"type":"object","properties":{"label":{"type":"string"}},"required":["label"],"additionalProperties":false}`)
	got, err := o.Ask(context.Background(), Request{Model: "gpt-small", Effort: "low", Prompt: "Judge this.", Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != `{"label":"benign"}` || got.Model != "gpt-test-2026" || got.Usage.InputTokens != 1000 || got.Usage.OutputTokens != 300 || got.Usage.CachedTokens != 200 {
		t.Errorf("the answer: %+v", got)
	}
	// 1000 input at $1, 200 cached at $0.5, 300 output at $4 a million.
	if want := (1000*1.0 + 200*0.5 + 300*4.0) / 1e6; got.Usage.USD != want {
		t.Errorf("cost %v, want %v", got.Usage.USD, want)
	}
	sent := a.asked[0]
	msgs, _ := sent["messages"].([]any)
	if sent["model"] != "gpt-small" || sent["reasoning_effort"] != "low" || len(msgs) != 1 || msgs[0].(map[string]any)["content"] != "Judge this." || msgs[0].(map[string]any)["role"] != "user" {
		t.Errorf("sent: %v", sent)
	}
	format, _ := sent["response_format"].(map[string]any)
	js, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || js["strict"] != true || js["name"] != "answer" || js["schema"].(map[string]any)["type"] != "object" {
		t.Errorf("the schema asked for: %v", format)
	}
	if a.auth[0] != "Bearer "+key {
		t.Errorf("the key's header: %q", a.auth[0])
	}
	// The provider's model; no effort and no schema are not sent.
	if _, err := o.Ask(context.Background(), Request{Prompt: "Hello."}); err != nil {
		t.Fatal(err)
	}
	if sent := a.asked[1]; sent["model"] != "gpt-default" || sent["reasoning_effort"] != nil || sent["response_format"] != nil {
		t.Errorf("sent: %v", sent)
	}
	// No prices: the cost is not known.
	o.Prices = nil
	if got, _ := o.Ask(context.Background(), Request{Prompt: "Hello."}); got.Usage.USD != 0 {
		t.Errorf("a cost with no prices: %v", got.Usage.USD)
	}
}

// A server that refuses the answer's format (DeepSeek takes json_object
// alone; others no response_format at all) is asked again with less of it,
// the schema written into the prompt; it is asked so from then on. A refusal
// of something else is said, and not asked again.
func TestOpenAI_FormatsTheServerTakes(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"label":{"type":"string"}},"required":["label"],"additionalProperties":false}`)
	for _, c := range []struct {
		name    string
		refused []string // the response_format types the server refuses
		says    string
		want    []string // the types asked for, in order; "" is none
	}{
		{"takes a schema", nil, "", []string{"json_schema"}},
		{"takes a JSON object", []string{"json_schema"}, "response_format.type 'json_schema' is unavailable now", []string{"json_schema", "json_object"}},
		{"takes no format", []string{"json_schema", "json_object"}, "This response format type is not supported by this model", []string{"json_schema", "json_object", ""}},
	} {
		a := &api{}
		a.reply = func(n int) (int, map[string]string, string) {
			format, _ := a.asked[n-1]["response_format"].(map[string]any)
			kind, _ := format["type"].(string)
			for _, r := range c.refused {
				if r == kind {
					return 400, nil, `{"error":{"message":"` + c.says + `","type":"invalid_request_error"}}`
				}
			}
			return 200, nil, completion(`{"label":"benign"}`)
		}
		o := openai(t, a)
		got, err := o.Ask(context.Background(), Request{Prompt: "Judge this.", Schema: schema})
		if err != nil || got.Text != `{"label":"benign"}` {
			t.Fatalf("%s: %+v, %v", c.name, got, err)
		}
		var kinds []string
		for i, sent := range a.asked {
			format, _ := sent["response_format"].(map[string]any)
			kind, _ := format["type"].(string)
			kinds = append(kinds, kind)
			content := sent["messages"].([]any)[0].(map[string]any)["content"].(string)
			// The schema is in the prompt wherever it is not asked for as one.
			inPrompt := strings.Contains(content, "Answer with only one JSON object that matches this JSON Schema:\n"+string(schema))
			if inPrompt != (kind != "json_schema") || !strings.HasPrefix(content, "Judge this.") {
				t.Errorf("%s, request %d: %q", c.name, i, content)
			}
		}
		if strings.Join(kinds, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: asked for %q, want %q", c.name, kinds, c.want)
		}
		// From then on it is asked as it last took it.
		before := len(a.asked)
		if _, err := o.Ask(context.Background(), Request{Prompt: "Again.", Schema: schema}); err != nil {
			t.Fatal(err)
		}
		format, _ := a.asked[before]["response_format"].(map[string]any)
		kind, _ := format["type"].(string)
		if len(a.asked) != before+1 || kind != c.want[len(c.want)-1] {
			t.Errorf("%s: asked again for %q in %d request(s)", c.name, kind, len(a.asked)-before)
		}
		// A question with no schema has no format, however the server took one.
		if _, err := o.Ask(context.Background(), Request{Prompt: "Hello."}); err != nil || a.asked[len(a.asked)-1]["response_format"] != nil {
			t.Errorf("%s: no schema: %v, %v", c.name, a.asked[len(a.asked)-1], err)
		}
	}

	// A refusal of something else, and a refusal when there is no less to ask
	// for, is the error.
	for _, c := range []struct{ says, want string }{
		{"The model gpt-x does not exist", "the provider cheap answered 400: The model gpt-x does not exist"},
		{"response_format is not allowed here", "the provider cheap answered 400: response_format is not allowed here"},
	} {
		a := &api{reply: func(int) (int, map[string]string, string) {
			return 400, nil, `{"error":{"message":"` + c.says + `"}}`
		}}
		o := openai(t, a)
		_, err := o.Ask(context.Background(), Request{Prompt: "Judge this.", Schema: schema})
		if err == nil || err.Error() != c.want {
			t.Errorf("%q: %v", c.says, err)
		}
		if aboutFormat(c.says) && len(a.asked) != 3 || !aboutFormat(c.says) && len(a.asked) != 1 {
			t.Errorf("%q: asked %d times", c.says, len(a.asked))
		}
	}
}

// What cannot be asked, or is not answered, is said; never with the key.
func TestOpenAI_Errors(t *testing.T) {
	ctx := context.Background()
	o := &OpenAI{ID: "cheap", BaseURL: "http://127.0.0.1:1", KeyEnv: "AWKIT_TEST_KEY", Model: "m", getenv: func(string) string { return "" }}
	if _, err := o.Ask(ctx, Request{Prompt: "x"}); err == nil || err.Error() != "the provider cheap reads its key from the environment variable AWKIT_TEST_KEY, which is not set" {
		t.Errorf("no key: %v", err)
	}
	o.getenv = func(string) string { return key }
	o.Model = ""
	if _, err := o.Ask(ctx, Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "has no model") {
		t.Errorf("no model: %v", err)
	}
	o.Model = "m"
	if _, err := o.Ask(ctx, Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "the provider cheap could not be reached") {
		t.Errorf("unreachable: %v", err)
	}

	for name, c := range map[string]struct {
		status int
		body   string
		says   string
	}{
		"refused by the API":   {401, `{"error":{"message":"Incorrect API key provided: ` + key + `"}}`, "the provider cheap answered 401: Incorrect API key provided: [the key]"},
		"a body of no JSON":    {400, "bad request", "answered 400: bad request"},
		"no completion":        {200, "<html>", "is no chat completion"},
		"an error in it":       {200, `{"error":{"message":"model not found"}}`, "answered with an error: model not found"},
		"no choice":            {200, `{"choices":[]}`, "gave no answer"},
		"refused by the model": {200, `{"choices":[{"message":{"refusal":"I cannot help"},"finish_reason":"stop"}]}`, "the model refused: I cannot help"},
		"cut off":              {200, `{"choices":[{"message":{"content":"{\"lab"},"finish_reason":"length"}]}`, "cut the answer off"},
		"no text":              {200, `{"choices":[{"message":{},"finish_reason":"tool_calls"}]}`, "an answer with no text"},
	} {
		a := &api{reply: func(int) (int, map[string]string, string) { return c.status, nil, c.body }}
		o := openai(t, a)
		_, err := o.Ask(ctx, Request{Prompt: "x"})
		if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A provider that is busy, or fails on its side, is asked again, as long as
// it asks to be waited for when it says so; then it is said.
func TestOpenAI_Retries(t *testing.T) {
	var waited []time.Duration
	a := &api{reply: func(n int) (int, map[string]string, string) {
		switch n {
		case 1:
			return 429, map[string]string{"Retry-After": "3"}, `{"error":{"message":"slow down"}}`
		case 2:
			return 503, nil, "unavailable"
		}
		return 200, nil, completion("ok")
	}}
	o := openai(t, a)
	o.sleep = func(_ context.Context, d time.Duration) bool { waited = append(waited, d); return true }
	got, err := o.Ask(context.Background(), Request{Prompt: "x"})
	if err != nil || got.Text != "ok" || len(a.asked) != 3 || len(waited) != 2 || waited[0] != 3*time.Second || waited[1] != 4*time.Second {
		t.Errorf("asked %d, waited %v: %+v, %v", len(a.asked), waited, got, err)
	}
	// Busy each time: said after the retries.
	a = &api{reply: func(int) (int, map[string]string, string) { return 429, nil, `{"error":{"message":"rate limited"}}` }}
	o = openai(t, a)
	if _, err := o.Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "answered 429: rate limited") || len(a.asked) != retries+1 {
		t.Errorf("busy each time: asked %d, %v", len(a.asked), err)
	}
	// A client error is not asked again.
	a = &api{reply: func(int) (int, map[string]string, string) { return 400, nil, "bad" }}
	o = openai(t, a)
	if _, _ = o.Ask(context.Background(), Request{Prompt: "x"}); len(a.asked) != 1 {
		t.Errorf("a client error was asked again: %d", len(a.asked))
	}
	// Stopped while it waits.
	a = &api{reply: func(int) (int, map[string]string, string) { return 503, nil, "down" }}
	o = openai(t, a)
	o.sleep = func(context.Context, time.Duration) bool { return false }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.Ask(ctx, Request{Prompt: "x"}); !errors.Is(err, ErrStopped) && (err == nil || !strings.Contains(err.Error(), "stopped")) {
		t.Errorf("stopped: %v", err)
	}
	if wait("", 0) != 2*time.Second || wait("60", 1) != 4*time.Second || wait("x", 2) != 6*time.Second || wait("0", 0) != 0 {
		t.Error("the waits")
	}
}

// claudeStream is a question's events as the Claude CLI writes them
// (measured on claude 2.1.332): it thought for 3 s, wrote its answer in the
// 5 s after, and its result says 30 of its 40 output tokens were thinking.
const claudeStream = `{"type":"system","subtype":"init","model":"claude-sonnet-5-5"}
{"type":"system","subtype":"thinking_tokens","estimated_tokens":30,"estimated_tokens_delta":30}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""}]},"timestamp":"2026-12-14T11:41:46.000Z","thinking_duration_ms":3000}
{"type":"assistant","message":{"content":[{"type":"text","text":"The answer."}]},"timestamp":"2026-12-14T11:41:51.000Z"}
{"type":"result","subtype":"success","is_error":false,"result":"The answer.","duration_ms":9000,"total_cost_usd":0.0123,"usage":{"input_tokens":100,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":40,"output_tokens_details":{"thinking_tokens":30}}}
`

// The Claude CLI is asked one turn, saying what it does as it does it; what
// it cost is what its result says, as is how much of its output was
// thinking; how its time went is read from its events; what it says of a
// failure is said.
func TestClaude_Ask(t *testing.T) {
	oneShotArgs = func(model string) []string { return []string{"--print", "--model", model} }
	effortArgs = func(effort string) []string {
		if effort == "" {
			return nil
		}
		return []string{"--effort", effort}
	}
	t.Cleanup(func() { oneShotArgs, effortArgs = defaultOneShot, defaultEffort })
	var gotArgs []string
	var gotStdin string
	c := Claude{run: func(_ context.Context, args []string, stdin string) ([]byte, []byte, error) {
		gotArgs, gotStdin = args, stdin
		return []byte(claudeStream), nil, nil
	}}
	got, err := c.Ask(context.Background(), Request{Model: "sonnet", Effort: "high", Prompt: "Ask."})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(gotArgs, " ") != "--print --model sonnet --effort high --output-format stream-json --verbose" || gotStdin != "Ask." {
		t.Errorf("ran %q with %q", gotArgs, gotStdin)
	}
	if got.Text != "The answer." || got.Model != "sonnet" || got.Usage.USD != 0.0123 || got.Usage.InputTokens != 120 || got.Usage.CachedTokens != 300 || got.Usage.OutputTokens != 40 {
		t.Errorf("the answer: %+v", got)
	}
	if got.Usage.ThinkingTokens == nil || *got.Usage.ThinkingTokens != 30 {
		t.Errorf("thinking: %v", got.Usage.ThinkingTokens)
	}
	if ph := got.Phases; ph == nil || *ph.Thinking != 3000 || *ph.Writing != 5000 || *ph.Tools != 0 {
		t.Errorf("phases: %+v", ph)
	}
	// The one JSON object of an older way of asking is read the same.
	c = Claude{run: func(context.Context, []string, string) ([]byte, []byte, error) {
		return []byte(`{"type":"result","subtype":"success","result":"Old.","total_cost_usd":0.01,"usage":{"input_tokens":1,"output_tokens":2}}`), nil, nil
	}}
	if old, err := c.Ask(context.Background(), Request{Model: "haiku"}); err != nil || old.Text != "Old." || old.Usage.ThinkingTokens != nil || old.Phases != nil {
		t.Errorf("a JSON result: %+v, %v", old, err)
	}
	if c.Name() != ClaudeName {
		t.Error("its name")
	}

	for name, run := range map[string]func() ([]byte, []byte, error){
		"an error result": func() ([]byte, []byte, error) {
			return []byte(`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"too long"}`), nil, nil
		},
		"no JSON":          func() ([]byte, []byte, error) { return []byte("plain"), nil, nil },
		"a failed process": func() ([]byte, []byte, error) { return nil, []byte("not logged in"), errors.New("exit status 1") },
	} {
		c := Claude{run: func(context.Context, []string, string) ([]byte, []byte, error) { return run() }}
		_, err := c.Ask(context.Background(), Request{Model: "haiku", Prompt: "x"})
		says := map[string]string{"an error result": "ended with error_max_turns: too long", "no JSON": "did not answer with its result: plain", "a failed process": "claude failed: exit status 1: not logged in"}[name]
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c = Claude{run: func(context.Context, []string, string) ([]byte, []byte, error) { return nil, nil, errors.New("killed") }}
	if _, err := c.Ask(ctx, Request{Model: "haiku"}); !errors.Is(err, ErrStopped) {
		t.Errorf("stopped: %v", err)
	}
}

var defaultOneShot, defaultEffort = oneShotArgs, effortArgs

// The providers of a configuration are built as it gives them; a role that
// names none, or the Claude CLI's name, asks the Claude CLI; one that names
// a provider there is none of is refused.
func TestFromConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.Provider{
		"cheap": {API: config.ProviderOpenAI, BaseURL: "https://api.example.com/v1", KeyEnv: "CHEAP_KEY", Model: "gpt-small", USDPerMillion: &config.ProviderPrices{Input: 1, Output: 4, Cached: 0.5}},
		"free":  {API: config.ProviderOpenAI, BaseURL: "http://localhost:11434/v1", KeyEnv: "FREE_KEY"},
	}
	all, err := FromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cheap, _ := all["cheap"].(*OpenAI)
	if len(all) != 2 || cheap == nil || cheap.ID != "cheap" || cheap.BaseURL != "https://api.example.com/v1" || cheap.KeyEnv != "CHEAP_KEY" || cheap.Model != "gpt-small" || cheap.Prices == nil || *cheap.Prices != (Prices{Input: 1, Output: 4, Cached: 0.5}) {
		t.Errorf("cheap: %+v", all["cheap"])
	}
	if free, _ := all["free"].(*OpenAI); free == nil || free.Prices != nil || free.Model != "" {
		t.Errorf("free: %+v", all["free"])
	}
	for _, name := range []string{"", config.ClaudeProvider} {
		if p, err := Named(cfg, name); err != nil || p.Name() != ClaudeName {
			t.Errorf("%q: %v, %v", name, p, err)
		}
	}
	if p, err := Named(cfg, "cheap"); err != nil || p.Name() != "cheap" || p.(*OpenAI).Model != "gpt-small" {
		t.Errorf("cheap: %v, %v", p, err)
	}
	if _, err := Named(cfg, "nowhere"); err == nil || !strings.Contains(err.Error(), `no provider "nowhere"`) {
		t.Errorf("nowhere: %v", err)
	}
	cfg.Providers["odd"] = config.Provider{API: "anthropic"}
	if _, err := FromConfig(cfg); err == nil || !strings.Contains(err.Error(), "providers.odd.api") {
		t.Errorf("an API awkit does not speak: %v", err)
	}
}

// agy is asked one question with awkit's agy folder, the agent with no
// tools (with finish for a schema), the prompt as one message on standard
// input, in an empty folder of its own, the hook's policy in its
// environment; the answer is the result's (the structured one for a schema),
// its conversation not kept; what went wrong is said (design.md §5.5, 5.2).
func TestAgy_Ask(t *testing.T) {
	folder := t.TempDir()
	var gotDir string
	var gotArgs []string
	var gotStdin []byte
	var gotEnv []string
	result := `{"event":"init","conversation_id":"9af3a302-6e3e"}` + "\n" +
		`{"event":"result","result":{"conversation_id":"9af3a302-6e3e","status":"SUCCESS","response":"{\"n\":1}\n","structured_output":{"n":1},"num_turns":1,"usage":{"input_tokens":400,"output_tokens":20,"cache_read_tokens":10}}}` + "\n"
	brain := filepath.Join(folder, "antigravity-cli", "brain", "9af3a302-6e3e")
	if err := os.MkdirAll(brain, 0o755); err != nil {
		t.Fatal(err)
	}
	var prepared, hook string
	a := Agy{
		run: func(_ context.Context, dir string, args []string, stdin []byte, env []string) ([]byte, []byte, error) {
			gotDir, gotArgs, gotStdin, gotEnv = dir, args, stdin, env
			return []byte(result), nil, nil
		},
		folder:  func() (string, error) { return folder, nil },
		prepare: func(dir, awkit string) error { prepared, hook = dir, awkit; return nil },
		missing: func() []string { return nil },
	}
	// The folder's hook checks the calls with this awkit.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ans, err := a.Ask(context.Background(), Request{Model: "gemini-4-neon-high", Effort: "low", Prompt: "Judge this.", Schema: json.RawMessage(`{ "type": "object" }`)})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != `{"n":1}` || ans.Model != "gemini-4-neon-high" || ans.Usage.InputTokens != 400 || ans.Usage.CachedTokens != 10 || ans.Usage.OutputTokens != 20 || ans.Usage.USD != 0 {
		t.Errorf("the answer: %+v", ans)
	}
	want := []string{"--gemini_dir", folder, "--input-format", "stream-json", "--output-format", "stream-json", "--agent", "awk-none-json", "--model", "gemini-4-neon-high", "--effort", "low", "--json-schema", `{"type":"object"}`}
	if strings.Join(gotArgs, "|") != strings.Join(want, "|") || prepared != folder || hook != self {
		t.Errorf("args %q, prepared %q with %q", gotArgs, prepared, hook)
	}
	if !strings.Contains(string(gotStdin), `"content":"Judge this."`) || !strings.HasPrefix(filepath.Base(gotDir), "awkit-agy-") {
		t.Errorf("stdin %q, dir %s", gotStdin, gotDir)
	}
	if _, err := os.Stat(gotDir); !os.IsNotExist(err) {
		t.Error("the question's folder is left")
	}
	if !slicesContains(gotEnv, "AWKIT_GUARD_ROLE=implementer") {
		t.Errorf("env lacks the policy")
	}
	if _, err := os.Stat(brain); !os.IsNotExist(err) {
		t.Error("the conversation is kept")
	}
	if a.Name() != AgyName {
		t.Error("its name")
	}
	// A question with no schema: the response, and the agent without finish.
	result = `{"event":"result","result":{"status":"SUCCESS","response":"plain words"}}`
	if ans, err := a.Ask(context.Background(), Request{Prompt: "x"}); err != nil || ans.Text != "plain words" || gotArgs[7] != "awk-none" || slicesContains(gotArgs, "--model") {
		t.Errorf("no schema: %+v, %v, %q", ans, err, gotArgs)
	}

	for _, c := range []struct {
		why     string
		stdout  string
		runErr  error
		missing []string
		says    string
	}{
		{"an error result", `{"event":"result","result":{"status":"ERROR","error":"authentication required"}}`, errors.New("exit status 1"), nil, "agy ended with ERROR: authentication required"},
		{"no result", "Error: secret keyring is locked", errors.New("exit status 3"), nil, "agy failed: exit status 3: Error: secret keyring is locked"},
		{"no result, no failure", "nothing", nil, nil, "agy did not answer with its result: nothing"},
		{"an agy that lacks an option", "", nil, []string{"--gemini_dir"}, "it lacks --gemini_dir): update agy"},
	} {
		b := a
		b.run = func(context.Context, string, []string, []byte, []string) ([]byte, []byte, error) {
			return []byte(c.stdout), nil, c.runErr
		}
		b.missing = func() []string { return c.missing }
		if _, err := b.Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.why, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Ask(ctx, Request{Prompt: "x"}); !errors.Is(err, ErrStopped) {
		t.Errorf("stopped: %v", err)
	}
	if _, err := a.Ask(context.Background(), Request{Prompt: "x", Schema: json.RawMessage("{no")}); err == nil || !strings.Contains(err.Error(), "the answer's schema is no JSON") {
		t.Errorf("a schema that is no JSON: %v", err)
	}
	// The name agy is the agy CLI.
	if p, err := Named(config.Default(), "agy"); err != nil || p.Name() != AgyName {
		t.Errorf("Named(agy): %v, %v", p, err)
	}
}

func slicesContains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}
