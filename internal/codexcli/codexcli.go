// Package codexcli is what awkit knows of the Codex CLI on this computer:
// where its configuration is, the two settings of it a codex that reads none
// of that configuration is told (where the login is kept, the Windows
// sandbox), what this codex supports, and how to read the events `codex exec
// --json` writes. The engine's runtime (package agent) runs codex as an
// agent; package provider asks it one question.
package codexcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Program is the name of the Codex CLI.
const Program = "codex"

// Efforts are every reasoning effort codex has named (model_reasoning_effort):
// which of them a model takes, its catalog says (Models), and codex decides.
// On 2026-12-14 the models of codex 0.177 took low to ultra, some persistent
// too; older ones took minimal.
var Efforts = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

// EffortHint says what an effort may be, for an error about one that may not.
const EffortHint = "minimal, low, medium, high, xhigh, max, ultra or persistent (which of them a model takes, its catalog says: codex debug models), or no value for Codex's own default"

// ValidEffort says whether codex takes an effort; none is its own default.
func ValidEffort(effort string) bool { return effort == "" || slices.Contains(Efforts, effort) }

// Home is the folder of the person's Codex: CODEX_HOME, or .codex in their
// home folder.
func Home() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// Config is the text of the Codex configuration in the folder home, and
// where it is: "" when there is none.
func Config(home string) (text, path string, err error) {
	path = filepath.Join(home, "config.toml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", path, nil
	}
	if err != nil {
		return "", path, err
	}
	return string(data), path, nil
}

var sandboxMode = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// WindowsSandbox reads the Windows sandbox mode from the Codex configuration
// in home ([windows] sandbox, or windows.sandbox): "" when it names none. A
// mode that is not a plain word is refused rather than passed on.
func WindowsSandbox(home string) (mode, path string, err error) {
	text, path, err := Config(home)
	if err != nil {
		return "", path, err
	}
	mode = TOMLValue(text, "windows", "sandbox")
	if mode != "" && !sandboxMode.MatchString(mode) {
		return "", path, fmt.Errorf("the Windows sandbox mode in %s is %q, which is not one codex names", path, mode)
	}
	return mode, path, nil
}

// CredentialStores are the places Codex keeps its login in, as its
// cli_auth_credentials_store setting names them.
var CredentialStores = []string{"file", "keyring", "auto"}

// CredentialStore reads where the Codex of home keeps its login
// (cli_auth_credentials_store): "" when the configuration names none. A
// codex that reads none of that configuration does not find a login kept in
// the system keyring without it (measured with 0.172 on 2026-12-03). A place
// Codex does not name is refused rather than passed on.
func CredentialStore(home string) (store, path string, err error) {
	text, path, err := Config(home)
	if err != nil {
		return "", path, err
	}
	store = TOMLValue(text, "", "cli_auth_credentials_store")
	if store != "" && !slices.Contains(CredentialStores, store) {
		return "", path, fmt.Errorf("the place of Codex's login in %s is %q, which is not one codex names (%s)", path, store, strings.Join(CredentialStores, ", "))
	}
	return store, path, nil
}

// TOMLValue finds a string key of a table in a TOML text: under [table], or
// as table.key at the top. It reads only what that takes.
func TOMLValue(text, table, key string) string {
	current := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			// [table] or [[array]], with maybe a comment after it.
			current = ""
			if end := strings.IndexByte(line, ']'); end > 0 {
				current = strings.TrimSpace(strings.TrimLeft(line[:end], "["))
			}
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if (current == table && name == key) || (current == "" && name == table+"."+key) {
			return tomlString(strings.TrimSpace(value))
		}
	}
	return ""
}

// tomlString reads a TOML string value, quoted "…" or '…', with a comment
// after it.
func tomlString(v string) string {
	if len(v) < 2 {
		return ""
	}
	quote := v[0]
	if quote != '"' && quote != '\'' {
		return ""
	}
	end := strings.IndexByte(v[1:], quote)
	if end < 0 {
		return ""
	}
	return v[1 : end+1]
}

var (
	helpOnce sync.Once
	helpText string
)

// Help is what `codex --help` and `codex exec --help` say, asked once per
// process: what this codex supports. No model is asked.
func Help() string {
	helpOnce.Do(func() {
		ask := func(args ...string) string {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			out, _ := exec.CommandContext(ctx, Program, args...).CombinedOutput()
			return string(out)
		}
		helpText = ask("--help") + "\n" + ask("exec", "--help")
	})
	return helpText
}

// Event is the part of a `codex exec --json` event that is read.
type Event struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Usage *struct {
		InputTokens     int `json:"input_tokens"`
		CachedTokens    int `json:"cached_input_tokens"`
		OutputTokens    int `json:"output_tokens"`
		ReasoningTokens int `json:"reasoning_output_tokens"`
	} `json:"usage"`
}

// Usage is what the turns of a run took: the input tokens not read from the
// cache, those that were, and the output with the reasoning, and of the
// output how much was reasoning (Thinking), which codex says of every turn.
// Codex reports no cost.
type Usage struct {
	Turns        int
	InputTokens  int
	CachedTokens int
	OutputTokens int
	Thinking     int
}

// Result is what the events of a run say: its last message, what its turns
// took, and what failed.
type Result struct {
	Text   string
	Usage  Usage
	Failed []string
}

// ReadEvents reads the events `codex exec --json` wrote. A line that is no
// event is passed over, and a failure said again (an error, then the turn
// that failed of it) is kept once.
func ReadEvents(stdout []byte) Result {
	var r Result
	said := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch {
		case e.Type == "turn.completed" && e.Usage != nil:
			r.Usage.Turns++
			r.Usage.InputTokens += e.Usage.InputTokens - e.Usage.CachedTokens
			r.Usage.CachedTokens += e.Usage.CachedTokens
			r.Usage.OutputTokens += e.Usage.OutputTokens + e.Usage.ReasoningTokens
			r.Usage.Thinking += e.Usage.ReasoningTokens
		case e.Type == "item.completed" && e.Item != nil && e.Item.Type == "agent_message":
			r.Text = e.Item.Text
		case strings.HasSuffix(e.Type, "failed") || e.Type == "error":
			msg := strings.TrimSpace(e.Message)
			if e.Error != nil && e.Error.Message != "" {
				msg = strings.TrimSpace(e.Error.Message)
			}
			if msg != "" && said[msg] {
				continue
			}
			said[msg] = true
			r.Failed = append(r.Failed, strings.TrimSpace(e.Type+": "+msg))
		}
	}
	return r
}
