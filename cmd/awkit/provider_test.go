package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// tried stands in for a provider: it answers with its answer or its error.
type tried struct {
	asked []provider.Request
	ans   provider.Answer
	err   error
}

func (t *tried) Name() string { return "cheap" }

func (t *tried) Ask(_ context.Context, req provider.Request) (provider.Answer, error) {
	t.asked = append(t.asked, req)
	return t.ans, t.err
}

// inProviderProject makes a project whose configuration has a provider the
// judge and the distiller use, and works in it.
func inProviderProject(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	data := "version: \"1.3\"\nproject: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root, language: go}]\ngit: {integration_branch: develop}\n" +
		"providers:\n  cheap: {api: openai, base_url: \"https://api.example.com/v1\", key_env: AWKIT_TEST_CHEAP_KEY, model: gpt-small}\n" +
		"agents: {judge: {backend: cheap}}\nlessons: {distiller: {provider: cheap, model: gpt-big}}\n"
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ai", "config.yaml"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
}

// The list says every provider, where its key is read from, and what uses
// it; asks no model.
func TestCmdProvider_List(t *testing.T) {
	inProviderProject(t)
	var out, errOut bytes.Buffer
	if code := runProvider(nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"claude    the Claude CLI on this computer",
		"agy       the agy CLI on this computer (Google Antigravity, Gemini's models)",
		"codex     the Codex CLI on this computer (OpenAI's models)",
		"cheap     openai API at https://api.example.com/v1, gpt-small; AWKIT_TEST_CHEAP_KEY is not set",
		"the judge asks cheap; the distiller asks cheap.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the list has no %q:\n%s", want, got)
		}
	}
	t.Setenv("AWKIT_TEST_CHEAP_KEY", "sk-the-key")
	out.Reset()
	runProvider([]string{"list"}, &out, &errOut)
	if !strings.Contains(out.String(), "gpt-small; its key in AWKIT_TEST_CHEAP_KEY") || strings.Contains(out.String(), "sk-the-key") {
		t.Errorf("with its key set:\n%s", out.String())
	}
	if code := runProvider([]string{"--model", "x"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "--model and --prompt go with try") {
		t.Errorf("an option of try: %d %s", code, errOut.String())
	}
	// The judge and the distiller on agy, this computer's CLI, are said as
	// they are on a provider (design.md §5.5, 5.2).
	data, err := os.ReadFile(filepath.Join(".ai", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	onAgy := strings.Replace(strings.Replace(string(data), "judge: {backend: cheap}", "judge: {backend: agy}", 1), "provider: cheap, model: gpt-big", "provider: agy", 1)
	if err := os.WriteFile(filepath.Join(".ai", "config.yaml"), []byte(onAgy), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runProvider(nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "the judge asks agy; the distiller asks agy.") {
		t.Errorf("on agy: %d\n%s%s", code, out.String(), errOut.String())
	}
	// The triage is a role that may ask one.
	triaged := strings.Replace(string(data), "judge: {backend: cheap}", "judge: {backend: cheap}, triage: {backend: cheap}", 1)
	if triaged == string(data) {
		t.Fatal("the project's file names its judge another way")
	}
	if err := os.WriteFile(filepath.Join(".ai", "config.yaml"), []byte(triaged), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runProvider(nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "the judge asks cheap; the triage asks cheap; the distiller asks cheap.") {
		t.Errorf("a triage on a provider: %d\n%s%s", code, out.String(), errOut.String())
	}
	// So is the interpreter.
	read := strings.Replace(triaged, "triage: {backend: cheap}", "triage: {backend: cheap}, interpreter: {backend: cheap}", 1)
	if err := os.WriteFile(filepath.Join(".ai", "config.yaml"), []byte(read), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runProvider(nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "the judge asks cheap; the triage asks cheap; the interpreter asks cheap; the distiller asks cheap.") {
		t.Errorf("an interpreter on a provider: %d\n%s%s", code, out.String(), errOut.String())
	}
}

// Try asks the provider named a fixed question, or the one given, and says
// what it answered, on what model, in how long, and what it took and cost.
func TestCmdProvider_Try(t *testing.T) {
	inProviderProject(t)
	stand := &tried{ans: provider.Answer{Text: "  ready\n", Model: "gpt-small-2026", Usage: provider.Usage{InputTokens: 20, CachedTokens: 4, OutputTokens: 2, USD: 0.00012}}}
	named, now := providerNamed, providerNow
	t.Cleanup(func() { providerNamed, providerNow = named, now })
	var names []string
	providerNamed = func(cfg *config.Config, name string) (provider.Provider, error) {
		names = append(names, name)
		if name == "nowhere" {
			return nil, errors.New(`no provider "nowhere"`)
		}
		return stand, nil
	}
	tick := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	providerNow = func() time.Time { tick = tick.Add(1300 * time.Millisecond); return tick }

	var out, errOut bytes.Buffer
	if code := runProvider([]string{"try", "cheap"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if want := "cheap answered on gpt-small-2026, in 1.3s:\n\nready\n\n24 tokens in (4 from its cache), 2 out; $0.0001\n"; out.String() != want {
		t.Errorf("said:\n%q\nwant\n%q", out.String(), want)
	}
	if len(stand.asked) != 1 || stand.asked[0].Prompt != providerPrompt || stand.asked[0].Model != "" {
		t.Errorf("asked: %+v", stand.asked)
	}
	// A cost under what four places show is said to be.
	out.Reset()
	stand.ans.Usage.USD = 0.00004
	runProvider([]string{"try", "cheap"}, &out, &errOut)
	if !strings.HasSuffix(out.String(), "24 tokens in (4 from its cache), 2 out; under $0.0001\n") {
		t.Errorf("a cost under $0.0001:\n%s", out.String())
	}
	out.Reset()
	stand.ans.Usage.USD = 0
	runProvider([]string{"try", "cheap", "--model", "gpt-big", "--prompt", "Say hi."}, &out, &errOut)
	if last := stand.asked[len(stand.asked)-1]; last.Model != "gpt-big" || last.Prompt != "Say hi." || !strings.Contains(out.String(), "the cost is not known (providers.cheap.usd_per_million)") {
		t.Errorf("a model and a prompt: %+v\n%s", last, out.String())
	}
	// The Claude CLI is asked on haiku unless told otherwise.
	runProvider([]string{"try", "claude"}, &out, &errOut)
	if last := stand.asked[len(stand.asked)-1]; last.Model != "haiku" || names[len(names)-1] != "claude" {
		t.Errorf("the Claude CLI: %+v", last)
	}
	// agy, on its own model, reports no cost: it is said so, not asked for
	// prices it has no key of.
	out.Reset()
	runProvider([]string{"try", "agy"}, &out, &errOut)
	if last := stand.asked[len(stand.asked)-1]; last.Model != "" || names[len(names)-1] != "agy" || !strings.HasPrefix(out.String(), "agy answered on ") || !strings.HasSuffix(out.String(), "; agy reports no cost\n") {
		t.Errorf("agy: %+v\n%s", last, out.String())
	}
	// And so Codex.
	out.Reset()
	runProvider([]string{"try", "codex"}, &out, &errOut)
	if last := stand.asked[len(stand.asked)-1]; last.Model != "" || names[len(names)-1] != "codex" || !strings.HasPrefix(out.String(), "codex answered on ") || !strings.HasSuffix(out.String(), "; codex reports no cost\n") {
		t.Errorf("codex: %+v\n%s", last, out.String())
	}

	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"try"}, 2, "name the provider to ask"},
		{[]string{"try", "nowhere"}, 1, `awkit provider try: no provider "nowhere"`},
		{[]string{"try", "cheap", "extra"}, 2, `"extra" is one argument too many`},
		{[]string{"ask"}, 2, `there is no "ask"`},
	} {
		errOut.Reset()
		if code := runProvider(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.says) {
			t.Errorf("%v: %d %s", c.args, code, errOut.String())
		}
	}
	stand.err = errors.New("the provider cheap answered 401: bad key")
	errOut.Reset()
	if code := runProvider([]string{"try", "cheap"}, &out, &errOut); code != 1 || errOut.String() != "awkit provider try: the provider cheap answered 401: bad key\n" {
		t.Errorf("a failure: %d %q", code, errOut.String())
	}
}
