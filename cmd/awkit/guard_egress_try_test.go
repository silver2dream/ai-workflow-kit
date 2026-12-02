package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// tryDocker answers as docker would for a try, and runs nothing.
type tryDocker struct {
	calls  [][]string
	built  bool
	runErr error
	fail   map[string]error
}

func (d *tryDocker) Run(_ context.Context, _ io.Reader, _ io.Writer, args ...string) error {
	d.calls = append(d.calls, args)
	return d.runErr
}

func (d *tryDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	key := args[0]
	if len(args) > 1 && (args[0] == "network" || args[0] == "image") {
		key += " " + args[1]
	}
	if err := d.fail[key]; err != nil {
		return "", err
	}
	switch key {
	case "image ls":
		if d.built {
			return "sha256:abc\n", nil
		}
		return "", nil
	case "info":
		return "Docker Desktop\n", nil
	}
	return "", nil
}

func (d *tryDocker) said() []string {
	var out []string
	for _, c := range d.calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func indexOf(said []string, prefix string) int {
	return slices.IndexFunc(said, func(s string) bool { return strings.HasPrefix(s, prefix) })
}

// tryProject is a project a try runs in, with the authority in a folder of
// the test's and logins of the test's.
func tryProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".ai"), 0o755)
	cfg := "version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: typescript}\ngit: {integration_branch: develop}\n"
	if err := os.WriteFile(layout.Config(root), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(egress.DirEnv, filepath.Join(t.TempDir(), "egress"))
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	auth, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": "real-secret", "account_id": "acct-1"}})
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), auth, 0o600)
	was := loginHost
	t.Cleanup(func() { loginHost = was })
	loginHost = func() *egress.HostLogins {
		return &egress.HostLogins{Home: home, Getenv: func(string) string { return "" }}
	}
	return root
}

func TestTryArgs(t *testing.T) {
	root := tryProject(t)
	setup := func(backend, login string) *egressSetup {
		fs, f := newEgressFlags("t")
		fs.Parse([]string{"--state-root", root, "--backend", backend, "--codex-login", login})
		s, code := setupEgress(f)
		if s == nil {
			t.Fatalf("setup: exit %d", code)
		}
		return s
	}
	work := t.TempDir()
	r, err := tryArgs(setup("claude-code", "chatgpt"), "p-1", "p", "awkit-net-p-1", "awkit-agent:t", work, []string{"npm", "view", "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(r.placeholders)
	args := r.args
	for _, want := range [][]string{
		{"run", "--rm", "--name", "awkit-try-p-1"}, {"--network", "awkit-net-p-1"}, {"--user", "1000:1000"},
		{"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"},
		{"--env", "CLAUDE_CODE_OAUTH_TOKEN=" + egress.Placeholder}, {"--env", "HTTPS_PROXY=http://egress:3128"},
		{"--env", "SSL_CERT_FILE=" + container.CAPath}, {"awkit-agent:t", "npm", "view", "x"},
	} {
		if !hasRun(args, want) {
			t.Fatalf("the run lacks %v:\n%v", want, args)
		}
	}
	mounts := strings.Join(args, " ")
	if !strings.Contains(mounts, "target="+container.CAPath+",readonly") || !strings.Contains(mounts, "target=/work") {
		t.Fatalf("mounts: %s", mounts)
	}
	if strings.Contains(mounts, "CODEX_HOME") || strings.Contains(mounts, "real-secret") {
		t.Fatalf("Claude's run holds Codex's login: %s", mounts)
	}

	r, err = tryArgs(setup("codex", "chatgpt"), "p-2", "p", "n", "i", "", []string{"codex", "exec", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(r.placeholders)
	if !hasRun(r.args, []string{"--env", "CODEX_HOME=/awkit/codex"}) || !strings.Contains(strings.Join(r.args, " "), "target=/awkit/codex") {
		t.Fatalf("Codex's run: %v", r.args)
	}
	data, err := os.ReadFile(filepath.Join(r.placeholders, "codex", "auth.json"))
	if err != nil || strings.Contains(string(data), "real-secret") || !strings.Contains(string(data), "acct-1") {
		t.Fatalf("Codex's placeholder: %s, %v", data, err)
	}
	if strings.Contains(strings.Join(r.args, " "), "target=/work") {
		t.Fatal("a work folder was mounted though none was given")
	}

	r, err = tryArgs(setup("codex", "api-key"), "p-3", "p", "n", "i", "", []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(r.placeholders)
	if !hasRun(r.args, []string{"--env", "OPENAI_API_KEY=" + egress.Placeholder}) || strings.Contains(strings.Join(r.args, " "), "CODEX_HOME") {
		t.Fatalf("Codex with a key: %v", r.args)
	}
}

func hasRun(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestCmdGuardEgressTry(t *testing.T) {
	root := tryProject(t)
	was := egressDocker
	defer func() { egressDocker = was }()

	d := &tryDocker{}
	egressDocker = d
	if code := cmdGuardEgress([]string{"try", "--state-root", root, "--", "true"}); code != 1 {
		t.Fatalf("an image not built: exit %d", code)
	}
	if indexOf(d.said(), "network create") >= 0 {
		t.Fatal("a network was made for an image not built")
	}

	d = &tryDocker{built: true}
	egressDocker = d
	if code := cmdGuardEgress([]string{"try", "--state-root", root, "--", "npm", "view", "x"}); code != 0 {
		t.Fatalf("exit %d:\n%s", code, strings.Join(d.said(), "\n"))
	}
	said := d.said()
	order := []string{"ps --all", "network ls", "info", "network create --internal", "run --detach --name awkit-relay-", "network connect --alias egress", "exec awkit-relay-", "run --rm --name awkit-try-", "rm --force awkit-try-", "rm --force awkit-relay-", "network rm awkit-net-"}
	last := -1
	for _, step := range order {
		i := indexOf(said, step)
		if i < 0 || i < last {
			t.Fatalf("%q is not where it belongs:\n%s", step, strings.Join(said, "\n"))
		}
		last = i
	}

	d = &tryDocker{built: true, runErr: errors.New("the docker run broke")}
	egressDocker = d
	if code := cmdGuardEgress([]string{"try", "--state-root", root, "--", "false"}); code != 1 {
		t.Fatalf("a run that broke: exit %d", code)
	}
	if indexOf(d.said(), "network rm awkit-net-") < 0 {
		t.Fatal("a run that broke left its network behind")
	}

	d = &tryDocker{built: true, fail: map[string]error{"exec": errors.New("connection refused")}}
	egressDocker = d
	if code := cmdGuardEgress([]string{"try", "--state-root", root, "--", "true"}); code != 1 {
		t.Fatalf("a relay that cannot reach the proxy: exit %d", code)
	}
	said = d.said()
	if indexOf(said, "run --rm") >= 0 || indexOf(said, "network rm awkit-net-") < 0 {
		t.Fatalf("a relay that cannot reach the proxy: %s", strings.Join(said, "\n"))
	}

	if code := cmdGuardEgress([]string{"try", "--state-root", root}); code != 2 {
		t.Fatalf("no command: exit %d", code)
	}
}
