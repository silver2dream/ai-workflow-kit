package worker

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// fakeAgentCLI puts a program called name on PATH that prints line and
// exits with code, every time it runs.
func fakeAgentCLI(t *testing.T, name, line string, code int) {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		script := "@echo off\r\necho " + line + "\r\nexit /b " + strconv.Itoa(code) + "\r\n"
		if err := os.WriteFile(filepath.Join(dir, name+".bat"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		script := "#!/bin/sh\necho '" + line + "'\nexit " + strconv.Itoa(code) + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// What a Worker's dispatch used is what each of its attempts used, added
// up, and only that: what an earlier run left in an attempt's log is not
// counted again, even when the attempt itself reported nothing.
func TestBackends_TheUsageOfEachAttempt(t *testing.T) {
	used := `{"type":"result","total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":4}}`
	for _, tc := range []struct {
		name, cli, line string
		backend         WorkerBackend
		want            LogUsage
	}{
		{"claude", "claude", used, &ClaudeCodeBackend{}, LogUsage{TokensIn: 20, TokensOut: 8, CostUSD: 1}},
		{"codex", "codex", used, NewCodexBackend(), LogUsage{TokensIn: 20, TokensOut: 8, CostUSD: 1}},
		{"claude reporting nothing", "claude", "crashed", &ClaudeCodeBackend{}, LogUsage{}},
		{"codex reporting nothing", "codex", "crashed", NewCodexBackend(), LogUsage{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// It fails each time, so both attempts run.
			fakeAgentCLI(t, tc.cli, tc.line, 1)
			dir := t.TempDir()
			prompt := filepath.Join(dir, "prompt.md")
			if err := os.WriteFile(prompt, []byte("do it"), 0o644); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(dir, "logs", "worker")
			if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
				t.Fatal(err)
			}
			earlier := `{"type":"result","total_cost_usd":9,"usage":{"input_tokens":900,"output_tokens":900}}` + "\n"
			if err := os.WriteFile(base+".attempt-1.log", []byte(earlier), 0o644); err != nil {
				t.Fatal(err)
			}

			result := tc.backend.Execute(context.Background(), BackendOptions{
				PromptFile:  prompt,
				LogBase:     base,
				SummaryFile: filepath.Join(dir, "summary.txt"),
				WorkDir:     dir,
				MaxAttempts: 2,
			})
			if result.Attempts != 2 || result.ExitCode != 1 {
				t.Fatalf("result = %+v", result)
			}
			if result.Usage != tc.want {
				t.Errorf("usage = %+v, want %+v", result.Usage, tc.want)
			}
		})
	}
}
