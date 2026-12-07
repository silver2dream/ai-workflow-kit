package egress

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type ran struct {
	dir, name string
	args, env []string
	deadline  time.Duration
}

func TestCLIRenewer(t *testing.T) {
	var got []ran
	r := CLIRenewer{
		Environ: func() []string {
			return []string{"PATH=/bin", "HOME=/home/u", "HTTPS_PROXY=http://corp:8080", "CLAUDE_CONFIG_DIR=/cfg",
				"ANTHROPIC_BASE_URL=http://elsewhere", "Anthropic_Api_Key=sk", "CLAUDE_CODE_OAUTH_TOKEN=x",
				"CLAUDE_CODE_SESSION_ID=s", "CODEX_CA_CERTIFICATE=/ca.pem", "OPENAI_API_KEY=sk",
				"GEMINI_API_KEY=k", "AGY_ADC_AUTH=true", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "GOOGLE_GEMINI_BASE_URL=http://elsewhere"}
		},
		Run: func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
			d, _ := ctx.Deadline()
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("the folder it runs in is not there: %v", err)
			}
			got = append(got, ran{dir: dir, name: name, args: args, env: env, deadline: time.Until(d)})
			return nil, nil
		},
	}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		if err := r.Renew(context.Background(), backend); err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
	}
	claude, codex := got[0], got[1]
	// agy renews by its own use of its login: its quota, which asks no model.
	if agy := got[2]; agy.name != "agy" || !slices.Equal(agy.args, []string{"usage"}) || agy.deadline > time.Minute || agy.deadline <= 0 {
		t.Fatalf("agy ran %+v", agy)
	}
	if claude.name != "claude" || !slices.Equal(claude.args, []string{"auth", "status"}) || claude.deadline > time.Minute || claude.deadline <= 0 {
		t.Fatalf("claude ran %+v", claude)
	}
	if codex.name != "codex" || codex.args[0] != "exec" || !slices.Contains(codex.args, "--ephemeral") || !slices.Contains(codex.args, "read-only") || codex.deadline > 3*time.Minute || codex.deadline <= time.Minute {
		t.Fatalf("codex ran %+v", codex)
	}
	want := []string{"PATH=/bin", "HOME=/home/u", "HTTPS_PROXY=http://corp:8080", "CLAUDE_CONFIG_DIR=/cfg"}
	for _, r := range got {
		if !slices.Equal(r.env, want) {
			t.Fatalf("%s ran with %v, want %v", r.name, r.env, want)
		}
		if _, err := os.Stat(r.dir); !os.IsNotExist(err) {
			t.Fatalf("the folder %s was left behind", r.dir)
		}
	}
}

func TestCLIRenewer_Fails(t *testing.T) {
	r := CLIRenewer{
		Dir: t.TempDir(),
		Run: func(context.Context, string, []string, string, ...string) ([]byte, error) {
			return []byte("  Not logged in. Run claude /login\n"), errors.New("exit status 1")
		},
	}
	err := r.Renew(context.Background(), BackendClaude)
	if err == nil || !strings.Contains(err.Error(), "Not logged in") || !strings.Contains(err.Error(), "claude auth") {
		t.Fatalf("err = %v", err)
	}
	if err := r.Renew(context.Background(), "gemini"); err == nil {
		t.Fatal("a backend with no way to renew was renewed")
	}
}
