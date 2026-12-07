package egress

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CLIRenewer renews a login by running the backend's CLI on this computer,
// the way the user's own use of it would (measured with fake logins on
// 2026-12-02):
//
//   - Claude Code renews an expired login when it starts: `claude auth
//     status` does, and asks no model.
//   - Codex renews only when it is about to use an expired login: `codex
//     login status` does not, so a tiny `codex exec` is run, which spends
//     one small request every ten days or so.
//   - agy renews an expired login when it uses it: `agy usage` (its quota)
//     does, and asks no model (measured with the real login on 2026-12-07).
//     An agy asked to show an expired login to awkit's proxy does not renew
//     it: it asks to be signed in again. So it is asked to renew first.
//
// Each runs in its own folder with the user's environment, less what would
// point the CLI elsewhere or at another login.
type CLIRenewer struct {
	// Dir is the folder the CLI runs in; "" is a new temporary folder.
	Dir string
	// Run runs a command and returns what it printed; nil runs it.
	Run func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)
	// Environ is the environment the CLI is given before the cleaning; nil
	// is os.Environ.
	Environ func() []string
}

// The commands that make each CLI renew its login, and how long each may
// take.
var renewals = map[string]struct {
	program string
	args    []string
	wait    time.Duration
}{
	BackendClaude: {"claude", []string{"auth", "status"}, time.Minute},
	BackendCodex:  {"codex", []string{"exec", "--skip-git-repo-check", "--ephemeral", "--sandbox", "read-only", "Reply with the word OK and nothing else."}, 3 * time.Minute},
	BackendAgy:    {"agy", []string{"usage"}, time.Minute},
}

// notForRenewal are the variables a CLI renewing its own login must not
// see: they would send it to another address, give it another login, or tie
// it to the session of a CLI awkit itself runs in.
var notForRenewal = []string{
	"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	"OPENAI_BASE_URL", "OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_CA_CERTIFICATE",
	"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ATTENDED",
	// agy's: another login (a key, Google Cloud's), or one kept in a file.
	"GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL", "AGY_ADC_AUTH", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE",
}

// Renew runs the backend's CLI so that it renews its login.
func (r CLIRenewer) Renew(ctx context.Context, backend string) error {
	how, ok := renewals[backend]
	if !ok {
		return fmt.Errorf("no way to renew the login of %q", backend)
	}
	dir := r.Dir
	if dir == "" {
		tmp, err := os.MkdirTemp("", "awkit-renew-")
		if err != nil {
			return fmt.Errorf("renew %s's login: %w", backend, err)
		}
		defer os.RemoveAll(tmp)
		dir = tmp
	}
	ctx, cancel := context.WithTimeout(ctx, how.wait)
	defer cancel()
	run := r.Run
	if run == nil {
		run = runCommand
	}
	out, err := run(ctx, dir, r.env(), how.program, how.args...)
	if err != nil {
		return fmt.Errorf("renew %s's login (%s %s): %w: %s", backend, how.program, strings.Join(how.args[:1], " "), err, clip(strings.TrimSpace(string(out)), 300))
	}
	return nil
}

func (r CLIRenewer) env() []string {
	environ := os.Environ
	if r.Environ != nil {
		environ = r.Environ
	}
	var env []string
	for _, kv := range environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, no := range notForRenewal {
			if strings.EqualFold(name, no) {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	return env
}

func runCommand(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = nil
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}
