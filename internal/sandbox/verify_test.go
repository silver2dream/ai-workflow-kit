package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// proxyAnswers is the status of the dispatch's proxy to a CONNECT to host.
func proxyAnswers(t *testing.T, port, host string) int {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Errorf("the proxy: %v", err)
		return 0
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Errorf("the proxy's answer: %v", err)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// A lane's test command runs in its verify container: the worktree
// writable, the lane's cache, the authority and git, the proxy and no
// login; on a network whose proxy is the verify role's (the package
// sources, not the model APIs); and the container is removed after.
func TestVerify(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	var model, modules int
	d.run = func(_ context.Context, out io.Writer, args []string) error {
		port := relayPort(t, d)
		model, modules = proxyAnswers(t, port, "api.anthropic.com"), proxyAnswers(t, port, "proxy.golang.org")
		io.WriteString(out, "=== RUN   TestScore\n--- PASS: TestScore\n")
		return nil
	}
	out, err := s.Verify(t.Context(), 7, wt, "go test -v ./...")
	if err != nil || !strings.Contains(out, "--- PASS: TestScore") {
		t.Fatalf("verify: %q, %v", out, err)
	}
	if model != http.StatusForbidden || modules != http.StatusOK {
		t.Errorf("the verify container's proxy answered %d to a model API and %d to the Go modules", model, modules)
	}
	// The container is made, checked with docker, and started only then.
	var run []string
	for _, c := range d.calls {
		if c[0] == "create" && slices.Contains(c, "sh") {
			run = c
		}
	}
	joined := strings.Join(run, " ")
	volume := container.CacheVolume(s.project, 7)
	for _, want := range []string{
		"--name awkit-verify-", "--network awkit-net-", "--user 1000:1000", "--cap-drop ALL", "--read-only",
		"--mount type=bind,source=" + wt + ",target=/work --mount",
		"--mount type=volume,source=" + volume + ",target=/cache",
		"target=" + container.CAPath + ",readonly",
		"target=/awkit/git,readonly", "--env GIT_WORK_TREE=/work", "--env HTTPS_PROXY=http://egress:3128",
		s.Image() + " sh -c go test -v ./...",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the verify run lacks %q:\n%s", want, joined)
		}
	}
	for _, login := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "CODEX_HOME"} {
		if strings.Contains(joined, login) {
			t.Errorf("the verify container was told %s", login)
		}
	}
	said := d.said()
	for _, step := range []string{"volume create --label awkit.project=" + s.project + " --label awkit.issue=7 " + volume, "rm --force awkit-verify-", "network rm awkit-net-", "rm --force awkit-relay-"} {
		if !strings.Contains(said, step) {
			t.Errorf("the verify lacks %q:\n%s", step, said)
		}
	}
	made, asked, started, removed := strings.Index(said, "create --rm"), strings.Index(said, "inspect --type container awkit-verify-"), strings.Index(said, "start --attach --interactive awkit-verify-"), strings.Index(said, "rm --force awkit-verify-")
	if made < 0 || !(made < asked && asked < started && started < removed) {
		t.Errorf("the container was not made, checked, started and removed in that order (%d, %d, %d, %d):\n%s", made, asked, started, removed, said)
	}

	// A container that is not the one asked for runs no command: it is
	// removed, and the verify says in what it was not.
	d.calls = nil
	d.tamper = func(inspect string) string {
		return strings.Replace(inspect, `"NetworkMode":"awkit-net-`, `"NetworkMode":"bridge-`, 1)
	}
	ran := false
	d.run = func(context.Context, io.Writer, []string) error { ran = true; return nil }
	_, err = s.Verify(t.Context(), 7, wt, "go test -v ./...")
	if err == nil || !strings.Contains(err.Error(), "the verify container could not be made: the container is not the one that was asked for") || !strings.Contains(err.Error(), "its network is") {
		t.Fatalf("a verify container on another network: %v", err)
	}
	if ran || strings.Contains(d.said(), "start --attach") || !strings.Contains(d.said(), "rm --force awkit-verify-") {
		t.Errorf("the container was started, or not removed:\n%s", d.said())
	}
}

// What the tests printed comes back with how they ended; a run whose time
// is up removes its container and says so.
func TestVerify_FailuresAndTime(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	d.run = func(_ context.Context, out io.Writer, args []string) error {
		io.WriteString(out, "--- FAIL: TestScore\nFAIL\n")
		return errors.New("exit status 1")
	}
	out, err := s.Verify(t.Context(), 7, wt, "go test ./...")
	if err == nil || err.Error() != "exit status 1" || !strings.Contains(out, "--- FAIL: TestScore") {
		t.Fatalf("tests that failed: %q, %v", out, err)
	}

	d.calls = nil
	d.run = func(ctx context.Context, out io.Writer, args []string) error {
		<-ctx.Done()
		return errors.New("signal: killed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := s.Verify(ctx, 7, wt, "go test ./..."); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a run out of time: %v", err)
	}
	if !strings.Contains(d.said(), "rm --force awkit-verify-") {
		t.Fatalf("the container of a run out of time was left:\n%s", d.said())
	}

	// A verify container that cannot be made says so, and leaves nothing.
	d.calls, d.run = nil, nil
	d.fail = map[string]error{"exec": errors.New("connection refused")}
	if _, err := s.Verify(t.Context(), 7, wt, "go test ./..."); err == nil || !strings.Contains(err.Error(), "the verify container could not be made") {
		t.Fatalf("a relay that cannot reach the proxy: %v", err)
	}
	if !strings.Contains(d.said(), "network rm") {
		t.Fatal("a verify that failed left its network")
	}
	d.fail = nil

	// On Windows a worktree deeper than Docker Desktop mounts is refused
	// before anything is made.
	s.goos = "windows"
	d.calls = nil
	if _, err := s.Verify(t.Context(), 7, deeper(t, t.TempDir(), container.DesktopMountDepth), "go test ./..."); err == nil || !strings.Contains(err.Error(), "Docker Desktop on Windows") {
		t.Fatalf("a worktree too deep: %v", err)
	}
	if strings.Contains(d.said(), "network create") {
		t.Fatal("a worktree too deep made a network")
	}
}

// The lane's agents that run commands or change files have its cache at
// /cache, as its verify container does; one that only reads does not.
func TestRunner_TheLanesCache(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	cacheOf := func(role agent.Role, backend string) *agent.Mount {
		inner := &captured{}
		res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(role, agent.Profile{Backend: backend}), Dir: wt, Issue: 9, StateRoot: root})
		if res.Status != agent.StatusOK {
			t.Fatalf("%s: %+v", role, res)
		}
		for _, m := range inner.envs[0].Container.Mounts {
			if m.Target == container.Cache {
				return &m
			}
		}
		return nil
	}
	if m := cacheOf(agent.Resolver, agent.Codex); m == nil || !m.Volume || m.ReadOnly || m.Source != container.CacheVolume(s.project, 9) {
		t.Fatalf("the resolver's cache: %+v", m)
	}
	if m := cacheOf(agent.Reviewer, agent.ClaudeCode); m != nil {
		t.Fatalf("a reviewer has a cache: %+v", m)
	}
}
