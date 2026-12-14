package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

func TestContainerPath(t *testing.T) {
	run := filepath.Join(t.TempDir(), "run")
	cases := map[string]string{
		filepath.Join(run, "try-1", "claude-settings.json"): "/awkit/run/try-1/claude-settings.json",
		run:                         ContainerRun,
		filepath.Join(run+"x", "a"): filepath.Join(run+"x", "a"),
		filepath.Join(filepath.Dir(run), "other"): filepath.Join(filepath.Dir(run), "other"),
		"--print":           "--print",
		`{"type":"object"}`: `{"type":"object"}`,
	}
	for in, want := range cases {
		if got := containerPath(run, in); got != want {
			t.Errorf("containerPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContainerized(t *testing.T) {
	run := t.TempDir()
	work := t.TempDir()
	env := Envelope{Dir: work, Container: &Container{
		Image: "awkit-agent:t", Network: "awkit-net-p-1", Name: "awkit-agent-p-1",
		Labels: []string{"awkit.project=p", "awkit.owner=42"}, ReadOnly: true,
		Mounts: []Mount{{Source: "/host/ca.pem", Target: "/etc/awkit/ca.pem", ReadOnly: true}},
		Env:    []string{"HTTPS_PROXY=http://egress:3128", "CLAUDE_CODE_OAUTH_TOKEN=awkit-placeholder"},
		Limits: []string{"--memory", "6g"},
	}}
	settings := filepath.Join(run, "try-1", "claude-settings.json")
	asked := invocation{program: "claude", args: []string{"--print", "--settings", settings}, stdin: "the prompt", unenforced: []string{"x"}}
	spec, command := containerOf(env, asked, run, "awkit-agent-p-1-1")
	// It is started, once made and checked, with what the CLI is given.
	inv := started(asked, "awkit-agent-p-1-1")
	if inv.program != dockerProgram || inv.stdin != "the prompt" || !slices.Equal(inv.args, []string{"start", "--attach", "--interactive", "awkit-agent-p-1-1"}) || !slices.Equal(inv.unenforced, []string{"x"}) {
		t.Fatalf("invocation %+v", inv)
	}
	args := container.CreateArgs(spec, command...)
	for _, want := range [][]string{
		{"create", "--rm", "--interactive", "--name", "awkit-agent-p-1-1"},
		{"--label", "awkit.project=p"}, {"--label", "awkit.owner=42"},
		{"--network", "awkit-net-p-1"}, {"--user", "1000:1000"}, {"--cap-drop", "ALL"},
		{"--security-opt", "no-new-privileges"}, {"--read-only"}, {"--workdir", "/work"}, {"--memory", "6g"},
		{"--mount", "type=bind,source=" + work + ",target=/work,readonly"},
		{"--mount", "type=bind,source=" + run + ",target=/awkit/run"},
		{"--mount", "type=bind,source=/host/ca.pem,target=/etc/awkit/ca.pem,readonly"},
		{"--env", "HOME=/home/agent"}, {"--env", "CLAUDE_CODE_OAUTH_TOKEN=awkit-placeholder"},
		{"awkit-agent:t", "claude", "--print", "--settings", "/awkit/run/try-1/claude-settings.json"},
	} {
		if !hasSeq(args, want) {
			t.Fatalf("the docker run lacks %v:\n%v", want, args)
		}
	}
	if !slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "/tmp:") && slices.Contains(strings.Split(strings.TrimPrefix(a, "/tmp:"), ","), "exec")
	}) {
		t.Fatal("/tmp is not a tmpfs that runs what tests build")
	}
	env.Container.ReadOnly = false
	spec, command = containerOf(env, invocation{program: "codex"}, run, "n")
	if args := container.CreateArgs(spec, command...); !hasSeq(args, []string{"--mount", "type=bind,source=" + work + ",target=/work"}) {
		t.Fatalf("a role that writes got a read-only worktree: %v", args)
	}

	// Where the sandbox keeps the worktree in a volume, the container has
	// the volume at /work, and the folder of this computer nowhere: read
	// only for a role that only reads, as the folder is.
	env.Container.Work = "awkit-work-p-7"
	for _, readOnly := range []bool{false, true} {
		env.Container.ReadOnly = readOnly
		spec, command = containerOf(env, invocation{program: "codex"}, run, "n")
		args := container.CreateArgs(spec, command...)
		want := "type=volume,source=awkit-work-p-7,target=/work"
		if readOnly {
			want += ",readonly"
		}
		if !hasSeq(args, []string{"--mount", want}) || !hasSeq(args, []string{"--mount", "type=bind,source=" + run + ",target=/awkit/run"}) {
			t.Fatalf("a worktree in a volume (read only: %v): %v", readOnly, args)
		}
		if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "source="+work) }) {
			t.Fatalf("the worktree's folder is mounted beside its volume: %v", args)
		}
	}
}

