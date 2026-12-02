package container

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// volumeDocker answers docker's volume commands.
type volumeDocker struct {
	calls [][]string
	list  string
	fail  map[string]error // "volume rm <name>", "volume create", "volume ls"
}

func (d *volumeDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }

func (d *volumeDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	key := strings.Join(args[:2], " ")
	if args[1] == "rm" {
		key += " " + args[len(args)-1]
	}
	if err := d.fail[key]; err != nil {
		return "", err
	}
	if key == "volume ls" {
		return d.list, nil
	}
	return "", nil
}

func (d *volumeDocker) said() string {
	var lines []string
	for _, c := range d.calls {
		lines = append(lines, strings.Join(c, " "))
	}
	return strings.Join(lines, "\n")
}

// A lane's cache volume is named and labeled for its project and issue, and
// one that is gone is removed already.
func TestCacheVolume(t *testing.T) {
	ctx := context.Background()
	d := &volumeDocker{}
	name, err := EnsureCache(ctx, d, "p1", 42)
	if err != nil || name != "awkit-cache-p1-42" || name != CacheVolume("p1", 42) {
		t.Fatalf("made %q, %v", name, err)
	}
	if !slices.Equal(d.calls[0], []string{"volume", "create", "--label", "awkit.project=p1", "--label", "awkit.issue=42", "awkit-cache-p1-42"}) {
		t.Fatalf("the volume made: %v", d.calls[0])
	}
	if err := RemoveCache(ctx, d, "p1", 42); err != nil || !slices.Equal(d.calls[1], []string{"volume", "rm", "--force", "awkit-cache-p1-42"}) {
		t.Fatalf("removed: %v, %v", d.calls[1], err)
	}
	gone := &volumeDocker{fail: map[string]error{"volume rm awkit-cache-p1-42": errors.New("Error: No such volume: awkit-cache-p1-42")}}
	if err := RemoveCache(ctx, gone, "p1", 42); err != nil {
		t.Fatalf("a volume that is gone: %v", err)
	}
	busy := &volumeDocker{fail: map[string]error{"volume rm awkit-cache-p1-42": errors.New("Error response from daemon: remove awkit-cache-p1-42: volume is in use")}}
	if err := RemoveCache(ctx, busy, "p1", 42); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("a volume in use: %v", err)
	}
	down := &volumeDocker{fail: map[string]error{"volume create": errors.New("cannot connect")}}
	if _, err := EnsureCache(ctx, down, "p1", 42); err == nil || !strings.Contains(err.Error(), "awkit-cache-p1-42") {
		t.Fatalf("docker down: %v", err)
	}
}

// The sweep removes the project's volumes whose lanes ended or are not in
// the engine's hands, keeps the others, and goes on past one it cannot
// remove.
func TestSweepCaches(t *testing.T) {
	ctx := context.Background()
	d := &volumeDocker{
		list: "awkit-cache-p1-1\t1\nawkit-cache-p1-2\t2\nawkit-cache-p1-3\t3\nawkit-cache-p1-x\t\n",
		fail: map[string]error{"volume rm awkit-cache-p1-3": errors.New("volume is in use")},
	}
	removed, err := SweepCaches(ctx, d, "p1", func(issue int) bool { return issue == 2 })
	if !slices.Equal(removed, []string{"awkit-cache-p1-1", "awkit-cache-p1-x"}) {
		t.Fatalf("removed %v", removed)
	}
	if err == nil || !strings.Contains(err.Error(), "awkit-cache-p1-3") {
		t.Fatalf("a volume that could not be removed: %v", err)
	}
	if !strings.Contains(d.said(), `volume ls --filter label=awkit.project=p1 --format {{.Name}}	{{.Label "awkit.issue"}}`) {
		t.Fatalf("listed:\n%s", d.said())
	}
	if strings.Contains(d.said(), "rm --force awkit-cache-p1-2") {
		t.Fatal("a live lane's volume was removed")
	}
	if _, err := SweepCaches(ctx, &volumeDocker{fail: map[string]error{"volume ls": errors.New("cannot connect")}}, "p1", nil); err == nil {
		t.Fatal("a list that failed")
	}
}

// Agents and the verify container run under one set of flags.
func TestRunArgs(t *testing.T) {
	args := RunArgs(RunSpec{
		Name: "awkit-verify-p1-1", Image: "awkit-agent:t", Labels: []string{"awkit.project=p1"}, Network: "awkit-net-p1-1",
		Mounts: []Mount{{Source: "/w", Target: Work}, {Source: "/ca.pem", Target: CAPath, ReadOnly: true}, {Source: "awkit-cache-p1-7", Target: Cache, Volume: true}},
		Env:    []string{"HTTPS_PROXY=http://egress:3128"}, Limits: []string{"--memory", "6g"},
	}, "sh", "-c", "go test ./...")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"run --rm --interactive --name awkit-verify-p1-1", "--label awkit.project=p1", "--network awkit-net-p1-1",
		"--user 1000:1000", "--cap-drop ALL", "--security-opt no-new-privileges", "--read-only",
		"--workdir /work", "--memory 6g",
		"--mount type=bind,source=/w,target=/work --mount", "type=bind,source=/ca.pem,target=" + CAPath + ",readonly",
		"--mount type=volume,source=awkit-cache-p1-7,target=/cache",
		"--env HOME=/home/agent --env HTTPS_PROXY=http://egress:3128",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the run lacks %q:\n%s", want, joined)
		}
	}
	if !slices.Equal(args[len(args)-4:], []string{"awkit-agent:t", "sh", "-c", "go test ./..."}) {
		t.Errorf("the image and command: %v", args[len(args)-4:])
	}
	if !slices.Contains(args, "/tmp:rw,exec,nosuid,nodev,size=2g") {
		t.Error("/tmp is not a tmpfs that runs what tests build")
	}
}
