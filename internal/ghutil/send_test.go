package ghutil

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// fakeGHEnv makes the test binary stand in for gh: it prints the arguments
// it was run with, a line each, and what the file after --body-file holds.
const fakeGHEnv = "AWKIT_TEST_FAKE_GH"

func TestMain(m *testing.M) {
	if os.Getenv(fakeGHEnv) == "1" {
		args := os.Args[1:]
		for i, a := range args {
			fmt.Println("arg: " + strings.ReplaceAll(a, "\n", `\n`))
			if a == "--body-file" && i+1 < len(args) {
				data, err := os.ReadFile(args[i+1])
				fmt.Printf("file: %s (%v)\n", data, err)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeGH is a program named gh that is this test binary.
func fakeGH(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "gh"
	if runtime.GOOS == "windows" {
		name = "gh.exe"
	}
	gh := filepath.Join(t.TempDir(), name)
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(gh, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeGHEnv, "1")
	return gh
}

// In a process that masks personal data, gh is run with the masked text,
// and a body that was in a file is in another file, which is gone once gh
// ran. In one that does not, gh is run with what it was given.
func TestRunWithRetry_SendsWhatTheGateLeaves(t *testing.T) {
	gh := fakeGH(t)
	root := t.TempDir()
	ctx := guard.WithScope(context.Background(), guard.Scope{StateRoot: root, Issue: 3})
	cfg := RetryConfig{MaxAttempts: 1}
	body := "Ask wei.chen@hsinchu-logistics.com.tw, or support@hsinchu-logistics.com.tw."

	out, err := RunWithRetry(ctx, cfg, gh, "pr", "comment", "3", "--body", body)
	if err != nil || !strings.Contains(string(out), "arg: "+body) {
		t.Fatalf("a process that masks nothing: %q, %v", out, err)
	}

	guard.SetOutbound(&guard.Outbound{})
	t.Cleanup(func() { guard.SetOutbound(nil) })
	out, err = RunWithRetry(ctx, cfg, gh, "pr", "comment", "3", "--body", body)
	if err != nil || !strings.Contains(string(out), "arg: Ask [REDACTED:email], or support@hsinchu-logistics.com.tw.") || strings.Contains(string(out), "wei.chen") {
		t.Fatalf("what gh was run with: %q, %v", out, err)
	}

	file := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(file, []byte("call 0935-627-184"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = RunWithRetry(ctx, cfg, gh, "issue", "create", "--title", "t", "--body-file", file)
	if err != nil || !strings.Contains(string(out), "file: call [REDACTED:phone] (<nil>)") || strings.Contains(string(out), "arg: "+file) {
		t.Fatalf("a body in a file: %q, %v", out, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if sent, ok := strings.CutPrefix(strings.TrimSpace(line), "arg: "); ok && strings.Contains(sent, "awkit-gh-") {
			if _, err := os.Stat(sent); !os.IsNotExist(err) {
				t.Errorf("the file gh was given is still there: %s (%v)", sent, err)
			}
		}
	}

	// Another program's arguments are not the gate's to change.
	if runtime.GOOS != "windows" {
		out, err = RunWithRetry(ctx, cfg, "echo", "--body", "wei.chen@hsinchu-logistics.com.tw")
		if err != nil || !strings.Contains(string(out), "wei.chen@hsinchu-logistics.com.tw") {
			t.Errorf("a program that is not gh: %q, %v", out, err)
		}
	}
}

// waits is a reader that takes its time and finds nothing.
type waits struct{ takes time.Duration }

func (waits) Name() string { return "waits/1" }

func (w waits) Find(ctx context.Context, _ string) ([]guard.Finding, error) {
	select {
	case <-time.After(w.takes):
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// The time a caller gives a gh call is the call's: a reading that takes
// longer than what is left of it does not keep gh from being run.
func TestRunWithRetry_TheReadingIsNotTakenFromTheCallsTime(t *testing.T) {
	gh := fakeGH(t)
	guard.SetOutbound(&guard.Outbound{Reader: &guard.Examiner{Finder: waits{3200 * time.Millisecond}}})
	t.Cleanup(func() { guard.SetOutbound(nil) })
	scoped := guard.WithScope(context.Background(), guard.Scope{StateRoot: t.TempDir(), Issue: 3})

	// Time enough for gh on a slow computer, not for the reading and gh.
	ctx, cancel := context.WithTimeout(scoped, 3*time.Second)
	defer cancel()
	start := time.Now()
	out, err := RunWithRetry(ctx, RetryConfig{MaxAttempts: 1}, gh, "pr", "comment", "3", "--body", "a comment")
	if err != nil || !strings.Contains(string(out), "arg: a comment") {
		t.Fatalf("after %v: %q, %v", time.Since(start), out, err)
	}
	if time.Since(start) < 3200*time.Millisecond {
		t.Errorf("the reading was cut short: %v", time.Since(start))
	}
	// A call that was stopped is not made.
	stopped, stop := context.WithCancel(scoped)
	stop()
	if _, err := RunWithRetry(stopped, RetryConfig{MaxAttempts: 1}, gh, "pr", "comment", "3", "--body", "another comment"); err == nil {
		t.Error("a call that was stopped was made")
	}
}
