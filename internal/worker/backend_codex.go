package worker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// CodexBackend implements WorkerBackend for OpenAI Codex CLI.
type CodexBackend struct {
	// Model and Effort are the model and the reasoning effort codex is
	// started with (agents.implementer); empty leaves the person's own
	// Codex configuration to say.
	Model, Effort string
}

// NewCodexBackend creates a new CodexBackend.
func NewCodexBackend() *CodexBackend {
	return &CodexBackend{}
}

// Name returns the backend identifier.
func (b *CodexBackend) Name() string {
	return "codex"
}

// Available checks if codex CLI is in PATH.
func (b *CodexBackend) Available() error {
	if _, err := exec.LookPath("codex"); err != nil {
		return fmt.Errorf("codex CLI not found in PATH")
	}
	return nil
}

// Execute runs codex with retries and logs output to summary and per-attempt log.
func (b *CodexBackend) Execute(ctx context.Context, opts BackendOptions) BackendResult {
	start := time.Now()
	result := BackendResult{}

	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 1
	}

	cmdArgs, err := buildCodexCommand(ctx)
	if err == nil {
		cmdArgs = b.withModel(cmdArgs)
	}
	if err != nil {
		result.ExitCode = 127
		result.Attempts = 1
		result.RetryCount = 0
		result.Duration = time.Since(start)
		result.FailureStage = "codex_exec"
		result.FailureReason = err.Error()
		return result
	}

	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		logFile := fmt.Sprintf("%s.attempt-%d.log", opts.LogBase, attempt)
		result.LastLogFile = logFile

		if opts.Trace != nil {
			opts.Trace.StepStart(fmt.Sprintf("codex_exec_attempt_%d", attempt))
		}

		// The log is appended to: an attempt reads what it wrote.
		from := logSize(logFile)
		exitCode := runCodexAttempt(ctx, cmdArgs, opts, logFile)
		result.ExitCode = exitCode
		result.Usage.Add(ScanUsageFromLogSince(logFile, from))
		result.Attempts = attempt

		if opts.Trace != nil {
			status := "success"
			errorMessage := ""
			context := map[string]interface{}{"attempt": attempt}
			if exitCode != 0 {
				status = "failed"
				errorMessage = fmt.Sprintf("codex rc=%d", exitCode)
				if exitCode == 124 {
					errorMessage = fmt.Sprintf("codex timeout after %s", opts.Timeout)
					context["timeout_seconds"] = int(opts.Timeout.Seconds())
				}
			}
			_ = opts.Trace.StepEnd(status, errorMessage, context)
		}

		if exitCode == 0 {
			break
		}

		if exitCode == 127 {
			break
		}

		if attempt < opts.MaxAttempts && opts.RetryDelay > 0 {
			time.Sleep(opts.RetryDelay)
		}
	}

	result.RetryCount = result.Attempts - 1
	result.Duration = time.Since(start)

	if result.ExitCode != 0 {
		if result.ExitCode == 124 {
			result.FailureStage = "codex_timeout"
			result.FailureReason = fmt.Sprintf("codex timeout after %s", opts.Timeout)
		} else {
			result.FailureStage = "codex_exec"
			result.FailureReason = readFailureReason(result.LastLogFile, result.ExitCode)
		}
	}

	return result
}

// withModel adds the model and the effort the backend is set to, to the
// arguments of `codex exec`.
func (b *CodexBackend) withModel(args []string) []string {
	if b.Model != "" {
		args = append(args, "-m", b.Model)
	}
	if b.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+b.Effort)
	}
	return args
}

// codexFlagsInfo tracks detected flags for logging purposes
type codexFlagsInfo struct {
	FullAuto bool
	Yolo     bool
	Sandbox  bool
}

func buildCodexCommand(ctx context.Context) ([]string, error) {
	if _, err := exec.LookPath("codex"); err != nil {
		return nil, fmt.Errorf("codex CLI not found in PATH")
	}

	helpCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(helpCtx, "codex", "exec", "--help")
	output, err := cmd.CombinedOutput()

	// If help command fails, log warning and use basic args
	if err != nil {
		// Log warning to stderr so operators can see it
		fmt.Fprintf(os.Stderr, "[codex] warning: failed to detect codex flags (codex exec --help failed): %v\n", err)
		fmt.Fprintf(os.Stderr, "[codex] warning: using basic 'codex exec' without --full-auto or other optional flags\n")
		return []string{"exec"}, nil
	}

	args, _ := detectCodexArgs(string(output))
	return args, nil
}

