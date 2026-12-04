package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The two settings of the person's Codex that a codex reading none of their
// configuration is told: where the login is kept, and the Windows sandbox
// mode. One that Codex does not name is not passed on.
func TestCodexLoginSettings(t *testing.T) {
	was := codexHome
	dir := t.TempDir()
	codexHome = func() string { return dir }
	t.Cleanup(func() { codexHome = was })
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if store, sandbox, err := CodexLoginSettings(); err != nil || store != "" || sandbox != "" {
		t.Fatalf("no configuration: %q, %q, %v", store, sandbox, err)
	}
	write("model = \"gpt-5.5\"\ncli_auth_credentials_store = \"keyring\" # Windows Credential Manager\n[windows]\nsandbox = \"elevated\"\n")
	if store, sandbox, err := CodexLoginSettings(); err != nil || store != "keyring" || sandbox != "elevated" {
		t.Fatalf("the keyring and a sandbox mode: %q, %q, %v", store, sandbox, err)
	}
	write("cli_auth_credentials_store = \"file\"\n")
	if store, sandbox, err := CodexLoginSettings(); err != nil || store != "file" || sandbox != "" {
		t.Fatalf("the file: %q, %q, %v", store, sandbox, err)
	}
	write("cli_auth_credentials_store = \"somewhere\\\" -c x=\\\"y\"\n")
	if _, _, err := CodexLoginSettings(); err == nil || !strings.Contains(err.Error(), "is not one codex names") {
		t.Fatalf("a place Codex does not name: %v", err)
	}
	write("[windows]\nsandbox = \"a b\"\n")
	if _, _, err := CodexLoginSettings(); err == nil || !strings.Contains(err.Error(), "is not one codex names") {
		t.Fatalf("a sandbox mode that is no word: %v", err)
	}
}
