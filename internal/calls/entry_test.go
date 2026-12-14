package calls

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The places that start a model's CLI, or ask a provider, other than through
// the two entry points that record the call (agent.Runner.Run and Ask here),
// are these, each for a reason. A new one fails this test: a model call that
// is not on the record is one nobody can trace (design.md, "呼叫的地方").
var (
	// startsACLI finds a model's CLI started by its name: by exec, or by the
	// provider's runner (runProgram), which ends what the CLI started when
	// the call is stopped.
	startsACLI = regexp.MustCompile(`(?:exec\.Command(?:Context)?|runProgram)\([^\n]*(?:"claude"|"codex"|"agy"|\bProgram\b|codexProgram|claudeProgram)`)
	// asksAProvider finds a provider asked a question directly.
	asksAProvider = regexp.MustCompile(`\.Ask\([^\n]*provider\.Request\{`)

	startsACLIIn = map[string]string{
		"internal/provider/claude.go":        "the Claude provider: asked only through Ask or agent.Runner",
		"internal/provider/agy.go":           "the agy provider: asked only through Ask or agent.Runner",
		"internal/provider/codex.go":         "the Codex provider: asked only through Ask",
		"internal/claudecli/claudecli.go":    "claude --help: what this claude supports, no model",
		"internal/claudecli/capabilities.go": "claude --version, no model",
		"internal/codexcli/codexcli.go":      "codex --help: what this codex supports, no model",
		"internal/codexcli/models.go":        "codex debug models: its catalog, no model",
		"internal/agycli/agycli.go":          "agy --help: what this agy supports, no model",
		"internal/agycli/models.go":          "agy models: its list, no model",
	}
	asksAProviderIn = map[string]string{
		"internal/agent/runtime.go": "agent.Runner, an entry point: it records each try",
	}
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = parent
	}
}

func TestEveryModelCallIsRecorded(t *testing.T) {
	root := repoRoot(t)
	var cli, asks []string
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			for line := range strings.SplitSeq(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") {
					continue
				}
				if startsACLI.MatchString(line) {
					cli = append(cli, rel)
				}
				if asksAProvider.MatchString(line) && !strings.Contains(line, "calls.Ask(") {
					asks = append(asks, rel)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range slices.Compact(slices.Sorted(slices.Values(cli))) {
		if _, ok := startsACLIIn[file]; !ok {
			t.Errorf("%s starts a model's CLI itself: ask through calls.Ask or agent.Runner, so that the call is recorded", file)
		}
	}
	for _, file := range slices.Compact(slices.Sorted(slices.Values(asks))) {
		if _, ok := asksAProviderIn[file]; !ok {
			t.Errorf("%s asks a provider directly: ask through calls.Ask, so that the call is recorded", file)
		}
	}
	// What the lists allow is still there: a place that went is taken off.
	for file := range startsACLIIn {
		if !slices.Contains(cli, file) {
			t.Errorf("%s no longer starts a model's CLI: take it off the list", file)
		}
	}
	for file := range asksAProviderIn {
		if !slices.Contains(asks, file) {
			t.Errorf("%s no longer asks a provider: take it off the list", file)
		}
	}
}
