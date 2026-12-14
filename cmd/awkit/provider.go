package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

func usageProvider() {
	fmt.Fprint(os.Stderr, `The providers this project may ask one-shot questions of (design.md §5.5):
the Claude CLI, the agy CLI and the Codex CLI on this computer, and the
APIs of other vendors in providers of .ai/config.yaml

Usage:
  awkit provider                         The providers, and what uses each (asks no model)
  awkit provider try <name> [options]    Ask one a fixed question, to see its key,
                                         its address and its model work

Options of try:
  --model <name>    the model to ask (the provider's own model unless said)
  --prompt <text>   the question (a fixed one unless said)

A provider is named as the configuration names it; claude is the Claude CLI,
agy the agy CLI and codex the Codex CLI (each on its own model unless --model
says another).
What try asks costs what one short question costs. It writes no event; the
call is on the record of model calls, as every one is (awkit calls).
`)
}

// providerPrompt is the question try asks unless it is given one.
const providerPrompt = `Answer with only the word "ready".`

// providerNow is the clock try reads. Replaced in tests.
var providerNow = time.Now

// providerNamed gives the provider of a name. Replaced in tests.
var providerNamed = provider.Named

func cmdProvider(args []string) int {
	return runProvider(args, os.Stdout, os.Stderr)
}

func runProvider(args []string, stdout, stderr io.Writer) int {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("provider", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageProvider
	model := fs.String("model", "", "")
	prompt := fs.String("prompt", providerPrompt, "")
	name := ""
	if what == "try" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "awkit provider: %q is one argument too many\n", fs.Arg(0))
		return 2
	}
	cfg, err := config.Load(".")
	if err != nil {
		fmt.Fprintf(stderr, "awkit provider: %v\n", err)
		return 1
	}
	switch what {
	case "", "list":
		if *model != "" || *prompt != providerPrompt {
			fmt.Fprintln(stderr, "awkit provider: --model and --prompt go with try")
			return 2
		}
		return listProviders(cfg, stdout)
	case "try":
		if name == "" {
			fmt.Fprintln(stderr, "awkit provider try: name the provider to ask (claude, agy, codex, or one of providers)")
			return 2
		}
		return tryProvider(cfg, name, *model, *prompt, stdout, stderr)
	}
	fmt.Fprintf(stderr, "awkit provider: there is no %q (try)\n", what)
	return 2
}

func listProviders(cfg *config.Config, stdout io.Writer) int {
	fmt.Fprintln(stdout, "claude    the Claude CLI on this computer")
	fmt.Fprintln(stdout, "agy       the agy CLI on this computer (Google Antigravity, Gemini's models)")
	fmt.Fprintln(stdout, "codex     the Codex CLI on this computer (OpenAI's models)")
	names := make([]string, 0, len(cfg.Providers))
	for n := range cfg.Providers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := cfg.Providers[n]
		model := p.Model
		if model == "" {
			model = "no model of its own"
		}
		key := "its key in " + p.KeyEnv
		if strings.TrimSpace(os.Getenv(p.KeyEnv)) == "" {
			key = p.KeyEnv + " is not set"
		}
		fmt.Fprintf(stdout, "%-9s %s API at %s, %s; %s\n", n, p.API, p.BaseURL, model, key)
	}
	var used []string
	if b := cfg.Agents.Judge.Backend; cfg.IsProvider(b) || b == config.AgyProvider {
		used = append(used, "the judge asks "+b)
	}
	if b := cfg.Agents.Triage.Backend; cfg.IsProvider(b) || b == config.AgyProvider {
		used = append(used, "the triage asks "+b)
	}
	if b := cfg.Agents.Interpreter.Backend; cfg.IsProvider(b) || b == config.AgyProvider {
		used = append(used, "the interpreter asks "+b)
	}
	if d := cfg.Lessons.Distiller.Provider; cfg.IsProvider(d) || d == config.AgyProvider || d == config.CodexProvider {
		used = append(used, "the distiller asks "+d)
	}
	if len(used) > 0 {
		fmt.Fprintln(stdout, "\n"+strings.Join(used, "; ")+".")
	}
	if len(names) == 0 {
		fmt.Fprintln(stdout, "\nNo provider of another vendor: providers in .ai/config.yaml adds one.")
	}
	return 0
}

func tryProvider(cfg *config.Config, name, model, prompt string, stdout, stderr io.Writer) int {
	p, err := providerNamed(cfg, name)
	if err != nil {
		fmt.Fprintf(stderr, "awkit provider try: %v\n", err)
		return 1
	}
	if model == "" && name == config.ClaudeProvider {
		model = "haiku"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ctx = commandCalls(ctx, calls.SourceTry)
	started := providerNow()
	ans, err := calls.Ask(ctx, p, provider.Request{Model: model, Prompt: prompt})
	took := providerNow().Sub(started).Round(100 * time.Millisecond)
	if err != nil {
		fmt.Fprintf(stderr, "awkit provider try: %v\n", err)
		return 1
	}
	text := strings.TrimSpace(ans.Text)
	if r := []rune(text); len(r) > 500 {
		text = string(r[:500]) + "…"
	}
	asked := ans.Model
	if asked == "" {
		asked = model
	}
	if asked == "" {
		asked = "its own model"
	}
	cost := "the cost is not known (providers." + name + ".usd_per_million)"
	switch {
	case ans.Usage.USD >= 0.0001:
		cost = fmt.Sprintf("$%.4f", ans.Usage.USD)
	case ans.Usage.USD > 0:
		// A short question costs less than the four places show.
		cost = "under $0.0001"
	case name == config.ClaudeProvider:
		cost = "$0.0000"
	case name == config.AgyProvider:
		cost = "agy reports no cost"
	case name == config.CodexProvider:
		cost = "codex reports no cost"
	}
	fmt.Fprintf(stdout, "%s answered on %s, in %s:\n\n%s\n\n%d tokens in (%d from its cache), %d out; %s\n",
		name, asked, took, text, ans.Usage.InputTokens+ans.Usage.CachedTokens, ans.Usage.CachedTokens, ans.Usage.OutputTokens, cost)
	return 0
}

// commandCalls says the model calls a command makes are of the project it
// runs in, and what for: they are recorded there as every call is (package
// calls).
func commandCalls(ctx context.Context, source string) context.Context {
	if root, err := resolveGitRoot(); err == nil {
		ctx = calls.In(ctx, root)
	}
	return calls.With(ctx, calls.For{Source: source})
}
