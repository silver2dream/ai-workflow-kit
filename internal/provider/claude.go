package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
)

// ClaudeName is the name of the Claude CLI as a provider.
const ClaudeName = "claude"

// Claude is the Claude CLI on this computer, asked one turn with no tools and
// none of the project's own settings (package claudecli). It reports what a
// question cost.
type Claude struct {
	// run runs the CLI with its arguments and the prompt on its standard
	// input; nil is the claude on the PATH.
	run func(ctx context.Context, args []string, stdin string) (stdout, stderr []byte, err error)
	now func() time.Time
}

func (Claude) Name() string { return ClaudeName }

// The flags of a question, as package claudecli makes them: variables, so a
// test sees what the CLI is given without a CLI to ask.
var (
	oneShotArgs = claudecli.OneShotArgs
	effortArgs  = claudecli.EffortArgs
)

// ClaudeArgs are the arguments of one question: a single turn on the model,
// with its effort when it has one, answered as the CLI's JSON result.
func ClaudeArgs(model, effort string) []string {
	args := append(oneShotArgs(model), effortArgs(effort)...)
	return append(args, "--output-format", "json")
}

// claudeResult is the part of the CLI's JSON result a question reads.
type claudeResult struct {
	Type         string  `json:"type"`
	Subtype      string  `json:"subtype"`
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Usage        struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// Ask runs one `claude --print` with the prompt on its standard input. A
// schema is not given to the CLI: the caller checks the answer.
func (c Claude) Ask(ctx context.Context, req Request) (Answer, error) {
	run, now := c.run, c.now
	if run == nil {
		if _, err := exec.LookPath("claude"); err != nil {
			return Answer{}, errors.New("the claude CLI is not on the PATH")
		}
		run = runCLI
	}
	if now == nil {
		now = time.Now
	}
	started := now()
	stdout, stderr, err := run(ctx, ClaudeArgs(req.Model, req.Effort), req.Prompt)
	took := now().Sub(started)
	if ctx.Err() != nil {
		return Answer{Took: took}, stopped(ctx)
	}
	var r claudeResult
	if jerr := json.Unmarshal(stdout, &r); jerr != nil || r.Type != "result" {
		if err != nil {
			return Answer{Took: took}, fmt.Errorf("claude failed: %w: %s", err, said(stdout, stderr))
		}
		return Answer{Took: took}, fmt.Errorf("the claude CLI did not answer with its JSON result: %s", said(stdout, stderr))
	}
	a := Answer{
		Text: r.Result, Model: req.Model, Took: took,
		Usage: Usage{
			InputTokens: r.Usage.InputTokens + r.Usage.CacheCreationTokens, CachedTokens: r.Usage.CacheReadTokens,
			OutputTokens: r.Usage.OutputTokens, USD: r.TotalCostUSD,
		},
	}
	if r.IsError || (r.Subtype != "" && r.Subtype != "success") {
		return a, fmt.Errorf("the claude CLI ended with %s: %s", r.Subtype, strings.TrimSpace(r.Result))
	}
	if err != nil {
		return a, fmt.Errorf("claude failed: %w: %s", err, said(stdout, stderr))
	}
	return a, nil
}

func runCLI(ctx context.Context, args []string, stdin string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// said is the start of what a program said, for an error about it.
func said(stdout, stderr []byte) string {
	text := strings.TrimSpace(string(stderr))
	if text == "" {
		text = strings.TrimSpace(string(stdout))
	}
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	if text == "" {
		return "nothing"
	}
	return text
}
