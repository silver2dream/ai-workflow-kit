//go:build windows

package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// On Windows the claude, codex and agy that npm puts on the PATH are a .cmd
// that starts node. A call that is stopped ends node too, and returns at
// once.
func TestRunProgram_ACmdThatStartsNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on this computer")
	}
	dir := t.TempDir()
	beat := filepath.Join(dir, "beat")
	script := filepath.Join(dir, "cli.js")
	js := `const fs = require("fs"); let i = 0; setInterval(() => { fs.writeFileSync(process.env.AWKIT_BEAT, String(i++)); console.log("thinking"); }, 100);`
	if err := os.WriteFile(script, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	// As npm writes one: the .cmd runs node with the script.
	shim := "@ECHO off\r\n\"" + node + "\" \"" + script + "\" %*\r\n"
	if err := os.WriteFile(filepath.Join(dir, "fakecli.cmd"), []byte(shim), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	env := append(os.Environ(), "AWKIT_BEAT="+beat)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := runProgram(ctx, "fakecli", "", nil, nil, env)
		done <- err
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(beat); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("node never began")
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopped := time.Now()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stopped call returned no error")
		}
		if took := time.Since(stopped); took > 2*time.Second {
			t.Errorf("the call returned %s after it was stopped", took.Round(time.Millisecond))
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the call did not return after it was stopped: node holds its output")
	}
	time.Sleep(300 * time.Millisecond)
	before, _ := os.ReadFile(beat)
	time.Sleep(600 * time.Millisecond)
	after, _ := os.ReadFile(beat)
	if strings.TrimSpace(string(before)) != strings.TrimSpace(string(after)) {
		t.Errorf("node goes on after the call was stopped (beat %s, then %s)", before, after)
	}
}