func hasSeq(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// The image's CLI is asked what it supports, not this computer's.
func TestContainer_TheImagesFacts(t *testing.T) {
	env := Envelope{Container: &Container{Facts: Facts{
		ClaudeHelp:    "  --print  print\n  --json-schema <schema>\n dontAsk",
		ClaudeVersion: "2.1.332 (Claude Code)",
		CodexHelp:     "--output-schema --json",
	}}}
	if !env.claudeSupports("--json-schema") || env.claudeSupports("--effort") {
		t.Fatal("claude's options are not the image's")
	}
	if !env.claudeMentions("dontAsk") || !env.claudeAtLeast(2, 1, 295) || env.claudeAtLeast(2, 2, 0) {
		t.Fatal("claude's version is not the image's")
	}
	if !env.codexSupports("--output-schema") || env.codexSupports("--ephemeral") {
		t.Fatal("codex's options are not the image's")
	}
	// A version no computer's claude has: only the image's says it.
	env.Container.Facts.ClaudeVersion = "9.0.0 (Claude Code)"
	if !env.claudeAtLeast(9, 0, 0) {
		t.Fatal("claude's version is not the image's")
	}
}

// A reviewer in a container: docker runs the CLI, the hook is the script
// that asks the host, and the container is removed after.
func TestRunner_InAContainer(t *testing.T) {
	r, dir := fake(t, fakeReply{Stdout: claudeJSON(map[string]any{"structured_output": map[string]any{"count": 4}})})
	self, _ := os.Executable()
	was := dockerProgram
	dockerProgram = self
	t.Cleanup(func() { dockerProgram = was })
	t.Setenv("GO_AGENT_FAKE", "1")
	t.Setenv("GO_AGENT_DIR", dir)
	help := "--output-format --verbose --settings --setting-sources --tools --json-schema --strict-mcp-config --no-session-persistence dontAsk"
	run := t.TempDir()
	env := Envelope{
		Profile: Defaults(Reviewer, Profile{}), Dir: t.TempDir(), Prompt: "count", Schema: json.RawMessage(countSchema),
		StateRoot: t.TempDir(), Issue: 12, RunDir: run,
		Container: &Container{Image: "awkit-agent:t", Network: "net", Name: "awkit-agent-x", ReadOnly: true,
			Env:   []string{"CLAUDE_CODE_OAUTH_TOKEN=awkit-placeholder"},
			Facts: Facts{ClaudeHelp: strings.ReplaceAll(help, " ", "\n"), ClaudeVersion: "2.1.332"}},
	}
	res := r.Run(t.Context(), env)
	if res.Status != StatusOK || string(res.Output) != `{"count":4}` {
		t.Fatalf("result %+v", res)
	}
	got := calls(t, dir)
	if len(got) != 2 {
		t.Fatalf("%d calls, want the start of the container and its removal", len(got))
	}
	// The container is made first, checked, and started only then.
	made := created(t, dir)
	if len(made) != 1 {
		t.Fatalf("%d containers made, want one", len(made))
	}
	runArgs := made[0]
	if runArgs[0] != "create" || !hasSeq(runArgs, []string{"--name", "awkit-agent-x-1"}) || !hasSeq(runArgs, []string{"awkit-agent:t", "claude", "--print"}) {
		t.Fatalf("the container made: %v", runArgs)
	}
	if !slices.Equal(got[0].Args, []string{"start", "--attach", "--interactive", "awkit-agent-x-1"}) {
		t.Fatalf("the start: %v", got[0].Args)
	}
	if !hasSeq(runArgs, []string{"--settings", "/awkit/run/try-1/claude-settings.json"}) {
		t.Fatalf("the settings are not where the container sees them: %v", runArgs)
	}
	// The container mounts a folder of its own, not the run's, which may be
	// deeper than Docker Desktop mounts; it is gone after the run.
	var staged string
	for i, a := range runArgs {
		if i > 0 && runArgs[i-1] == "--mount" && strings.HasSuffix(a, ",target=/awkit/run") {
			staged = strings.TrimSuffix(strings.TrimPrefix(a, "type=bind,source="), ",target=/awkit/run")
		}
	}
	if staged == "" || filepath.Clean(staged) == filepath.Clean(run) || strings.HasPrefix(staged, run) {
		t.Fatalf("the container mounts %q for the run's files (the run's folder is %s)", staged, run)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("the container's folder is left after the run: %v", err)
	}
	if got[0].Stdin != "count" {
		t.Fatalf("the prompt: %q", got[0].Stdin)
	}
	if !slices.Equal(got[1].Args, []string{"rm", "--force", "awkit-agent-x-1"}) {
		t.Fatalf("the removal: %v", got[1].Args)
	}
	data, err := os.ReadFile(filepath.Join(run, "try-1", "claude-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `node \"/awkit/run/try-1/hook.js\"`) || strings.Contains(string(data), "guard tool") {
		t.Fatalf("the hook is not the container's: %s", data)
	}
	if script, err := os.ReadFile(filepath.Join(run, "try-1", "hook.js")); err != nil || !strings.Contains(string(script), "/awkit/hook") {
		t.Fatalf("the hook's script: %v", err)
	}
	if res.Expanded.Image != "awkit-agent:t" || !slices.Equal(res.Expanded.Env, []string{"CLAUDE_CODE_OAUTH_TOKEN"}) {
		t.Fatalf("expanded %+v", res.Expanded)
	}
	// The record says what the CLI in the container was given.
	if !hasSeq(res.Expanded.Args, []string{"--settings", "/awkit/run/try-1/claude-settings.json"}) {
		t.Fatalf("the recorded arguments are not the container's: %v", res.Expanded.Args)
	}
}

// What a container leaves in its folder is kept in the run's: its folders and
// files, not what a link names, and not past the limit of a file.
func TestKeepFiles(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(from, "try-1"), 0o755)
	os.WriteFile(filepath.Join(from, "try-1", "last-message.txt"), []byte("done"), 0o644)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(secret, []byte("this computer's"), 0o644)
	linked := os.Symlink(secret, filepath.Join(from, "try-1", "link.txt")) == nil
	if err := keepFiles(from, to); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(to, "try-1", "last-message.txt")); err != nil || string(data) != "done" {
		t.Fatalf("the answer was not kept: %q, %v", data, err)
	}
	if linked {
		if _, err := os.Lstat(filepath.Join(to, "try-1", "link.txt")); !os.IsNotExist(err) {
			t.Fatalf("a link the container made was kept: %v", err)
		}
	}
	big := filepath.Join(from, "big.bin")
	f, _ := os.Create(big)
	f.Truncate(keptFileBytes + 10)
	f.Close()
	if err := keepFiles(from, to); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(to, "big.bin")); err != nil || info.Size() != keptFileBytes {
		t.Fatalf("a big file: %v, %v", info, err)
	}

	// A file that cannot be kept is said, and the others are kept all the
	// same.
	again := t.TempDir()
	os.MkdirAll(filepath.Join(again, "try-1", "last-message.txt"), 0o755)
	err := keepFiles(from, again)
	if err == nil || !strings.Contains(err.Error(), "last-message.txt") {
		t.Fatalf("a file that could not be kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(again, "big.bin")); err != nil {
		t.Fatalf("the others were not kept: %v", err)
	}
}

