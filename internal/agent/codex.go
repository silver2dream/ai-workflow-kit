package agent

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/codexcli"
)

// codexAdapter runs the Codex CLI: one `codex exec` that asks nothing
// (-a never), keeps no session, reads neither the person's configuration nor
// their command rules, in the sandbox of the role's level, with its network
// off (workspace-write keeps it off), and its events as JSON lines.
//
// Codex has no hook: the commands of a role with a shell are held by its
// sandbox, and from P3 by the container and its proxy. That the command
// policy does not apply is recorded with every run.
type codexAdapter struct{}

var codexProgram = codexcli.Program

// goos and codexHome are where the run is: variables for tests.
var (
	goos      = runtime.GOOS
	codexHome = codexcli.Home
)

// codexWindowsSandbox reads the Windows sandbox mode from the person's Codex
// configuration (codexcli.WindowsSandbox).
func codexWindowsSandbox() (mode, path string, err error) {
	return codexcli.WindowsSandbox(codexHome())
}

// codexCredentialStore reads where the person's Codex keeps its login
// (codexcli.CredentialStore).
func codexCredentialStore() (store, path string, err error) {
	return codexcli.CredentialStore(codexHome())
}

// CodexLoginSettings reads, from the person's Codex configuration, the two
// settings a codex that reads none of that configuration is told when it is
// to find the person's login: where the login is kept ("" when the
// configuration names no place, which is Codex's file) and the Windows
// sandbox mode ("" when it names none).
func CodexLoginSettings() (store, windowsSandbox string, err error) {
	if store, _, err = codexCredentialStore(); err != nil {
		return "", "", err
	}
	if windowsSandbox, _, err = codexWindowsSandbox(); err != nil {
		return "", "", err
	}
	return store, windowsSandbox, nil
}

// codexHelpText is what this codex says it supports (codexcli.Help). A
// variable for tests.
var codexHelpText = codexcli.Help

func codexSupports(option string) bool {
	return strings.Contains(codexHelpText(), option)
}

func (codexAdapter) prepare(env Envelope, files runFiles) (invocation, error) {
	p := env.Profile
	var missing, unenforced []string
	for _, option := range []string{"--ask-for-approval", "--sandbox", "--ignore-user-config"} {
		if !env.codexSupports(option) {
			missing = append(missing, option)
		}
	}
	if len(missing) > 0 {
		return invocation{}, fmt.Errorf("this codex cannot be held to the %s's settings (it lacks %s): update Codex", p.Role, strings.Join(missing, ", "))
	}

	sandbox := "read-only"
	if p.Tools == EditTools || p.Tools == ShellTools {
		sandbox = "workspace-write"
	}
	// Codex's own sandbox needs the namespaces a container takes away: in
	// one, no shell of it starts (measured with 0.171 on 2026-12-02). The
	// container is its sandbox there: it writes the worktree (read only for
	// a role that only reads) and nothing that outlives it, and reaches
	// nothing but the egress proxy.
	if env.Container != nil {
		sandbox = "danger-full-access"
	}
	// On Windows codex runs a command only in its Windows sandbox, which a
	// person sets up once and keeps in their Codex configuration. The run
	// reads none of that configuration but this: the machine's sandbox.
	var windowsSandbox string
	if goos == "windows" && p.Tools != NoTools && env.Container == nil {
		mode, path, err := codexWindowsSandbox()
		if err != nil {
			return invocation{}, err
		}
		if mode == "" {
			return invocation{}, fmt.Errorf("codex on Windows runs commands only in its Windows sandbox, and none is set up in %s: run codex once in a project and let it set the sandbox up, or give the %s another backend", path, p.Role)
		}
		windowsSandbox = mode
	}
	// Where the person keeps Codex's login: on this computer, the one other
	// thing of their configuration the run reads. In a container Codex
	// reads the login awkit gives it, in a file.
	var credentialStore string
	if env.Container == nil {
		store, _, err := codexCredentialStore()
		if err != nil {
			return invocation{}, err
		}
		credentialStore = store
	}
	args := []string{"-a", "never", "exec"}
	for _, option := range []string{"--ephemeral", "--ignore-rules", "--skip-git-repo-check"} {
		if env.codexSupports(option) {
			args = append(args, option)
		}
	}
	args = append(args, "--ignore-user-config", "--sandbox", sandbox)
	if windowsSandbox != "" {
		args = append(args, "-c", `windows.sandbox="`+windowsSandbox+`"`)
	}
	if credentialStore != "" {
		args = append(args, "-c", `cli_auth_credentials_store="`+credentialStore+`"`)
	}
	if env.codexSupports("--json") {
		args = append(args, "--json")
	}
	if p.Model != "" {
		args = append(args, "-m", p.Model)
	}
	if p.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+p.Effort)
	}
	if env.codexSupports("--output-last-message") {
		args = append(args, "-o", files.path("last-message.txt"))
	}
	prompt := env.Prompt
	if env.Schema != nil {
		if env.codexSupports("--output-schema") {
			path := files.path("schema.json")
			if err := files.write("schema.json", compact(env.Schema)); err != nil {
				return invocation{}, err
			}
			args = append(args, "--output-schema", path)
		} else {
			unenforced = append(unenforced, "the answer's schema in the CLI (no --output-schema): checked by the runtime")
			prompt += "\n\nAnswer with only a JSON value that matches this JSON Schema:\n" + string(env.Schema)
		}
	}
	if p.Tools != NoTools {
		if env.Container != nil {
			unenforced = append(unenforced, "the command policy (codex has no hook): its container holds the commands")
		} else {
			unenforced = append(unenforced, "the command policy (codex has no hook): its "+sandbox+" sandbox holds the commands")
		}
	}
	if p.Tools == ReadTools {
		unenforced = append(unenforced, "no commands at all: a read-only codex may still run commands that read")
	}
	if p.USD > 0 {
		unenforced = append(unenforced, "the spend limit (codex reports no cost): only the time limit holds")
	}
	// The prompt comes on standard input ("-").
	args = append(args, "-")
	return invocation{program: codexProgram, args: args, stdin: prompt, unenforced: unenforced}, nil
}

func (codexAdapter) parse(stdout, stderr []byte, files runFiles) (answer, error) {
	_ = files.write("events.jsonl", stdout)
	var a answer
	r := codexcli.ReadEvents(stdout)
	a.text = r.Text
	a.usage.Turns = r.Usage.Turns
	a.usage.InputTokens = r.Usage.InputTokens
	a.usage.CachedTokens = r.Usage.CachedTokens
	a.usage.OutputTokens = r.Usage.OutputTokens
	if r.Usage.Turns > 0 {
		thinking := r.Usage.Thinking
		a.thinking = &thinking
	}
	said := r.Failed
	if last, err := files.read("last-message.txt"); err == nil && len(bytes.TrimSpace(last)) > 0 {
		a.text = strings.TrimSpace(string(last))
	}
	if len(said) > 0 {
		a.failed = "codex ended with " + strings.Join(said, "; ")
	}
	if a.text == "" && a.failed == "" && a.usage.Turns == 0 {
		return a, fmt.Errorf("codex did not answer: %s", head(stdout, stderr))
	}
	return a, nil
}
