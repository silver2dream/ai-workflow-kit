package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
)

// boxDocker answers a sandbox as docker would, its image built, and keeps
// what it was asked; volumes is what a list of the volumes says.
type boxDocker struct {
	mu      sync.Mutex
	calls   []string
	volumes string
	// block holds a run until its time is up.
	block bool
	// created are the arguments of the last container made: what docker
	// says of it is what was asked.
	created []string
}

func (d *boxDocker) said() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.calls, "\n")
}

func (d *boxDocker) Run(ctx context.Context, _ io.Reader, _ io.Writer, args ...string) error {
	d.mu.Lock()
	d.calls = append(d.calls, strings.Join(args, " "))
	block := d.block
	d.mu.Unlock()
	if block {
		<-ctx.Done()
		return errors.New("signal: killed")
	}
	return nil
}

func (d *boxDocker) Output(_ context.Context, args ...string) (string, error) {
	d.mu.Lock()
	d.calls = append(d.calls, strings.Join(args, " "))
	if args[0] == "create" {
		d.created = args
	}
	created := d.created
	d.mu.Unlock()
	switch {
	case args[0] == "inspect":
		return container.FakeInspect(created)
	case len(args) > 1 && args[0] == "volume" && args[1] == "ls":
		return d.volumes, nil
	case args[0] == "image":
		return "sha256:abc\n", nil
	case args[0] == "info":
		return "Docker Desktop\n", nil
	case args[0] == "run" && strings.Contains(strings.Join(args, " "), "--network none"):
		return "--print\n--- awkit ---\n2.1.332\n--- awkit ---\n--json\n", nil
	}
	return "", nil
}

// gitSettings stands in for the settings the engine gives this process's
// git in container mode, which a test's process is left without, and counts
// how often they were given.
func gitSettings(t *testing.T) *int {
	t.Helper()
	was := hardenGit
	t.Cleanup(func() { hardenGit = was })
	n := new(int)
	hardenGit = func(context.Context) error {
		*n++
		return nil
	}
	return n
}

