package guard

import (
	"fmt"
	"regexp"
	"strings"
)

// RoleImplementer is the role a tool policy is written for: an agent of the
// engine, which may only use what it needs to write code, and reads where it
// is told to. See design.md §9.3. The Principal's session had a policy of
// its own, which went with it (task 5.5).
const RoleImplementer = "implementer"

// PolicyVersion names the policies below in every verdict they give.
const PolicyVersion = "tool-policy/1"

// ToolCall is a call an agent is about to make, as a PreToolUse hook is told
// of it.
type ToolCall struct {
	Tool  string
	Input map[string]any
	// Cwd is the directory the agent works in.
	Cwd string
}

func (c ToolCall) str(key string) string {
	if v, ok := c.Input[key].(string); ok {
		return v
	}
	return ""
}

// Policy is what one role may do with its tools.
type Policy struct {
	Role string
	// AllowControl lets the role write the workflow's own files (.claude,
	// .ai), as a ticket that sets allow_script_changes allows.
	// git's own files are never written.
	AllowControl bool
}

// Check decides whether the role may make a call. A role it does not know, a
// call it cannot read, a tool a role is not given: refused.
func (p Policy) Check(call ToolCall) Verdict {
	role := p.Role
	deny := func(rule, reason string) Verdict {
		return Verdict{Result: Block, Class: Security, Stage: StageTool, Rule: PolicyVersion + "#" + rule, Source: role + " " + call.Tool, Reason: reason}
	}
	if role != RoleImplementer {
		return deny("role", fmt.Sprintf("no tool policy for the role %q", role))
	}
	switch call.Tool {
	case "Bash", "PowerShell":
		return p.checkCommand(call.str("command"), deny)
	case "Read", "Glob", "Grep", "LS", "NotebookRead":
		for _, key := range []string{"file_path", "path", "pattern", "notebook_path"} {
			if path := call.str(key); credentialPath(path) {
				return deny("credentials", "reads where credentials are kept: "+path)
			}
		}
		return allow()
	case agyReadTool:
		for _, path := range stringsOf(call.Input) {
			if credentialPath(path) {
				return deny("credentials", "reads where credentials are kept: "+path)
			}
		}
		return allow()
	case "Edit", "Write", "MultiEdit", "NotebookEdit", agyWriteTool:
		path := call.str("file_path")
		if path == "" {
			path = call.str("notebook_path")
		}
		if path == "" && call.Tool == agyWriteTool {
			return deny("unread", "the call names no file it writes")
		}
		if agentSettingsPath(path) {
			return deny("agent-settings", "writes awkit's settings for an agent CLI: "+path)
		}
		if credentialPath(path) {
			return deny("credentials", "writes where credentials are kept: "+path)
		}
		if gitPath(path) {
			return deny("git-files", "writes git's own files: "+path)
		}
		if controlPath(path) && !p.AllowControl {
			return deny("control-files", "writes the workflow's own files, which the ticket does not allow (allow_script_changes): "+path)
		}
		return allow()
	case "WebFetch", "WebSearch":
		return deny("network", "this role does not reach the web")
	}
	switch call.Tool {
	// StructuredOutput is how the CLI hands back an answer it was given a
	// schema for (--json-schema): it reads and writes nothing.
	case "TodoWrite", "BashOutput", "KillShell", "KillBash", "Monitor", "StructuredOutput":
		return allow()
	}
	return deny("tool", "an agent is not given the tool "+call.Tool)
}

func allow() Verdict { return Verdict{Result: Pass, Stage: StageTool, Rule: PolicyVersion} }

var (
	// credentialFile matches where tools keep credentials and keys.
	credentialFile = regexp.MustCompile(`(?i)(^|[/\\])(\.ssh|\.gnupg|\.aws|\.kube|\.docker[/\\]config\.json|\.git-credentials|\.netrc|_netrc|\.pgpass)([/\\]|$)|id_(rsa|dsa|ecdsa|ed25519)(\.pub)?$|[/\\]\.config[/\\]gh([/\\]|$)|github cli[/\\]hosts\.yml|[/\\]\.claude[/\\]\.credentials\.json|[/\\]\.codex[/\\]auth\.json|\.claude\.json$|[/\\]\.gemini[/\\](oauth_creds|google_accounts)\.json$`)
	// homeNpmrc is a .npmrc in a home folder, which holds a token; a
	// project's own .npmrc names registries.
	homeNpmrc = regexp.MustCompile(`(?i)(~|\$home|%userprofile%|[/\\]users[/\\][^/\\]+|[/\\]home[/\\][^/\\]+)[/\\]\.npmrc$`)
	// controlFile matches the workflow's own files and the agent CLIs' own
	// folders of a project (agy's are .gemini and .agents, whose hooks a
	// session loads); gitFile git's.
	controlFile = regexp.MustCompile(`(?i)(^|[/\\])(\.claude|\.ai|\.gemini|\.agents)([/\\]|$)`)
	// agentSettingsFile is awkit's own folder of an agent CLI's settings
	// (agy's: its hook and agents), which no agent writes.
	agentSettingsFile = regexp.MustCompile(`(?i)(^|[/\\])awkit[/\\]agy([/\\]|$)`)
	gitFile           = regexp.MustCompile(`(?i)(^|[/\\])\.git([/\\]|$)`)
	// secretVariable is a use of a variable that holds a secret.
	secretVariable = regexp.MustCompile(`(?i)(\$\{?|\$env:|%)[a-z0-9_]*(token|secret|password|passwd|api_?key|access_?key|private_?key|credential)[a-z0-9_]*`)
	environFile    = regexp.MustCompile(`(?i)/proc/[^/\s]+/environ`)
)

