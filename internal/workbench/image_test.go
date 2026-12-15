package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/doctor"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

// fakeDocker answers as docker would about the images it has.
type fakeDocker struct {
	mu     sync.Mutex
	down   bool
	images map[string]bool
}

func (d *fakeDocker) Run(context.Context, io.Reader, io.Writer, ...string) error {
	return errors.New("the workbench runs no container")
}

func (d *fakeDocker) Output(_ context.Context, args ...string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case args[0] == "version" && d.down:
		return "", errors.New("cannot connect to the Docker daemon")
	case args[0] == "version":
		return "29.4.2", nil
	case args[0] == "image" && d.images[args[len(args)-1]]:
		return "sha256:abc", nil
	}
	return "", nil
}

// buildProcess stands in for the process of a build: spawned, alive while it
// is, and killed.
type buildProcess struct {
	mu      sync.Mutex
	spawned [][]string
	logs    []string
	alive   bool
	killed  []int
	fail    error
}

func (p *buildProcess) spawn(root string, args []string, log string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return 0, p.fail
	}
	p.spawned = append(p.spawned, args)
	p.logs = append(p.logs, log)
	p.alive = true
	return 4242, nil
}

func (p *buildProcess) isAlive(pid int, _ time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return pid == 4242 && p.alive
}

func (p *buildProcess) kill(pid int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killed = append(p.killed, pid)
	p.alive = false
	return nil
}

// imageProject is a workbench with a Go project in it whose agents run in
// containers, docker and the build's process played.
func imageProject(t *testing.T) (*Server, string, string, *fakeDocker, *buildProcess) {
	t.Helper()
	s, root, base := added(t, nil)
	write(t, root, "go.mod", "module rally\n\ngo 1.27\n")
	d := &fakeDocker{images: map[string]bool{}}
	p := &buildProcess{}
	s.opts.Docker, s.opts.Spawn, s.opts.Alive, s.opts.Kill = d, p.spawn, p.isAlive, p.kill
	return s, root, base, d, p
}

// The page builds the agent image with `awkit image build` in a process of
// its own, follows it, says what it said, and stops it; whether the image is
// built is docker's to say.
func TestImage_Build(t *testing.T) {
	s, root, base, d, p := imageProject(t)
	image := func() ImageView { return decode[ImageView](t, do(t, s, http.MethodGet, base+"/image", "")) }

	before := image()
	if before.Image == "" || !before.Containers || before.Building || before.Built || before.Log || before.Docker != "" || before.Problem != "" {
		t.Fatalf("before a build: %+v", before)
	}
	write(t, root, ".ai/state/logs/workbench-image.log", "what the last build said\n")
	if w := do(t, s, http.MethodPost, base+"/image/build", ""); w.Code != http.StatusAccepted {
		t.Fatalf("build: %d %s", w.Code, w.Body)
	}
	if len(p.spawned) != 1 || strings.Join(p.spawned[0], " ") != "image build" || p.logs[0] != imageLog(root) {
		t.Errorf("spawned %v, log %v", p.spawned, p.logs)
	}
	if _, err := os.Stat(imageLog(root)); !os.IsNotExist(err) {
		t.Error("what the last build said is still there")
	}
	var record imageBuild
	if data, err := os.ReadFile(imageRecord(root)); err != nil || json.Unmarshal(data, &record) != nil || record.PID != 4242 || record.Started.IsZero() {
		t.Errorf("the build's record: %+v (%v)", record, err)
	}
	if w := do(t, s, http.MethodPost, base+"/image/build", ""); w.Code != http.StatusConflict || len(p.spawned) != 1 {
		t.Errorf("a second build while one goes: %d, spawned %d", w.Code, len(p.spawned))
	}
	going := image()
	if !going.Building || going.Started == nil || going.Built {
		t.Errorf("while it builds: %+v", going)
	}

	// What it says is read as the run's output is.
	write(t, root, ".ai/state/logs/workbench-image.log", "#1 building with \"desktop-linux\"\n")
	out := decode[RunOutput](t, do(t, s, http.MethodGet, base+"/run/output?log=image", ""))
	if !out.Exists || !strings.Contains(out.Text, "desktop-linux") {
		t.Errorf("its output: %+v", out)
	}
	logs := decode[struct {
		Logs []RunLogView `json:"logs"`
	}](t, do(t, s, http.MethodGet, base+"/run/logs", ""))
	if len(logs.Logs) != 1 || logs.Logs[0].Name != "image" {
		t.Errorf("the logs: %+v", logs.Logs)
	}
	if w := do(t, s, http.MethodGet, base+"/run/output?log=other", ""); w.Code != http.StatusBadRequest {
		t.Errorf("a log of no name: %d", w.Code)
	}

	// Stopped: its process ends, and it builds no more.
	if w := do(t, s, http.MethodPost, base+"/image/stop", ""); w.Code != http.StatusOK || len(p.killed) != 1 || p.killed[0] != 4242 {
		t.Errorf("stop: %d, killed %v", w.Code, p.killed)
	}
	if after := image(); after.Building || after.Built || !after.Log {
		t.Errorf("stopped: %+v", after)
	}
	if w := do(t, s, http.MethodPost, base+"/image/stop", ""); w.Code != http.StatusConflict {
		t.Errorf("a stop with no build going: %d", w.Code)
	}

	// Built: docker has it.
	d.images[before.Image] = true
	if built := image(); !built.Built || built.Building {
		t.Errorf("built: %+v", built)
	}
	// docker that does not answer is said.
	d.down = true
	if down := image(); down.Docker == "" || down.Built {
		t.Errorf("no docker: %+v", down)
	}
}

