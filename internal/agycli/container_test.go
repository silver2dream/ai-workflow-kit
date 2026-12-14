package agycli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The folder a container's agy is given (design.md §5.5, "設計（5.2b）"): the
// agents and settings of this computer's, a hook that asks this computer
// through the proxy, and a login that is a placeholder and outlasts the run.
func TestPrepareContainer(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	if err := PrepareContainer(dir, "awkit-placeholder", now); err != nil {
		t.Fatal(err)
	}
	var hooks map[string]struct {
		PreToolUse []struct {
			Matcher string
			Hooks   []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "config", "hooks.json"))
	if err != nil || json.Unmarshal(data, &hooks) != nil {
		t.Fatalf("hooks.json: %v\n%s", err, data)
	}
	h := hooks["awkit-command-policy"].PreToolUse
	if len(hooks) != 1 || len(h) != 1 || h[0].Matcher != "*" || h[0].Hooks[0].Command != "node /awkit/agy/hook.js" || h[0].Hooks[0].Timeout != 30 {
		t.Errorf("hooks.json:\n%s", data)
	}
	if ContainerHookCommand != "node "+ContainerDir+"/hook.js" {
		t.Errorf("the hook's command: %q", ContainerHookCommand)
	}
	if script, _ := os.ReadFile(filepath.Join(dir, "hook.js")); string(script) != RemoteHookScript {
		t.Errorf("hook.js:\n%s", script)
	}
	// The login: only the placeholder, as agy keeps a login in a file, good
	// for a year (agy renews none in the container).
	var login struct {
		Token struct {
			Access  string `json:"access_token"`
			Type    string `json:"token_type"`
			Refresh string `json:"refresh_token"`
			Expiry  string `json:"expiry"`
		} `json:"token"`
		Method string `json:"auth_method"`
		Email  string `json:"id_token_email"`
	}
	data, err = os.ReadFile(filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token"))
	if err != nil || json.Unmarshal(data, &login) != nil {
		t.Fatalf("the login: %v\n%s", err, data)
	}
	if login.Token.Access != "awkit-placeholder" || login.Token.Refresh != "awkit-placeholder" || login.Token.Type != "Bearer" ||
		login.Token.Expiry != "2027-12-07T09:00:00Z" || login.Method != "consumer" || login.Email != "placeholder@awkit.invalid" {
		t.Errorf("the login:\n%s", data)
	}
	if LoginFile != "antigravity-cli/antigravity-oauth-token" || ForceFileLogin != "AGY_CLI_FORCE_FILE_TOKEN_STORAGE" {
		t.Error("where agy keeps a login in a file")
	}
	// The agents and the settings of this computer's folder.
	agent, _ := os.ReadFile(filepath.Join(dir, "config", "agents", "awk-shell-json", "agent.md"))
	settings, _ := os.ReadFile(filepath.Join(dir, "antigravity-cli", "settings.json"))
	if !strings.Contains(string(agent), "tools: [read_file, edit_file, write_file, run_command, finish]") || !strings.Contains(string(settings), `"toolPermission": "always-proceed"`) {
		t.Errorf("the folder:\n%s\n%s", agent, settings)
	}
	// What holds agy to the policy is there to be mounted read only.
	if !slices.Equal(ContainerReadOnly, []string{"hook.js", "config/hooks.json", "config/agents", "antigravity-cli/settings.json"}) {
		t.Errorf("read only: %v", ContainerReadOnly)
	}
	for _, name := range ContainerReadOnly {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, want := ContainerEnv("/etc/awkit/ca.pem"), []string{"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "AGY_CA_CERT=/etc/awkit/ca.pem", "AGY_CLI_DISABLE_AUTO_UPDATE=true"}; !slices.Equal(got, want) {
		t.Errorf("ContainerEnv = %q", got)
	}
	// This computer's folder has neither the hook's script nor a login.
	host := t.TempDir()
	if err := Prepare(host, "/usr/local/bin/awkit"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hook.js", LoginFile} {
		if _, err := os.Stat(filepath.Join(host, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("this computer's folder has %s: %v", name, err)
		}
	}
}

// The hook of a container's agy asks the proxy and answers as agy reads a
// hook: allow, or deny with the reason, always with exit status 0, and a
// deny whenever the check does not clearly allow. Run on the node of this
// computer, against a server that stands for the proxy.
func TestRemoteHookScript_Runs(t *testing.T) {
	if !strings.Contains(RemoteHookScript, `host: "egress", port: 3128, path: "/awkit/hook"`) || strings.Contains(RemoteHookScript, "process.exit(2)") {
		t.Fatal("the script's address, or an exit status agy would read as a failed hook")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	var got []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		reply := func(status int, body string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
		switch {
		case strings.Contains(string(body), "allowed"):
			reply(200, `{"allow":true,"reason":""}`)
		case strings.Contains(string(body), "truthy"):
			reply(200, `{"allow":"yes"}`)
		case strings.Contains(string(body), "garbled"):
			reply(200, `not json`)
		case strings.Contains(string(body), "failing"):
			reply(500, `{"allow":true}`)
		case strings.Contains(string(body), "silent"):
			reply(200, `{"allow":false}`)
		default:
			reply(200, `{"allow":false,"reason":"git push is the runner's to do (tool-policy/1#git-push)"}`)
		}
	}))
	defer srv.Close()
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
	type answer struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	run := func(path, input string) answer {
		t.Helper()
		cmd := exec.Command(node, path)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("the hook did not end with status 0 (agy lets a call through then): %v\n%s", err, out)
		}
		var a answer
		if err := json.Unmarshal(out, &a); err != nil || strings.Count(string(out), "\n") != 1 {
			t.Fatalf("not agy's answer: %q (%v)", out, err)
		}
		return a
	}
	path := script(srv.Listener.Addr().(*net.TCPAddr).Port)
	call := `{"toolCall":{"name":"run_command","args":{"CommandLine":"ls"}},"cwd":"/work","stepIdx":2,"note":"allowed"}`
	if a := run(path, call); a != (answer{Decision: "allow"}) {
		t.Errorf("an allowed call: %+v", a)
	}
	if len(got) != 1 || got[0] != "POST /awkit/hook "+call {
		t.Errorf("what the proxy was asked: %q", got)
	}
	if a := run(path, `{"toolCall":{"name":"run_command"}}`); a.Decision != "deny" || a.Reason != "AWK guard: git push is the runner's to do (tool-policy/1#git-push)" {
		t.Errorf("a refused call: %+v", a)
	}
	for note, want := range map[string]string{
		"truthy":  "AWK guard: the call is not allowed",
		"silent":  "AWK guard: the call is not allowed",
		"failing": "AWK guard: the call is not allowed",
		"garbled": "AWK guard: the check did not answer, so the call is not allowed",
	} {
		if a := run(path, `{"note":"`+note+`"}`); a.Decision != "deny" || a.Reason != want {
			t.Errorf("%s: %+v, want %q", note, a, want)
		}
	}
	// A proxy that cannot be reached.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if a := run(script(free), call); a.Decision != "deny" || a.Reason != "AWK guard: the check cannot be reached, so the call is not allowed" {
		t.Errorf("no proxy: %+v", a)
	}
}

