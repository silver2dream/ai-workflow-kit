package codexcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The events of a run: the last message, what each turn took, and what
// failed, once though codex says it twice (as 0.177 does when the account
// has no credit left).
func TestReadEvents(t *testing.T) {
	events := `not an event
{"type":"thread.started","thread_id":"0199a"}
{"type":"item.completed","item":{"type":"agent_message","text":"first"}}
{"type":"turn.completed","usage":{"input_tokens":1000,"cached_input_tokens":800,"output_tokens":20,"reasoning_output_tokens":5}}
{"type":"item.completed","item":{"type":"agent_message","text":"last"}}
{"type":"turn.completed","usage":{"input_tokens":50,"cached_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0}}
{"type":"error","message":"Your workspace is out of credits."}
{"type":"turn.failed","error":{"message":"Your workspace is out of credits."}}
{"type":"item.failed","error":{"message":"another"}}
{broken
`
	r := ReadEvents([]byte(events))
	if r.Text != "last" || r.Usage != (Usage{Turns: 2, InputTokens: 250, CachedTokens: 800, OutputTokens: 35, Thinking: 5}) {
		t.Errorf("read %+v", r)
	}
	if want := []string{"error: Your workspace is out of credits.", "item.failed: another"}; !slices.Equal(r.Failed, want) {
		t.Errorf("failed %q", r.Failed)
	}
	if empty := ReadEvents(nil); empty.Text != "" || empty.Usage.Turns != 0 || len(empty.Failed) != 0 {
		t.Errorf("no events: %+v", empty)
	}
}

// The two settings read from a Codex configuration, and what is refused.
func TestSettings(t *testing.T) {
	home := t.TempDir()
	if store, _, err := CredentialStore(home); err != nil || store != "" {
		t.Errorf("no configuration: %q, %v", store, err)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("cli_auth_credentials_store = 'keyring' # mine\nmodel = \"x\"\n[windows]\nsandbox = \"elevated\"\n")
	store, _, err := CredentialStore(home)
	mode, _, err2 := WindowsSandbox(home)
	if err != nil || err2 != nil || store != "keyring" || mode != "elevated" {
		t.Errorf("store %q (%v), sandbox %q (%v)", store, err, mode, err2)
	}
	write("cli_auth_credentials_store = \"vault\"\nwindows.sandbox = \"a b\"\n")
	if _, _, err := CredentialStore(home); err == nil {
		t.Error("a place codex does not name was taken")
	}
	if _, _, err := WindowsSandbox(home); err == nil {
		t.Error("a sandbox mode that is no word was taken")
	}
	if !ValidEffort("") || !ValidEffort("minimal") || !ValidEffort("xhigh") || !ValidEffort("max") || !ValidEffort("ultra") || !ValidEffort("persistent") || ValidEffort("huge") {
		t.Error("ValidEffort")
	}
}
