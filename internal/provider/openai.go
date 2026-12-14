package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// APIOpenAI is the API of an OpenAI provider: Chat Completions, which OpenAI
// itself and many others speak (Gemini's and DeepSeek's compatible
// endpoints, OpenRouter, a local Ollama or vLLM).
const APIOpenAI = "openai"

// APIs are the APIs a provider may speak.
var APIs = []string{APIOpenAI}

// Prices are what a provider charges, in dollars a million tokens.
type Prices struct {
	Input  float64
	Output float64
	// Cached is the price of input read from its cache; 0 is Input's.
	Cached float64
}

// cost is what a question's tokens cost at the prices.
func (p *Prices) cost(u Usage) float64 {
	if p == nil {
		return 0
	}
	cached := p.Cached
	if cached == 0 {
		cached = p.Input
	}
	return (float64(u.InputTokens)*p.Input + float64(u.CachedTokens)*cached + float64(u.OutputTokens)*p.Output) / 1e6
}

// OpenAI is a provider that speaks the OpenAI Chat Completions API. Its key
// is read from an environment variable, each time it is asked: it is never
// kept, logged or said in an error.
type OpenAI struct {
	ID      string
	BaseURL string
	// KeyEnv names the environment variable that holds the key.
	KeyEnv string
	// Model is the model of a request that names none.
	Model string
	// Prices, when set, say what a question costs.
	Prices *Prices
	// Client asks; nil is one with no timeout of its own (the context's).
	Client *http.Client
	getenv func(string) string
	now    func() time.Time
	sleep  func(context.Context, time.Duration) bool
	// format is how the answer's shape is asked for: less of it once the
	// server refused more (formatSchema, formatObject, formatNone).
	format atomic.Int32
}

func (o *OpenAI) Name() string { return o.ID }

// maxAnswer is the most of an answer's body read.
const maxAnswer = 8 << 20

