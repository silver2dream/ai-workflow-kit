package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/codexcli"
)

// CodexName is the name of the Codex CLI as a provider.
const CodexName = "codex"

// Codex is the Codex CLI on this computer, asked one question on this
// computer's login: one `codex exec` that asks nothing (-a never), keeps no
// session, reads neither the person's configuration nor their command rules
// (but where their login is kept), in a read-only sandbox, in an empty
// folder of its own (none of a project's instructions). It reports no cost.
type Codex struct {
	// run runs the CLI in a folder with its arguments and the prompt on its
	// standard input; nil is the codex on the PATH.
	run func(ctx context.Context, dir string, args []string, stdin string) (stdout, stderr []byte, err error)
	now func() time.Time
	// help is what this codex supports, home the folder of the person's
	// Codex: package codexcli's when nil.
	help func() string
	home func() string
}

func (Codex) Name() string { return CodexName }

// Ready says whether the codex CLI is on this computer; one a test runs is.
func (c Codex) Ready() error {
	if c.run != nil {
		return nil
	}
	return onPath(codexcli.Program, "codex")
}

// Ask runs one `codex exec` with the prompt on its standard input.
func (c Codex) Ask(ctx context.Context, req Request) (Answer, error) {
	run, now, help, home := c.run, c.now, c.help, c.home
	if run == nil {
		if err := c.Ready(); err != nil {
			return Answer{}, err
		}
		run = runCodex
	}
	if now == nil {
		now = time.Now
	}
	if help == nil {
		help = codexcli.Help
	}
	if home == nil {
		home = codexcli.Home
	}
	supports := func(option string) bool { return strings.Contains(help(), option) }
	var missing []string
	for _, option := range []string{"--ask-for-approval", "--sandbox", "--ignore-user-config"} {
		if !supports(option) {
			missing = append(missing, option)
		}
	}
	if len(missing) > 0 {
		return Answer{}, fmt.Errorf("this codex cannot be asked as awkit asks it (it lacks %s): update Codex", strings.Join(missing, ", "))
	}
	if req.Effort != "" && !codexcli.ValidEffort(req.Effort) {
		return Answer{}, fmt.Errorf("effort %q is not one codex takes (%s)", req.Effort, codexcli.EffortHint)
	}
	// Where the person keeps Codex's login: the one thing of their
	// configuration the question reads.
	store, _, err := codexcli.CredentialStore(home())
	if err != nil {
		return Answer{}, err
	}
	work, err := os.MkdirTemp("", "awkit-codex-")
	if err != nil {
		return Answer{}, err
	}
	defer os.RemoveAll(work)

	args := []string{"-a", "never", "exec"}
	for _, option := range []string{"--ephemeral", "--ignore-rules", "--skip-git-repo-check"} {
		if supports(option) {
			args = append(args, option)
		}
	}
	args = append(args, "--ignore-user-config", "--sandbox", "read-only")
	if store != "" {
		args = append(args, "-c", `cli_auth_credentials_store="`+store+`"`)
	}
	if supports("--json") {
		args = append(args, "--json")
	}
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	if req.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+req.Effort)
	}
	last := filepath.Join(work, "last-message.txt")
	if supports("--output-last-message") {
		args = append(args, "-o", last)
	}
	prompt := req.Prompt
	if len(req.Schema) > 0 {
		var schema bytes.Buffer
		if err := json.Compact(&schema, req.Schema); err != nil {
			return Answer{}, fmt.Errorf("the answer's schema is no JSON: %w", err)
		}
		if supports("--output-schema") {
			file := filepath.Join(work, "schema.json")
			if err := os.WriteFile(file, schema.Bytes(), 0o600); err != nil {
				return Answer{}, err
			}
			args = append(args, "--output-schema", file)
		} else {
			prompt += "\n\nAnswer with only a JSON value that matches this JSON Schema:\n" + schema.String()
		}
	}
	// The prompt comes on standard input ("-").
	args = append(args, "-")

	started := now()
	stdout, stderr, err := run(ctx, work, args, prompt)
	took := now().Sub(started)
	if ctx.Err() != nil {
		return Answer{Took: took}, stopped(ctx)
	}
	r := codexcli.ReadEvents(stdout)
	text := r.Text
	if data, rerr := os.ReadFile(last); rerr == nil && len(bytes.TrimSpace(data)) > 0 {
		text = strings.TrimSpace(string(data))
	}
	ans := Answer{
		Text: text, Model: req.Model, Took: took,
		Usage: Usage{InputTokens: r.Usage.InputTokens, CachedTokens: r.Usage.CachedTokens, OutputTokens: r.Usage.OutputTokens},
	}
	if r.Usage.Turns > 0 {
		ans.Usage.ThinkingTokens = thinking(r.Usage.Thinking)
	}
	switch {
	case len(r.Failed) > 0:
		return ans, fmt.Errorf("codex ended with %s", strings.Join(r.Failed, "; "))
	case err != nil:
		return ans, fmt.Errorf("codex failed: %w: %s", err, said(stdout, stderr))
	case text == "":
		return ans, fmt.Errorf("codex did not answer: %s", said(stdout, stderr))
	}
	return ans, nil
}

func runCodex(ctx context.Context, dir string, args []string, stdin string) ([]byte, []byte, error) {
	return runProgram(ctx, codexcli.Program, dir, args, []byte(stdin), nil)
}