// detectCodexArgs picks the `codex exec` flags this codex build supports, based
// on its --help text. It is pure (no process execution) so the flag logic stays
// unit-testable as codex's CLI evolves.
//
// codex needs an explicit automation/sandbox flag or `codex exec` defaults to a
// read-only sandbox and silently makes NO changes — it can't even write its plan
// file, so every worker returns "no changes" and the issue is closed with
// nothing implemented. Older codex exposed --full-auto/--yolo; codex 0.14x
// dropped those in favour of --sandbox <mode>. We prefer the widest automation
// flag this build understands.
func detectCodexArgs(helpText string) ([]string, codexFlagsInfo) {
	args := []string{"exec"}
	var flags codexFlagsInfo

	switch {
	case strings.Contains(helpText, "--full-auto"):
		args = append(args, "--full-auto")
		flags.FullAuto = true
	case strings.Contains(helpText, "--yolo"):
		args = append(args, "--yolo")
		flags.Yolo = true
	case strings.Contains(helpText, "--sandbox"):
		// workspace-write lets codex read the whole repo and write its own
		// worktree (the cwd) without per-command approval, while still blocking
		// writes outside the workspace. Verified: `codex exec --sandbox
		// workspace-write` actually writes files on this platform.
		args = append(args, "--sandbox", "workspace-write")
		flags.Sandbox = true
	}
	if strings.Contains(helpText, "--json") {
		args = append(args, "--json")
	}

	// A codex with none of these flags will run read-only and make no changes,
	// so warn loudly rather than silently no-op.
	if !flags.FullAuto && !flags.Yolo && !flags.Sandbox {
		fmt.Fprintf(os.Stderr, "[codex] warning: no automation flag (--full-auto/--yolo/--sandbox) detected; codex may run read-only and make no changes\n")
	}

	return args, flags
}

// workerWriteBlockedReason scans a worker's captured output (summary file) and
// returns a short reason if the run was prevented from writing files — a
// read-only sandbox or a denied approval. Such a run leaves an empty diff, which
// must be treated as a failure rather than a legitimate "no changes needed".
// Returns "" when no blocking signal is present. Matching is case-insensitive.
func workerWriteBlockedReason(summaryFile string) string {
	data, err := os.ReadFile(summaryFile)
	if err != nil {
		return ""
	}
	lower := strings.ToLower(string(data))
	// Signals emitted by codex (and comparable agent CLIs) when a write is denied.
	for _, sig := range []string{
		"read-only sandbox",
		"writing is blocked",
		"patch rejected",
		"rejected by user approval",
		"workspace write access",
		"blocked by environment permissions",
	} {
		if strings.Contains(lower, sig) {
			return sig
		}
	}
	return ""
}

func runCodexAttempt(ctx context.Context, cmdArgs []string, opts BackendOptions, logFile string) int {
	_ = os.MkdirAll(filepath.Dir(logFile), 0755)

	prompt, err := os.Open(opts.PromptFile)
	if err != nil {
		writeSummary(opts.SummaryFile, fmt.Sprintf("ERROR: failed to open prompt file: %v\n", err))
		return 127
	}
	defer func() {
		if err := prompt.Close(); err != nil {
			writeSummary(opts.SummaryFile, fmt.Sprintf("WARNING: failed to close prompt file: %v\n", err))
		}
	}()

	logHandle, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		writeSummary(opts.SummaryFile, fmt.Sprintf("ERROR: failed to open codex log: %v\n", err))
		return 127
	}
	defer func() {
		if err := logHandle.Close(); err != nil {
			writeSummary(opts.SummaryFile, fmt.Sprintf("ERROR: failed to close codex log: %v\n", err))
		}
	}()

	summaryHandle, err := os.OpenFile(opts.SummaryFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		writeSummary(opts.SummaryFile, fmt.Sprintf("ERROR: failed to open summary: %v\n", err))
		return 127
	}
	defer func() {
		if err := summaryHandle.Close(); err != nil {
			writeSummary(opts.SummaryFile, fmt.Sprintf("ERROR: failed to close summary: %v\n", err))
		}
	}()

	multiWriter := io.MultiWriter(summaryHandle, logHandle)

	execCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, "codex", cmdArgs...)
	cmd.Dir = opts.WorkDir
	// What the Worker may reach is its sandbox's to say; what it may read of
	// the environment is said here: no token but Codex's own.
	cmd.Env = guard.AgentEnv(os.Environ(), guard.CodexCredentialEnv...)
	cmd.Stdin = prompt
	cmd.Stdout = multiWriter
	cmd.Stderr = multiWriter

	if err := cmd.Run(); err != nil {
		if execCtx.Err() == context.DeadlineExceeded {
			return 124
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}

	return 0
}

func readFailureReason(logFile string, exitCode int) string {
	lines := tailLines(logFile, 50)
	re := regexp.MustCompile(`(?i)(ERROR|FAILED|Exception|error:)`)
	for _, line := range lines {
		if re.MatchString(line) {
			return strings.TrimSpace(line)
		}
	}
	return fmt.Sprintf("codex exit code %d", exitCode)
}

func tailLines(path string, maxLines int) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > maxLines {
			lines = lines[1:]
		}
	}
	return lines
}

func writeSummary(path, message string) {
	if path == "" {
		return
	}
	handle, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer func() {
		_ = handle.Close() // best-effort close, error intentionally ignored
	}()
	if _, err := handle.WriteString(message); err != nil {
		return // best-effort write, error intentionally ignored
	}
}
