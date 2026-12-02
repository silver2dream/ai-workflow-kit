package guard

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPolicyAnswer(t *testing.T) {
	p := Policy{Role: RoleImplementer, Protected: []string{"develop"}}
	if v := p.Answer([]byte(`{"tool_name":"Read","tool_input":{"file_path":"/work/a.go"},"cwd":"/work"}`)); v.Result == Block {
		t.Fatalf("a read was refused: %+v", v)
	}
	v := p.Answer([]byte(`{"tool_name":"Bash","tool_input":{"command":"git push origin develop"},"cwd":"/work"}`))
	if v.Result != Block || v.Stage != StageTool || !strings.HasPrefix(v.Rule, PolicyVersion) {
		t.Fatalf("a push was let through: %+v", v)
	}
	for _, bad := range []string{``, `not json`, `{"tool_input":{}}`} {
		if v := p.Answer([]byte(bad)); v.Result != Block || v.Rule != PolicyVersion+"#unreadable" || v.Class != Security {
			t.Fatalf("%q: %+v", bad, v)
		}
	}
}

func TestHook_Remote(t *testing.T) {
	h := Hook{Awkit: "C:/tools/awkit.exe", Role: RoleImplementer, Remote: "/awkit/run/try-1/hook.js"}
	if got := h.Command(); got != `node "/awkit/run/try-1/hook.js"` {
		t.Fatalf("Command() = %q", got)
	}
	if !strings.Contains(RemoteHookScript, "/awkit/hook") || !strings.Contains(RemoteHookScript, `host: "egress"`) || !strings.Contains(RemoteHookScript, "process.exit(2)") {
		t.Fatal("the remote hook's script does not ask the proxy, or does not refuse")
	}
}

// The container's hook script, run by node against a server that answers as
// the proxy would: it lets a call go only when told allow is true, and
// refuses with the reason, a reply it cannot read, a refused status and a
// proxy it cannot reach.
func TestRemoteHookScript_Runs(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	var got []string
	var mu sync.Mutex
	reply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		switch {
		case strings.Contains(string(body), "allowed"):
			reply(w, 200, `{"allow":true,"reason":""}`)
		case strings.Contains(string(body), "truthy"):
			reply(w, 200, `{"allow":"yes"}`)
		case strings.Contains(string(body), "garbled"):
			reply(w, 200, `not json`)
		case strings.Contains(string(body), "failing"):
			reply(w, 500, `{"allow":true}`)
		default:
			reply(w, 200, `{"allow":false,"reason":"a push to develop is not allowed"}`)
		}
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	script := func(port int) string {
		s := strings.Replace(RemoteHookScript, `host: "egress", port: 3128`, fmt.Sprintf(`host: "127.0.0.1", port: %d`, port), 1)
		if s == RemoteHookScript {
			t.Fatal("the script's address is not where the test looks for it")
		}
		path := filepath.Join(t.TempDir(), "hook.js")
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(path, input string) (int, string) {
		cmd := exec.Command(node, path)
		cmd.Stdin = strings.NewReader(input)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stderr.String()
	}
	path := script(port)
	if code, _ := run(path, `{"tool_name":"Read","note":"allowed"}`); code != 0 {
		t.Fatalf("an allowed call exited %d", code)
	}
	mu.Lock()
	sent := append([]string{}, got...)
	mu.Unlock()
	if len(sent) != 1 || sent[0] != `POST /awkit/hook {"tool_name":"Read","note":"allowed"}` {
		t.Fatalf("what the proxy was sent: %q", sent)
	}
	if code, stderr := run(path, `{"tool_name":"Bash"}`); code != 2 || !strings.Contains(stderr, "AWK guard: a push to develop is not allowed") {
		t.Fatalf("a refused call: exit %d, %q", code, stderr)
	}
	for _, input := range []string{`{"truthy":1}`, `{"garbled":1}`, `{"failing":1}`} {
		if code, _ := run(path, input); code != 2 {
			t.Fatalf("%s: exit %d, want 2", input, code)
		}
	}
	// Nothing listening: the call is refused, not let through.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if code, stderr := run(script(closed), `{"tool_name":"Bash"}`); code != 2 || !strings.Contains(stderr, "cannot be reached") {
		t.Fatalf("no proxy: exit %d, %q", code, stderr)
	}
	// A script that fails in a way of its own (here node refuses the port)
	// still refuses: Claude Code lets a call through on any exit but 2.
	if code, stderr := run(script(99999), `{"tool_name":"Bash"}`); code != 2 || !strings.Contains(stderr, "the check failed") {
		t.Fatalf("a script that fails: exit %d, %q", code, stderr)
	}
}