// A build that cannot start leaves nothing to follow; a configuration that
// makes no image is said.
func TestImage_WhatKeepsItFromBuilding(t *testing.T) {
	s, root, base, _, p := imageProject(t)
	p.fail = errors.New("awkit is not on the PATH")
	if w := do(t, s, http.MethodPost, base+"/image/build", ""); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "awkit is not on the PATH") {
		t.Errorf("a build that cannot start: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(imageRecord(root)); !os.IsNotExist(err) {
		t.Error("a build that did not start is followed")
	}
	// A record of a process that is no more is no build.
	write(t, root, ".ai/state/workbench-image.json", `{"pid": 4242, "started_at": "2026-12-15T10:00:00Z"}`)
	if view := decode[ImageView](t, do(t, s, http.MethodGet, base+"/image", "")); view.Building {
		t.Errorf("a build whose process is gone: %+v", view)
	}
	write(t, root, ".ai/config.yaml", "version: [\n")
	if view := decode[ImageView](t, do(t, s, http.MethodGet, base+"/image", "")); view.Problem == "" || view.Image != "" {
		t.Errorf("a configuration that cannot be read: %+v", view)
	}
}

// imageProbe is a project whose configuration is fine and whose agent image
// is not built, and whose working tree has changes.
type imageProbe struct{ probe }

func (imageProbe) CheckConfig() kickoff.CheckResult {
	return kickoff.CheckResult{Said: kickoff.ConfigValid.With(kickoff.ConfigFacts{Project: "rally"}), Passed: true, Message: "Valid config for project: rally"}
}

func (imageProbe) CheckAgentImage() kickoff.CheckResult {
	return kickoff.CheckResult{Said: kickoff.ImageNotBuilt.With(kickoff.ImageFacts{Image: "awkit-agent:34a588e063b0"}), Message: "awkit-agent:34a588e063b0 is not built: awkit image build builds it"}
}

func (imageProbe) CheckGitClean() kickoff.CheckResult {
	return kickoff.CheckResult{Said: kickoff.GitChanges.With(kickoff.ChangesFacts{Files: []string{"docs/plan.md"}}), Message: "Working directory not clean. Please commit or stash changes."}
}