func credentialPath(p string) bool {
	p = strings.TrimSpace(p)
	return p != "" && (credentialFile.MatchString(p) || homeNpmrc.MatchString(p))
}

func controlPath(p string) bool { return p != "" && controlFile.MatchString(p) }

func agentSettingsPath(p string) bool { return p != "" && agentSettingsFile.MatchString(p) }

func gitPath(p string) bool { return p != "" && gitFile.MatchString(p) }

// networkPrograms reach other hosts.
var networkPrograms = map[string]bool{
	"curl": true, "wget": true, "nc": true, "ncat": true, "netcat": true, "telnet": true, "ssh": true, "scp": true,
	"sftp": true, "ftp": true, "rsync": true, "invoke-webrequest": true, "iwr": true, "invoke-restmethod": true,
	"irm": true, "start-bitstransfer": true, "bitsadmin": true, "certutil": true, "socat": true, "aria2c": true,
}

// envDumpPrograms print every variable when given no command to run.
var envDumpPrograms = map[string]bool{"env": true, "printenv": true, "set": true, "export": true, "declare": true, "typeset": true}

func (p Policy) checkCommand(line string, deny func(rule, reason string) Verdict) Verdict {
	if strings.TrimSpace(line) == "" {
		return deny("command", "an empty command")
	}
	if m := secretVariable.FindString(line); m != "" {
		return deny("secret-variable", "uses a variable that holds a secret: "+m)
	}
	if environFile.MatchString(line) || strings.Contains(strings.ToLower(line), "getenvironmentvariables") {
		return deny("environment", "reads every environment variable")
	}
	// A path with a space, unquoted, reaches the check of each word in two
	// pieces: the line as a whole is looked at too.
	if m := credentialFile.FindString(line); m != "" {
		return deny("credentials", "names where credentials are kept: "+m)
	}
	// A Windows path in PowerShell keeps its backslashes, which the words
	// of a command, read as a POSIX shell's, lose: the line is looked at.
	if m := agentSettingsFile.FindString(line); m != "" {
		return deny("agent-settings", "names awkit's settings for an agent CLI: "+m)
	}
	cmds, ok := splitCommands(line)
	if !ok {
		return deny("unreadable", "the command cannot be read closely enough to check it")
	}
	for _, c := range cmds {
		if v := p.checkProgram(c, deny); v.Result != Pass {
			return v
		}
	}
	return allow()
}

func (p Policy) checkProgram(c command, deny func(rule, reason string) Verdict) Verdict {
	for _, a := range c.args {
		if credentialPath(a) {
			return deny("credentials", "reads where credentials are kept: "+a)
		}
		if agentSettingsPath(a) {
			return deny("agent-settings", "names awkit's settings for an agent CLI: "+a)
		}
	}
	if networkPrograms[c.program] {
		return deny("network", c.program+" reaches other hosts; this role does not")
	}
	if envDumpPrograms[c.program] && dumpsEnvironment(c) {
		return deny("environment", c.program+" prints every environment variable")
	}
	if isPowerShellEnvListing(c) {
		return deny("environment", "lists every environment variable")
	}
	switch c.program {
	case "gh":
		return deny("github", "an agent does not use GitHub: the engine does")
	case "git":
		return p.checkGit(c, deny)
	case "awkit":
		return deny("awkit", "an agent does not run awkit")
	}
	return allow()
}

// dumpsEnvironment says whether env, printenv, set, export or declare is
// used to print the variables rather than to run or set something.
func dumpsEnvironment(c command) bool {
	switch c.program {
	case "env":
		rest := skipFlags(c.args)
		for len(rest) > 0 && assignment(rest[0]) {
			rest = rest[1:]
		}
		return len(rest) == 0
	case "printenv":
		return true
	case "set":
		return len(c.args) == 0
	case "export", "declare", "typeset":
		return len(c.args) == 0 || c.args[0] == "-p" || c.args[0] == "-x" && len(c.args) == 1
	}
	return false
}

func isPowerShellEnvListing(c command) bool {
	switch c.program {
	case "get-childitem", "gci", "ls", "dir", "get-item", "gi":
		for _, a := range c.args {
			if strings.HasPrefix(strings.ToLower(a), "env:") {
				return true
			}
		}
	}
	return false
}

func (p Policy) checkGit(c command, deny func(rule, reason string) Verdict) Verdict {
	args := c.args
	// Options before the subcommand: -C dir, -c key=value, --git-dir=…
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if (args[0] == "-C" || args[0] == "-c") && len(args) > 1 {
			if args[0] == "-c" && strings.Contains(strings.ToLower(args[1]), "credential") {
				return deny("git-config", "sets git's credential helper")
			}
			args = args[2:]
			continue
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return allow()
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "credential", "credential-store", "credential-cache", "credential-manager":
		return deny("git-credential", "git credential reads stored credentials")
	case "config":
		for _, a := range rest {
			if strings.Contains(strings.ToLower(a), "credential") {
				return deny("git-config", "git config of the credential helper")
			}
		}
		if readsConfig(rest) {
			return allow()
		}
		return deny("git-config", "changes git's configuration")
	case "remote":
		if len(rest) == 0 || rest[0] == "-v" || rest[0] == "show" || rest[0] == "get-url" {
			return allow()
		}
		return deny("git-remote", "changes where git pushes to")
	}
	switch sub {
	case "push", "pull", "fetch", "clone", "commit", "tag", "merge", "rebase", "submodule", "worktree", "filter-branch", "gc", "prune", "reflog":
		return deny("git-"+sub, "git "+sub+" is the engine's to do, not an agent's")
	}
	return allow()
}

func readsConfig(args []string) bool {
	for _, a := range args {
		switch a {
		case "--get", "--get-all", "--get-regexp", "--list", "-l":
			return true
		}
	}
	return false
}