// The record of the calls the policy was asked about, and what a run's
// output names that is not on it.
func TestChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), CheckedFile)
	calls := []Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: false}}
	for _, c := range calls {
		if err := AppendChecked(path, c); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != `{"step":2,"tool":"write_file","allowed":true}`+"\n"+`{"step":4,"tool":"run_command","allowed":false}`+"\n" {
		t.Fatalf("the record: %v\n%s", err, data)
	}
	if string(EncodeChecked(calls)) != string(data) || len(EncodeChecked(nil)) != 0 {
		t.Error("EncodeChecked")
	}
	if got := ReadChecked(data); !reflect.DeepEqual(got, calls) {
		t.Errorf("ReadChecked = %+v", got)
	}
	// Lines that are no call are none; the rest are read.
	mixed := "\nnot json\n{\"step\":3}\n" + `{"step":9,"tool":"read_file","allowed":true}` + "\r\n{\"tool\":\"\"}\n"
	if got := ReadChecked([]byte(mixed)); !reflect.DeepEqual(got, []Checked{{Step: 9, Tool: "read_file", Allowed: true}}) {
		t.Errorf("ReadChecked of a mixed record = %+v", got)
	}
	if err := AppendChecked(filepath.Join(t.TempDir(), "no", "folder", CheckedFile), calls[0]); err == nil {
		t.Error("a record that cannot be written")
	}
	if CheckedFile != "agy-checked.jsonl" || EnvChecked != "AWKIT_GUARD_CHECKED" {
		t.Error("the record's names")
	}

	// A run's tool steps: each once, in order; other events are none.
	stdout := strings.Join([]string{
		`warning: something`,
		`{"event":"init","conversation_id":"c"}`,
		`{"event":"step_update","step_update":{"step_type":"user_input","step_index":0}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":2,"tool_name":"write_file","state":"ACTIVE"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":2,"tool_name":"write_file","state":"DONE"}}`,
		`{"event":"step_update","step_update":{"step_type":"agent_response","step_index":3,"tool_name":"run_command"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":4,"tool_name":"run_command","state":"ERROR"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":6,"tool_name":""}}`,
		`{"event":"other","step_update":{"step_type":"tool","step_index":7,"tool_name":"run_command"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":8,"tool_name":"finish"}}`,
		`{"event":"result","result":{"status":"SUCCESS"}}`,
	}, "\n")
	steps := ToolSteps([]byte(stdout))
	want := []ToolStep{{2, "write_file"}, {4, "run_command"}, {8, "finish"}}
	if !slices.Equal(steps, want) {
		t.Fatalf("ToolSteps = %+v", steps)
	}
	if len(ToolSteps(nil)) != 0 {
		t.Error("the steps of no output")
	}
	aside := func(tool string) bool { return tool == "finish" }
	for _, c := range []struct {
		why     string
		checked []Checked
		exempt  func(string) bool
		missing []ToolStep
	}{
		{"all checked", []Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: false}}, aside, nil},
		{"none checked", nil, aside, want[:2]},
		{"no tool is exempt", []Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: true}}, nil, want[2:]},
		{"the same tool at another step", []Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 5, Tool: "run_command", Allowed: true}}, aside, want[1:2]},
		{"another tool at the same step", []Checked{{Step: 2, Tool: "run_command", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: true}}, aside, want[:1]},
	} {
		if got := Unchecked(steps, c.checked, c.exempt); !slices.Equal(got, c.missing) {
			t.Errorf("%s: %+v, want %+v", c.why, got, c.missing)
		}
	}
}