// The page is given what each check found and its facts, beside the
// terminal's words.
func TestHealth_SaysWhatEachFound(t *testing.T) {
	s, _, base := added(t, nil)
	s.opts.SetupProbe = func(dir string) doctor.SetupProbe { return imageProbe{probe{root: dir}} }
	w := do(t, s, http.MethodGet, base+"/health", "")
	var health struct {
		Setup []map[string]any `json:"setup"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, c := range health.Setup {
		if id, _ := c["id"].(string); id != "" {
			byID[id] = c
		}
	}
	image := byID["agent-image"]
	if image["found"] != "not-built" || image["status"] != "error" || image["facts"].(map[string]any)["image"] != "awkit-agent:34a588e063b0" {
		t.Errorf("the agent image: %v", image)
	}
	git := byID["git-status"]
	if git["found"] != "changes" || git["status"] != "warning" {
		t.Errorf("the working tree: %v", git)
	}
	if files, _ := git["facts"].(map[string]any)["files"].([]any); len(files) != 1 || files[0] != "docs/plan.md" {
		t.Errorf("the paths that have changes: %v", git["facts"])
	}
}

// What earlier runs left behind is cleared from the page by the key its
// check gives, as awkit reset clears it; not while a run goes, and nothing
// by a key that clears nothing.
func TestHealth_Clean(t *testing.T) {
	s, root, base := added(t, nil)
	write(t, root, ".ai/state/loop_count", "7\n")
	var leftBehind *CheckView
	state := decode[struct {
		State []CheckView `json:"state"`
	}](t, do(t, s, http.MethodGet, base+"/health", "")).State
	for i := range state {
		if state[i].ID == "loop-count" {
			leftBehind = &state[i]
		}
	}
	if leftBehind == nil || !leftBehind.CanClean || leftBehind.CleanKey != "state" || leftBehind.Found != "left" {
		t.Fatalf("the loop count left behind: %+v", leftBehind)
	}

	if w := do(t, s, http.MethodPost, base+"/health/clean", `{"clean_key": "everything"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a key that clears nothing: %d", w.Code)
	}
	runningLock(t, root)
	if w := do(t, s, http.MethodPost, base+"/health/clean", `{"clean_key": "state"}`); w.Code != http.StatusConflict {
		t.Errorf("cleared while a run goes: %d", w.Code)
	}
	if err := os.Remove(filepath.Join(root, ".ai", "state", "kickoff.lock")); err != nil {
		t.Fatal(err)
	}
	w := do(t, s, http.MethodPost, base+"/health/clean", `{"clean_key": "state"}`)
	cleaned := decode[CleanView](t, w)
	if w.Code != http.StatusOK || len(cleaned.Results) == 0 {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	for _, r := range cleaned.Results {
		if !r.Done {
			t.Errorf("not cleared: %+v", r)
		}
	}
	for _, c := range decode[struct {
		State []CheckView `json:"state"`
	}](t, do(t, s, http.MethodGet, base+"/health", "")).State {
		if c.ID == "loop-count" {
			t.Errorf("the loop count is still there: %+v", c)
		}
	}
}

// Every key a check of what earlier runs left behind gives clears
// something, and clears what that check found.
func TestHealth_EveryCleanKeyClears(t *testing.T) {
	s, root, base := added(t, nil)
	old := time.Now().Add(-2 * time.Hour)
	write(t, root, ".ai/state/loop_count", "7\n")
	write(t, root, ".ai/state/attempts/issue-12", "2\n")
	if err := stopmark.Write(root, "the workbench", stopmark.ByUser); err != nil {
		t.Fatal(err)
	}
	write(t, root, ".ai/state/kickoff.lock", `{"pid": 1, "hostname": "here"}`)
	write(t, root, ".ai/docs/evaluate.md", "old\n")
	for i := range 11 {
		write(t, root, fmt.Sprintf(".ai/state/tmp/ticket-%d.md", i), "ticket\n")
	}
	for i := range 21 {
		write(t, root, fmt.Sprintf(".ai/state/principal/sessions/s-%d.json", i), "{}\n")
	}
	write(t, root, ".ai/state/left.tmp", "x")
	for _, file := range []string{".ai/state/kickoff.lock", ".ai/state/left.tmp"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(file)), old, old); err != nil {
			t.Fatal(err)
		}
	}

	cleanable := map[string]string{}
	for _, c := range doctor.New(root).RunAll(context.Background()) {
		if c.CanClean {
			cleanable[c.ID] = c.CleanKey
		}
	}
	for _, id := range []string{"loop-count", "attempts", "stop-marker", "lock", "deprecated-file", "temp-tickets", "session-files", "orphan-tmp"} {
		key, ok := cleanable[id]
		if !ok {
			t.Errorf("%s is not found to be cleared", id)
			continue
		}
		if _, ok := cleaners[key]; !ok {
			t.Errorf("%s gives the key %q, which clears nothing", id, key)
			continue
		}
		if w := do(t, s, http.MethodPost, base+"/health/clean", `{"clean_key": "`+key+`"}`); w.Code != http.StatusOK {
			t.Errorf("clear %s: %d %s", id, w.Code, w.Body)
		}
	}
	for _, c := range doctor.New(root).RunAll(context.Background()) {
		if c.CanClean {
			t.Errorf("%s/%s is still there once cleared", c.ID, c.Found)
		}
	}
	// The one a label gives is GitHub's: it has a clearer of its own.
	if _, ok := cleaners["label:review-failed"]; !ok {
		t.Error("the review-failed label is not cleared")
	}
}