// retries is how often a question the provider was too busy for, or failed
// at on its side, is asked again.
const retries = 2

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model           string          `json:"model"`
	Messages        []chatMessage   `json:"messages"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	ResponseFormat  *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type       string      `json:"type"`
	JSONSchema *jsonSchema `json:"json_schema,omitempty"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
			Refusal string  `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens *int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *apiError `json:"error"`
}

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

// Ready says whether the key the provider sends is set (it is not read out).
func (o *OpenAI) Ready() error {
	getenv := o.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if strings.TrimSpace(getenv(o.KeyEnv)) == "" {
		return fmt.Errorf("the provider %s reads its key from the environment variable %s, which is not set", o.ID, o.KeyEnv)
	}
	return nil
}

// Ask asks for a chat completion of one user message: the prompt.
func (o *OpenAI) Ask(ctx context.Context, req Request) (Answer, error) {
	getenv, now, sleep := o.getenv, o.now, o.sleep
	if getenv == nil {
		getenv = os.Getenv
	}
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepFor
	}
	key := strings.TrimSpace(getenv(o.KeyEnv))
	if key == "" {
		return Answer{}, fmt.Errorf("the provider %s reads its key from the environment variable %s, which is not set", o.ID, o.KeyEnv)
	}
	model := req.Model
	if model == "" {
		model = o.Model
	}
	if model == "" {
		return Answer{}, fmt.Errorf("the provider %s has no model: name one where it is used, or its model in providers.%s", o.ID, o.ID)
	}
	url := strings.TrimSuffix(o.BaseURL, "/") + "/chat/completions"
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}

	started := now()
	format := formatSchema
	if len(req.Schema) > 0 {
		format = o.format.Load()
	}
	data, err := chatBody(model, req, format)
	if err != nil {
		return Answer{}, err
	}
	for try := 0; ; try++ {
		hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			return Answer{}, fmt.Errorf("the provider %s cannot be asked: %w", o.ID, err)
		}
		hreq.Header.Set("Content-Type", "application/json")
		hreq.Header.Set("Authorization", "Bearer "+key)
		resp, err := client.Do(hreq)
		if err != nil {
			if ctx.Err() != nil {
				return Answer{Took: now().Sub(started)}, stopped(ctx)
			}
			// What a client says of a failed request names its address, not
			// its headers: the key is in none of it.
			return Answer{Took: now().Sub(started)}, fmt.Errorf("the provider %s could not be reached: %w", o.ID, err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
		resp.Body.Close()
		if ctx.Err() != nil {
			return Answer{Took: now().Sub(started)}, stopped(ctx)
		}
		if rerr != nil {
			return Answer{Took: now().Sub(started)}, fmt.Errorf("the provider %s's answer could not be read: %w", o.ID, rerr)
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			if try < retries {
				if !sleep(ctx, wait(resp.Header.Get("Retry-After"), try)) {
					return Answer{Took: now().Sub(started)}, stopped(ctx)
				}
				continue
			}
		}
		took := now().Sub(started)
		if resp.StatusCode/100 != 2 {
			said := apiSaid(raw, key)
			// A server that does not take the answer's format is asked again
			// with less of it, the schema written into the prompt; it is
			// asked so from then on.
			if len(req.Schema) > 0 && format < formatNone && resp.StatusCode == http.StatusBadRequest && aboutFormat(said) {
				format++
				o.format.Store(format)
				if data, err = chatBody(model, req, format); err != nil {
					return Answer{Took: took}, err
				}
				try--
				continue
			}
			return Answer{Took: took}, fmt.Errorf("the provider %s answered %d: %s", o.ID, resp.StatusCode, said)
		}
		return o.answer(raw, key, took)
	}
}

// The ways the answer's shape is asked for, from the most a server may take
// to the least: a strict JSON schema; a JSON object, the schema in the
// prompt; the schema in the prompt alone. awkit checks the answer against
// the schema whichever it was.
const (
	formatSchema int32 = iota
	formatObject
	formatNone
)

// chatBody is a request of one user message, the prompt, with the answer's
// shape asked for as format says.
func chatBody(model string, req Request, format int32) ([]byte, error) {
	prompt := req.Prompt
	body := chatRequest{Model: model, ReasoningEffort: req.Effort}
	if len(req.Schema) > 0 {
		switch format {
		case formatSchema:
			body.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: &jsonSchema{Name: "answer", Schema: req.Schema, Strict: true}}
		case formatObject:
			body.ResponseFormat = &responseFormat{Type: "json_object"}
		}
		if format != formatSchema {
			prompt += "\n\nAnswer with only one JSON object that matches this JSON Schema:\n" + string(req.Schema)
		}
	}
	body.Messages = []chatMessage{{Role: "user", Content: prompt}}
	return json.Marshal(body)
}

// aboutFormat says whether what a server said of a request it refused is of
// the answer's format.
func aboutFormat(said string) bool {
	said = strings.ToLower(said)
	return strings.Contains(said, "response_format") || strings.Contains(said, "json_schema") || strings.Contains(said, "json_object") || strings.Contains(said, "response format")
}

// answer reads a completion.
func (o *OpenAI) answer(raw []byte, key string, took time.Duration) (Answer, error) {
	var r chatResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return Answer{Took: took}, fmt.Errorf("the provider %s's answer is no chat completion: %s", o.ID, apiSaid(raw, key))
	}
	// The prompt's tokens count those read from the cache: they are told
	// apart, as the Claude CLI tells them.
	cached := r.Usage.PromptTokensDetails.CachedTokens
	a := Answer{Model: r.Model, Took: took, Usage: Usage{
		InputTokens: r.Usage.PromptTokens - cached, OutputTokens: r.Usage.CompletionTokens, CachedTokens: cached,
	}}
	if d := r.Usage.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
		a.Usage.ThinkingTokens = thinking(*d.ReasoningTokens)
	}
	a.Usage.USD = o.Prices.cost(a.Usage)
	if r.Error != nil {
		return a, fmt.Errorf("the provider %s answered with an error: %s", o.ID, redact(r.Error.Message, key))
	}
	if len(r.Choices) == 0 {
		return a, fmt.Errorf("the provider %s gave no answer", o.ID)
	}
	c := r.Choices[0]
	switch {
	case c.Message.Refusal != "":
		return a, fmt.Errorf("the model refused: %s", redact(c.Message.Refusal, key))
	case c.FinishReason == "length":
		return a, fmt.Errorf("the provider %s cut the answer off at its length limit", o.ID)
	case c.Message.Content == nil:
		return a, fmt.Errorf("the provider %s gave an answer with no text (it ended %q)", o.ID, c.FinishReason)
	}
	a.Text = *c.Message.Content
	return a, nil
}

// apiSaid is what an API said of an error, for a person: its message, or the
// start of its body; never the key.
func apiSaid(raw []byte, key string) string {
	var r struct {
		Error *apiError `json:"error"`
	}
	text := ""
	if json.Unmarshal(raw, &r) == nil && r.Error != nil && r.Error.Message != "" {
		text = r.Error.Message
	} else {
		text = strings.TrimSpace(string(raw))
	}
	if rs := []rune(text); len(rs) > 300 {
		text = string(rs[:300]) + "…"
	}
	if text == "" {
		text = "nothing"
	}
	return redact(text, key)
}

// redact takes a key out of what a provider said: one that echoes the
// request does not have it said again.
func redact(text, key string) string {
	if key == "" {
		return text
	}
	return strings.ReplaceAll(text, key, "[the key]")
}

// wait is how long to wait before a question is asked again: what the
// provider asked for, when it is a few seconds, else a little longer each
// time.
func wait(retryAfter string, try int) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && s >= 0 && s <= 30 {
		return time.Duration(s) * time.Second
	}
	return time.Duration(2*(try+1)) * time.Second
}

// sleepFor waits for d, and says false when the context ended first.
func sleepFor(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Reach says whether the provider answers with its key, asking no model:
// the list of its models (GET <base_url>/models). nil is a list. An API that
// has no such list (404) is reached all the same.
func (o *OpenAI) Reach(ctx context.Context) error {
	getenv := o.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	key := strings.TrimSpace(getenv(o.KeyEnv))
	if key == "" {
		return fmt.Errorf("the environment variable %s, which it reads its key from, is not set", o.KeyEnv)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(o.BaseURL, "/")+"/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s cannot be reached: %w", o.BaseURL, err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	switch {
	case resp.StatusCode/100 == 2, resp.StatusCode == http.StatusNotFound:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("it refused the key in %s (%d): %s", o.KeyEnv, resp.StatusCode, apiSaid(raw, key))
	}
	return fmt.Errorf("it answered %d: %s", resp.StatusCode, apiSaid(raw, key))
}
