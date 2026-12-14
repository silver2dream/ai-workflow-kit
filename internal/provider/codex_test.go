package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// codexHelp is what a codex of 0.177 says it supports.
const codexHelp = "--ask-for-approval --sandbox --ignore-user-config --ephemeral --ignore-rules --skip-git-repo-check --json --output-last-message --output-schema"

// codexEvents are the events of a question: a turn that used tokens, its
// message, and the end.
const codexEvents = `{"type":"thread.started","thread_id":"0199a"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"thinking"}}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"from the events"}}
{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":1000,"output_tokens":30,"reasoning_output_tokens":70}}
`

// codexAt is a Codex with a configuration of its own and a CLI played by
// answer, which is given the folder, the arguments and the prompt.
func codexAt(t *testing.T, configText string, help string, answer func(dir string, args []string, stdin string) ([]byte, []byte, error)) Codex {
	t.Helper()
	home := t.TempDir()
	if configText != "" {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(configText), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Codex{
		run: func(_ context.Context, dir string, args []string, stdin string) ([]byte, []byte, error) {
			return answer(dir, args, stdin)
		},
		help: func() string { return help },
		home: func() string { return home },
	}
}

// One question is one `codex exec`: it asks nothing, keeps nothing, reads
// none of the person's configuration but where the login is, reads only,
// in an empty folder of its own, on the model and effort asked, with the
// prompt on its standard input. The answer is its last message, with what
// its turn took; Codex reports no cost.
func TestCodex_Ask(t *testing.T) {
	var gotDir, gotStdin, lastFile string
	var gotArgs []string
	var emptyFolder bool
	c := codexAt(t, "cli_auth_credentials_store = \"keyring\"\nmodel = \"theirs\"\n", codexHelp, func(dir string, args []string, stdin string) ([]byte, []byte, error) {
		gotDir, gotArgs, gotStdin = dir, args, stdin
		entries, _ := os.ReadDir(dir)
		emptyFolder = len(entries) == 1 && entries[0].Name() == "schema.json"
		at := slices.Index(args, "-o")
		lastFile = args[at+1]
		if err := os.WriteFile(lastFile, []byte("ready\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte(codexEvents), []byte("progress on stderr"), nil
	})
	ans, err := c.Ask(context.Background(), Request{Model: "gpt-x", Effort: "high", Prompt: "Answer.", Schema: json.RawMessage(`{ "type": "object" }`)})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != "ready" || ans.Model != "gpt-x" || ans.Usage.InputTokens != 200 || ans.Usage.CachedTokens != 1000 || ans.Usage.OutputTokens != 100 || ans.Usage.USD != 0 {
		t.Errorf("the answer: %+v", ans)
	}
	want := []string{"-a", "never", "exec", "--ephemeral", "--ignore-rules", "--skip-git-repo-check", "--ignore-user-config", "--sandbox", "read-only",
		"-c", `cli_auth_credentials_store="keyring"`, "--json", "-m", "gpt-x", "-c", "model_reasoning_effort=high",
		"-o", filepath.Join(gotDir, "last-message.txt"), "--output-schema", filepath.Join(gotDir, "schema.json"), "-"}
	if strings.Join(gotArgs, "|") != strings.Join(want, "|") {
		t.Errorf("args:\n%q\nwant\n%q", gotArgs, want)
	}
	if gotStdin != "Answer." || !strings.HasPrefix(filepath.Base(gotDir), "awkit-codex-") || !emptyFolder {
		t.Errorf("stdin %q, dir %s (empty but for the schema: %v)", gotStdin, gotDir, emptyFolder)
	}
	if _, err := os.Stat(gotDir); !os.IsNotExist(err) {
		t.Errorf("the question's folder is left: %v", err)
	}
	if c.Name() != "codex" {
		t.Errorf("name %q", c.Name())
	}
}

// A codex that keeps no last message, or an older one that writes none, is
// read from its events; with no model asked for, none is named.
func TestCodex_AnswerFromTheEvents(t *testing.T) {
	var gotArgs []string
	c := codexAt(t, "", "--ask-for-approval --sandbox --ignore-user-config", func(_ string, args []string, _ string) ([]byte, []byte, error) {
		gotArgs = args
		return []byte(codexEvents), nil, nil
	})
	ans, err := c.Ask(context.Background(), Request{Prompt: "Answer.", Schema: json.RawMessage(`{"type":"object"}`)})
	if err != nil || ans.Text != "from the events" {
		t.Fatalf("answer %+v, %v", ans, err)
	}
	// What this codex lacks is not asked of it; the schema goes into the
	// prompt instead.
	want := []string{"-a", "never", "exec", "--ignore-user-config", "--sandbox", "read-only", "-"}
	if strings.Join(gotArgs, "|") != strings.Join(want, "|") {
		t.Errorf("args %q", gotArgs)
	}
}

// What goes wrong is said, and nothing is asked of a codex that cannot be
// held to the question's settings.
func TestCodex_Errors(t *testing.T) {
	answer := func(stdout, stderr string, err error) func(string, []string, string) ([]byte, []byte, error) {
		return func(string, []string, string) ([]byte, []byte, error) { return []byte(stdout), []byte(stderr), err }
	}
	asked := false
	old := codexAt(t, "", "--sandbox", func(string, []string, string) ([]byte, []byte, error) { asked = true; return nil, nil, nil })
	if _, err := old.Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "it lacks --ask-for-approval, --ignore-user-config") || asked {
		t.Errorf("an old codex: %v (asked: %v)", err, asked)
	}
	if _, err := codexAt(t, "", codexHelp, answer(codexEvents, "", nil)).Ask(context.Background(), Request{Prompt: "x", Effort: "huge"}); err == nil || !strings.Contains(err.Error(), `effort "huge" is not one codex takes`) {
		t.Errorf("an effort codex does not take: %v", err)
	}
	if _, err := codexAt(t, "cli_auth_credentials_store = \"vault\"\n", codexHelp, answer(codexEvents, "", nil)).Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "is not one codex names") {
		t.Errorf("a login kept where codex keeps none: %v", err)
	}
	failed := `{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}`
	if _, err := codexAt(t, "", codexHelp, answer(failed, "", errors.New("exit status 1"))).Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "turn.failed: You've hit your usage limit.") {
		t.Errorf("a turn that failed: %v", err)
	}
	if _, err := codexAt(t, "", codexHelp, answer("", "Not logged in", errors.New("exit status 1"))).Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "codex failed: exit status 1: Not logged in") {
		t.Errorf("a codex that failed: %v", err)
	}
	if _, err := codexAt(t, "", codexHelp, answer(`{"type":"turn.completed","usage":{"input_tokens":1}}`, "", nil)).Ask(context.Background(), Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "codex did not answer") {
		t.Errorf("no answer: %v", err)
	}
	if _, err := codexAt(t, "", codexHelp, answer(codexEvents, "", nil)).Ask(context.Background(), Request{Prompt: "x", Schema: json.RawMessage(`{`)}); err == nil || !strings.Contains(err.Error(), "schema is no JSON") {
		t.Errorf("a schema that is no JSON: %v", err)
	}

	// A question its context ends is stopped, or not answered in time.
	ctx, cancel := context.WithCancel(context.Background())
	stopping := codexAt(t, "", codexHelp, func(string, []string, string) ([]byte, []byte, error) {
		cancel()
		return nil, nil, errors.New("killed")
	})
	if _, err := stopping.Ask(ctx, Request{Prompt: "x"}); !errors.Is(err, ErrStopped) {
		t.Errorf("stopped: %v", err)
	}
	late, done := context.WithTimeout(context.Background(), time.Nanosecond)
	defer done()
	<-late.Done()
	if _, err := codexAt(t, "", codexHelp, answer("", "", errors.New("killed"))).Ask(late, Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "not answered in time") {
		t.Errorf("late: %v", err)
	}
}

// The roster and the distiller name codex as they name agy.
func TestNamed_Codex(t *testing.T) {
	p, err := Named(&config.Config{}, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(Codex); !ok {
		t.Errorf("codex is %T", p)
	}
	if _, err := Named(&config.Config{}, "nobody"); err == nil || !strings.Contains(err.Error(), "codex for the Codex CLI") {
		t.Errorf("an unknown name: %v", err)
	}
}