// With isolation: container the reviewer and the resolver run in
// containers, and a run does not start without the image.
func TestNew_InContainers(t *testing.T) {
	t.Setenv(egress.DirEnv, filepath.Join(t.TempDir(), "egress"))
	t.Setenv(sandbox.MountEnv, "bind")
	was := newSandbox
	t.Cleanup(func() { newSandbox = was })
	hardened := gitSettings(t)
	root := t.TempDir()
	writeFile(t, root+"/.ai/config.yaml", reviewConfig+"isolation: container\n")
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)

	newSandbox = func(context.Context, sandbox.Options) (*sandbox.Sandbox, error) {
		return nil, errors.New("the agent image awkit-agent:x is not built: awkit image build builds it")
	}
	if _, err := New(Options{Root: root}); err == nil || !strings.Contains(err.Error(), "the agents run in containers, which cannot start") || !strings.Contains(err.Error(), "awkit image build") || !strings.Contains(err.Error(), "set `isolation: host` in .ai/config.yaml") {
		t.Fatalf("no image: %v", err)
	}
	// The git of this computer is held to container mode's settings before
	// anything is run, or the run does not start: a git that takes none
	// would run a project's hooks on what an agent wrote.
	if *hardened != 1 {
		t.Fatalf("git was given its settings %d times before the sandbox was made", *hardened)
	}
	hardenGit = func(context.Context) error {
		return errors.New("git on this computer does not take the settings awkit gives it for container mode")
	}
	made := false
	newSandbox = func(context.Context, sandbox.Options) (*sandbox.Sandbox, error) {
		made = true
		return nil, errors.New("unreached")
	}
	if _, err := New(Options{Root: root}); err == nil || !strings.Contains(err.Error(), "the agents run in containers, which cannot start: git on this computer does not take the settings") || made {
		t.Fatalf("a git that takes no settings: %v (sandbox made: %v)", err, made)
	}
	hardened = gitSettings(t)
	// On this computer, the project's git runs as the project set it.
	plain := t.TempDir()
	writeFile(t, plain+"/.ai/config.yaml", reviewConfig+"isolation: host\n")
	os.WriteFile(filepath.Join(plain, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)
	if onHost, err := New(Options{Root: plain}); err != nil {
		t.Fatal(err)
	} else {
		onHost.Close()
	}
	if *hardened != 0 {
		t.Fatal("git was given container mode's settings in host mode")
	}

	newSandbox = func(ctx context.Context, o sandbox.Options) (*sandbox.Sandbox, error) {
		o.Docker = &boxDocker{}
		return sandbox.New(ctx, o)
	}
	var log strings.Builder
	e, err := New(Options{Root: root, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	// The implementer is the engine's (3.3c), in its container.
	if e.made.implement == nil {
		t.Fatal("no implementer")
	}
	for name, runner := range map[string]AgentRunner{"implementer": e.made.implement.Agents, "reviewer": e.made.review.Agents, "resolver": e.made.resolve.Agents} {
		if _, ok := runner.(*sandbox.Runner); !ok {
			t.Errorf("the %s does not run in a container: %T", name, runner)
		}
	}
	if e.made.implement.Profile.Role != agent.Implementer || e.made.implement.Verify == nil || e.made.implement.Spent == nil {
		t.Errorf("the implementer step: %+v", e.made.implement)
	}
	// What a lane's volume has of a file's mode is staged with the change
	// and with a resolution (3.5).
	if e.made.implement.Staged == nil || e.made.resolve.Staged == nil {
		t.Error("the steps that stage a change do not ask the sandbox for the modes of its files")
	}
	if !strings.Contains(log.String(), "the implementer, the reviewer, the resolver and the engine's tests run in containers") {
		t.Errorf("the log does not say what runs in containers: %s", log.String())
	}

	// The engine's tests, the review's and the merge queue's, run in the
	// lane's verify container, with its cache.
	d := &boxDocker{}
	newSandbox = func(ctx context.Context, o sandbox.Options) (*sandbox.Sandbox, error) {
		o.Docker = d
		return sandbox.New(ctx, o)
	}
	// A configuration that says nothing of it has them run in containers
	// too: on this computer they run only where it says so (3.3e).
	other := t.TempDir()
	writeFile(t, other+"/.ai/config.yaml", reviewConfig)
	os.WriteFile(filepath.Join(other, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)
	e2, err := New(Options{Root: other})
	if err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	for name, test := range map[string]TestRunner{"review": e2.made.review.test, "merge queue": e2.made.merge.test} {
		before := len(d.said())
		run := test(t.Context(), 7, t.TempDir(), "go test ./...", "go", time.Minute)
		said := d.said()[before:]
		if run.Err != nil || run.Command != "go test ./... -v" || !strings.Contains(said, "sh -c go test ./... -v") || !strings.Contains(said, "awkit-verify-") || !strings.Contains(said, "volume create") {
			t.Errorf("the %s's tests: %+v\n%s", name, run, said)
		}
	}
	// The implementer's checks run there too, in the folder of the ticket's
	// repo in the worktree.
	for dir, want := range map[string]string{".": "sh -c go vet ./...", "services/back end": "sh -c cd 'services/back end' && go vet ./..."} {
		before := len(d.said())
		out, err := e2.made.implement.Verify(t.Context(), 7, t.TempDir(), dir, "go vet ./...")
		said := d.said()[before:]
		if err != nil || !strings.Contains(said, want) || !strings.Contains(said, "awkit-verify-") {
			t.Errorf("the implementer's check in %q: %v %q\n%s", dir, err, out, said)
		}
	}
	// Tests that run out of time say so, as on this computer.
	d.mu.Lock()
	d.block = true
	d.mu.Unlock()
	run := e2.made.review.test(t.Context(), 7, t.TempDir(), "go test ./...", "go", 300*time.Millisecond)
	if !errors.Is(run.Err, context.DeadlineExceeded) || !strings.Contains(run.Err.Error(), "the tests ran out of time after 300ms") {
		t.Errorf("tests out of time: %v", run.Err)
	}
	if !strings.Contains(d.said(), "rm --force awkit-verify-") {
		t.Error("the verify container of tests out of time was left")
	}
	d.mu.Lock()
	d.block = false
	d.mu.Unlock()

	// The tests written of a change (review.jittest) are off unless the
	// project turns them on; turned on, the tester that writes them runs in
	// a container as the others do, with the project's settings of it.
	if w := e2.made.review.Written; w.Enabled {
		t.Errorf("written tests are on in a project that did not turn them on: %+v", w)
	}
	generated := t.TempDir()
	writeFile(t, generated+"/.ai/config.yaml", strings.Replace(reviewConfig, "  human_feedback: false\n", "  human_feedback: false\n  jittest: {enabled: true, max_tests: 3, max_redo: 2}\n", 1)+"agents:\n  tester: {model: opus, minutes: 25}\n")
	os.WriteFile(filepath.Join(generated, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)
	var startLog strings.Builder
	e3, err := New(Options{Root: generated, Log: &startLog})
	if err != nil {
		t.Fatal(err)
	}
	defer e3.Close()
	// The start names the tester among those that run in containers.
	if !strings.Contains(startLog.String(), "the implementer, the reviewer, the resolver, the tester and the engine's tests run in containers") {
		t.Errorf("the log does not name the tester: %s", startLog.String())
	}
	step := e3.made.review
	if step.Written != (WrittenTests{Enabled: true, Max: 3, Redos: 2}) {
		t.Errorf("the written tests' settings: %+v", step.Written)
	}
	if step.Tester.Role != agent.Tester || step.Tester.Model != "opus" || step.Tester.Minutes != 25 || step.Tester.Tools != agent.ShellTools {
		t.Errorf("the tester's settings: %+v", step.Tester)
	}
	if _, ok := step.Agents.(*sandbox.Runner); !ok || !slices.Equal(step.Protected, []string{"develop", "main"}) {
		t.Errorf("the tester's runner and the branches it may not push to: %T, %v", step.Agents, step.Protected)
	}

	// Without it, they run on this computer.
	host := t.TempDir()
	writeFile(t, host+"/.ai/config.yaml", hostConfig)
	e, err = New(Options{Root: host})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Journal.Close()
	if _, ok := e.made.review.Agents.(*agent.Runner); !ok {
		t.Errorf("the reviewer of a host project: %T", e.made.review.Agents)
	}
	// Its tickets are written by the engine's implementer too, on this
	// computer, and checked here (3.3d).
	if _, ok := e.made.implement.Agents.(*agent.Runner); !ok || reflect.ValueOf(e.made.implement.Verify).Pointer() != reflect.ValueOf(hostVerify).Pointer() {
		t.Errorf("the implementer of a host project: %T", e.made.implement.Agents)
	}
}

// A lane's cache volume goes when the lane ends; the volumes of lanes that
// ended while no engine was there go when the next one starts, and those of
// live lanes stay.
func TestCaches_OfLanesThatEnd(t *testing.T) {
	t.Setenv(egress.DirEnv, filepath.Join(t.TempDir(), "egress"))
	t.Setenv(sandbox.MountEnv, "bind")
	was := newSandbox
	t.Cleanup(func() { newSandbox = was })
	gitSettings(t)
	root := t.TempDir()
	writeFile(t, root+"/.ai/config.yaml", reviewConfig+"isolation: container"+string(rune(10)))
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x"+string(rune(10))+string(rune(10))+"go 1.27"+string(rune(10))), 0o644)
	j, err := OpenJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	for _, tr := range []Transition{
		{Issue: 5, To: Ready, Cause: CauseOpened, At: at},
		{Issue: 5, From: Ready, To: Cancelled, Cause: CauseCancelled, At: at},
		{Issue: 6, To: Ready, Cause: CauseOpened, At: at},
	} {
		if _, err := j.Record(tr); err != nil {
			t.Fatal(err)
		}
	}
	j.Close()
	project := container.ProjectKey(root)
	tab := string(rune(9))
	d := &boxDocker{volumes: container.CacheVolume(project, 5) + tab + "5" + string(rune(10)) + container.CacheVolume(project, 6) + tab + "6" + string(rune(10)) + container.CacheVolume(project, 9) + tab + "9"}
	newSandbox = func(ctx context.Context, o sandbox.Options) (*sandbox.Sandbox, error) {
		o.Docker = d
		return sandbox.New(ctx, o)
	}
	var log strings.Builder
	e, err := New(Options{Root: root, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	said := d.said()
	for issue, removed := range map[int]bool{5: true, 6: false, 9: true} {
		if got := strings.Contains(said, "volume rm --force "+container.CacheVolume(project, issue)); got != removed {
			t.Errorf("the cache of #%d removed at the start: %v, want %v", issue, got, removed)
		}
	}
	if !strings.Contains(log.String(), "removed 2 volume(s)") {
		t.Errorf("the log: %s", log.String())
	}

	before := len(d.said())
	if _, err := e.write(Transition{Issue: 6, From: Ready, To: Implementing, Cause: CauseDispatched, At: at}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.said()[before:], "volume rm") {
		t.Fatal("a live lane's cache was removed")
	}
	if _, err := e.write(Transition{Issue: 6, From: Implementing, To: Cancelled, Cause: CauseCancelled, At: at}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.said()[before:], "volume rm --force "+container.CacheVolume(project, 6)) {
		t.Fatalf("the cache of a lane that ended stays:%s", d.said()[before:])
	}
}