// What a run's container left that could not be kept is on its record; the
// run itself is not failed for it, its answer was read before.
func TestRunner_InAContainer_WhatCouldNotBeKept(t *testing.T) {
	r, dir := fake(t, fakeReply{Stdout: claudeJSON(map[string]any{"structured_output": map[string]any{"count": 4}})})
	self, _ := os.Executable()
	was := dockerProgram
	dockerProgram = self
	t.Cleanup(func() { dockerProgram = was })
	t.Setenv("GO_AGENT_FAKE", "1")
	t.Setenv("GO_AGENT_DIR", dir)
	help := "--output-format --verbose --settings --setting-sources --tools --json-schema --strict-mcp-config --no-session-persistence dontAsk"
	run := t.TempDir()
	os.MkdirAll(filepath.Join(run, "try-1", "hook.js"), 0o755)
	state := t.TempDir()
	res := r.Run(t.Context(), Envelope{
		Profile: Defaults(Reviewer, Profile{}), Dir: t.TempDir(), Prompt: "count", Schema: json.RawMessage(countSchema),
		StateRoot: state, Issue: 12, RunDir: run,
		Container: &Container{Image: "awkit-agent:t", Network: "net", Name: "awkit-agent-x", ReadOnly: true,
			Facts: Facts{ClaudeHelp: strings.ReplaceAll(help, " ", "\n"), ClaudeVersion: "2.1.332"}},
	})
	if res.Status != StatusOK || !strings.Contains(res.Unkept, "hook.js") {
		t.Fatalf("result %+v", res)
	}
	if record := readEvents(t, state); !strings.Contains(record, `"unkept":"`) || !strings.Contains(record, "hook.js") {
		t.Fatalf("the record does not say what was not kept:\n%s", record)
	}
	if _, err := os.Stat(filepath.Join(run, "try-1", "claude-settings.json")); err != nil {
		t.Fatalf("the files that could be kept were not: %v", err)
	}
}

