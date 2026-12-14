package provider

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The helper processes of TestRunProgram_EndsWhatItStarted: a CLI that
// starts another process that keeps its output open, as a .cmd that starts
// node does.
func init() {
	switch os.Getenv("AWKIT_PROVIDER_HELPER") {
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^$")
		child.Env = append(os.Environ(), "AWKIT_PROVIDER_HELPER=child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		_ = child.Wait()
		os.Exit(0)
	case "child":
		// It says it is there, over and over, for a minute.
		beat := os.Getenv("AWKIT_PROVIDER_BEAT")
		for i := 0; i < 600; i++ {
			_ = os.WriteFile(beat, []byte(fmt.Sprint(i)), 0o644)
			fmt.Println("thinking")
			time.Sleep(100 * time.Millisecond)
		}
		os.Exit(0)
	}
}

// A call that is stopped ends the CLI and what the CLI started, and returns
// at once: the meeting stopped at once by its owner does stop.
func TestRunProgram_EndsWhatItStarted(t *testing.T) {
	beat := filepath.Join(t.TempDir(), "beat")
	env := append(os.Environ(), "AWKIT_PROVIDER_HELPER=parent", "AWKIT_PROVIDER_BEAT="+beat)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := runProgram(ctx, os.Args[0], "", []string{"-test.run=^$"}, nil, env)
		done <- err
	}()

	// The process the CLI started is there and working.
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(beat); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("the process the CLI starts never began")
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
			t.Errorf("the call returned %s after it was stopped; the CLI and what it started should end at once", took.Round(time.Millisecond))
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the call did not return after it was stopped: what the CLI started holds its output")
	}

	// And what the CLI started is gone: it says nothing more.
	time.Sleep(300 * time.Millisecond)
	before, _ := os.ReadFile(beat)
	time.Sleep(600 * time.Millisecond)
	after, _ := os.ReadFile(beat)
	if string(before) != string(after) {
		t.Errorf("the process the CLI started goes on after the call was stopped (beat %s, then %s)", before, after)
	}
}
