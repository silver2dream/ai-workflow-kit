package provider

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// otherProvider stands in for a provider with nothing to check.
type otherProvider struct{}

func (otherProvider) Name() string                                 { return "other" }
func (otherProvider) Ask(context.Context, Request) (Answer, error) { return Answer{}, nil }

// onlyOnPath leaves the PATH holding a folder with the programs named, and
// nothing else.
func onlyOnPath(t *testing.T, programs ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range programs {
		file := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			file += ".exe"
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// Whether a provider can be asked at all, as far as that is known without
// asking: the CLI it runs is on the PATH, the key it sends is set; a CLI a
// test runs is; a provider with nothing to check can be.
func TestReady(t *testing.T) {
	onlyOnPath(t, "claude")
	if err := Ready(Claude{}); err != nil {
		t.Errorf("claude on the PATH: %v", err)
	}
	for _, p := range []Provider{Codex{}, Agy{}} {
		if err := Ready(p); err == nil || err.Error() != "the "+p.Name()+" CLI is not on the PATH" {
			t.Errorf("%s not on the PATH: %v", p.Name(), err)
		}
	}
	onlyOnPath(t, "codex", "agy")
	for _, p := range []Provider{Codex{}, Agy{}} {
		if err := Ready(p); err != nil {
			t.Errorf("%s on the PATH: %v", p.Name(), err)
		}
	}
	if err := Ready(Claude{}); err == nil || err.Error() != "the claude CLI is not on the PATH" {
		t.Errorf("claude not on the PATH: %v", err)
	}
	// One a test runs is not looked for.
	if err := Ready(Claude{run: func(context.Context, []string, string) ([]byte, []byte, error) { return nil, nil, nil }}); err != nil {
		t.Errorf("a claude a test runs: %v", err)
	}

	env := map[string]string{}
	api := &OpenAI{ID: "cheap", KeyEnv: "CHEAP_KEY", getenv: func(name string) string { return env[name] }}
	if err := Ready(api); err == nil || err.Error() != "the provider cheap reads its key from the environment variable CHEAP_KEY, which is not set" {
		t.Errorf("no key: %v", err)
	}
	env["CHEAP_KEY"] = "  "
	if err := Ready(api); err == nil {
		t.Error("a key of spaces is a key")
	}
	env["CHEAP_KEY"] = "sk-test"
	if err := Ready(api); err != nil {
		t.Errorf("a key: %v", err)
	}
	if err := Ready(otherProvider{}); err != nil {
		t.Errorf("a provider with nothing to check: %v", err)
	}
}