// In a container on Windows, Codex runs in Linux: no Windows sandbox is
// asked of it.
func TestCodex_InAContainerOnWindows(t *testing.T) {
	r, dir := fake(t, fakeReply{Stdout: `{"type":"item.completed","item":{"type":"agent_message","text":"done"}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`})
	goos = "windows"
	self, _ := os.Executable()
	was := dockerProgram
	dockerProgram = self
	t.Cleanup(func() { dockerProgram = was })
	t.Setenv("GO_AGENT_FAKE", "1")
	t.Setenv("GO_AGENT_DIR", dir)
	env := Envelope{
		Profile: Defaults(Resolver, Profile{Backend: Codex}), Dir: t.TempDir(), Prompt: "resolve", StateRoot: t.TempDir(),
		Container: &Container{Image: "i", Network: "n", Name: "c", Facts: Facts{CodexHelp: "--ask-for-approval --sandbox --ignore-user-config --json --output-last-message"}},
	}
	env.Profile.Backend = Codex
	// Nor where this computer keeps Codex's login: in the container it
	// reads the one awkit gives it, in a file.
	if err := os.WriteFile(filepath.Join(codexHome(), "config.toml"), []byte("cli_auth_credentials_store = \"keyring\"\n[windows]\nsandbox = \"elevated\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := r.Run(t.Context(), env)
	if res.Status != StatusOK {
		t.Fatalf("result %+v", res)
	}
	args := strings.Join(created(t, dir)[0], " ")
	if strings.Contains(args, "windows.sandbox") || strings.Contains(args, "cli_auth_credentials_store") || !strings.Contains(args, "i codex -a never exec") {
		t.Fatalf("codex in a container: %s", args)
	}
	// Its own sandbox does not start in a container: the container is it.
	if !strings.Contains(args, "--sandbox danger-full-access") {
		t.Fatalf("codex in a container keeps a sandbox that cannot start there: %s", args)
	}
	if !slices.ContainsFunc(res.Expanded.Unenforced, func(u string) bool { return strings.Contains(u, "its container holds the commands") }) {
		t.Fatalf("unenforced: %v", res.Expanded.Unenforced)
	}
}

// inAContainer runs the reviewer in a container of the fake docker, and
// gives its result and the folder the fake kept its calls in.
func inAContainer(t *testing.T) (Result, string) {
	t.Helper()
	r, dir := fake(t, fakeReply{Stdout: claudeJSON(map[string]any{"structured_output": map[string]any{"count": 4}})})
	self, _ := os.Executable()
	was := dockerProgram
	dockerProgram = self
	t.Cleanup(func() { dockerProgram = was })
	t.Setenv("GO_AGENT_FAKE", "1")
	t.Setenv("GO_AGENT_DIR", dir)
	help := "--output-format --verbose --settings --setting-sources --tools --json-schema --strict-mcp-config --no-session-persistence dontAsk"
	res := r.Run(t.Context(), Envelope{
		Profile: Defaults(Reviewer, Profile{}), Dir: t.TempDir(), Prompt: "count", Schema: json.RawMessage(countSchema),
		StateRoot: t.TempDir(), Issue: 12, RunDir: t.TempDir(),
		Container: &Container{Image: "awkit-agent:t", Network: "net", Name: "awkit-agent-x", ReadOnly: true, Limits: []string{"--memory", "6g"},
			Facts: Facts{ClaudeHelp: strings.ReplaceAll(help, " ", "\n"), ClaudeVersion: "2.1.332"}},
	})
	return res, dir
}

// A container docker made that is not the one asked for runs nothing: the
// CLI is not started in it, it is removed, and the run is refused (a person
// looks at it; trying again would make the same container).
func TestRunner_AContainerThatIsNotWhatWasAsked(t *testing.T) {
	for name, tc := range map[string]struct{ tamper, want string }{
		"a capability more":         {`"CapAdd":null=>"CapAdd":["NET_RAW"]`, "it has the capability NET_RAW, which was not asked for"},
		"a root it can write":       {`"ReadonlyRootfs":true=>"ReadonlyRootfs":false`, "its root is not read only"},
		"more memory":               {`"Memory":6442450944=>"Memory":0`, "its limit of memory is 0, not 6442450944"},
		"the worktree it may write": {`"Destination":"/work","Name":"","RW":false=>"Destination":"/work","Name":"","RW":true`, "its mount at /work is writable, and was asked for read only"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GO_AGENT_TAMPER", tc.tamper)
			res, dir := inAContainer(t)
			if res.Status != StatusRefused || !strings.Contains(res.Error, "the container is not the one that was asked for (awkit-agent-x-1), and nothing was started in it") || !strings.Contains(res.Error, tc.want) {
				t.Fatalf("result %+v", res)
			}
			got := calls(t, dir)
			for _, c := range got {
				if c.Args[0] == "start" {
					t.Fatalf("the container was started: %v", got)
				}
			}
			if len(got) == 0 || !slices.Equal(got[0].Args, []string{"rm", "--force", "awkit-agent-x-1"}) {
				t.Fatalf("the container was not removed: %v", got)
			}
		})
	}
	// The check is the one of the container's own spec: with nothing
	// changed, the same run goes through.
	if res, _ := inAContainer(t); res.Status != StatusOK {
		t.Fatalf("a container made as asked: %+v", res)
	}
}

// A container docker could not make is a failure of the run, to be tried
// again, and not a refusal.
func TestRunner_AContainerDockerDidNotMake(t *testing.T) {
	t.Setenv("GO_AGENT_NO_CREATE", "1")
	res, dir := inAContainer(t)
	if res.Status != StatusFailed || !strings.Contains(res.Error, "docker did not make the container awkit-agent-x-1") || !strings.Contains(res.Error, "no such image") {
		t.Fatalf("result %+v", res)
	}
	if got := calls(t, dir); len(got) != 0 {
		t.Fatalf("docker was asked more: %v", got)
	}
}
