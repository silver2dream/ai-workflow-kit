package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
)

// AgyName is the name of the agy CLI as a provider (design.md §5.5, 5.2).
const AgyName = "agy"

// Agy is the agy CLI on this computer (Google Antigravity, on Gemini's
// models), asked one turn on this computer's login: with awkit's agy folder
// (none of the person's settings), the agent with no tools (with only
// finish, which hands in an answer of a schema), in an empty folder of its
// own (none of a project's instructions). Its conversation is not kept. It
// reports no cost.
type Agy struct {
	// run runs the CLI in a folder with its arguments, the message on its
	// standard input and the environment; nil is the agy on the PATH.
	run func(ctx context.Context, dir string, args []string, stdin []byte, env []string) (stdout, stderr []byte, err error)
	now func() time.Time
	// folder is awkit's agy folder, prepare writes it, missing says what
	// this agy lacks: package agycli's when nil.
	folder  func() (string, error)
	prepare func(dir, awkit string) error
	missing func() []string
}

func (Agy) Name() string { return AgyName }

// agyPolicy is the policy a question's calls are held to: it has no tools,
// and finish is the one call it may make.
var agyPolicy = agycli.Policy{Role: "implementer"}

// Ask runs one agy question.
func (a Agy) Ask(ctx context.Context, req Request) (Answer, error) {
	run, now, folder, prepare, missing := a.run, a.now, a.folder, a.prepare, a.missing
	if run == nil {
		if _, err := exec.LookPath(agycli.Program); err != nil {
			return Answer{}, errors.New("the agy CLI is not on the PATH")
		}
		run = runAgy
	}
	if now == nil {
		now = time.Now
	}
	if folder == nil {
		folder = agycli.Dir
	}
	if prepare == nil {
		prepare = agycli.Prepare
	}
	if missing == nil {
		missing = agycli.Missing
	}
	if lacks := missing(); len(lacks) > 0 {
		return Answer{}, fmt.Errorf("this agy cannot be asked as awkit asks it (it lacks %s): update agy (agy update)", strings.Join(lacks, ", "))
	}
	dir, err := folder()
	if err != nil {
		return Answer{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return Answer{}, fmt.Errorf("awkit cannot find itself for agy's hook: %w", err)
	}
	if err := prepare(dir, self); err != nil {
		return Answer{}, err
	}
	work, err := os.MkdirTemp("", "awkit-agy-")
	if err != nil {
		return Answer{}, err
	}
	defer os.RemoveAll(work)

	var schema []byte
	if len(req.Schema) > 0 {
		var b bytes.Buffer
		if err := json.Compact(&b, req.Schema); err != nil {
			return Answer{}, fmt.Errorf("the answer's schema is no JSON: %w", err)
		}
		schema = b.Bytes()
	}
	args := agycli.Args(dir, agycli.Agent(agycli.AgentNone, schema != nil), req.Model, req.Effort, schema)
	started := now()
	stdout, stderr, err := run(ctx, work, args, agycli.Message(req.Prompt), append(os.Environ(), agyPolicy.Env()...))
	took := now().Sub(started)
	if ctx.Err() != nil {
		return Answer{Took: took}, stopped(ctx)
	}
	r, rerr := agycli.ReadResult(stdout)
	if rerr != nil {
		if err != nil {
			return Answer{Took: took}, fmt.Errorf("agy failed: %w: %s", err, said(stdout, stderr))
		}
		return Answer{Took: took}, fmt.Errorf("agy did not answer with its result: %s", said(stdout, stderr))
	}
	agycli.Forget(dir, r.ConversationID)
	text := r.Response
	if s := r.Structured(); s != nil {
		text = string(s)
	}
	ans := Answer{
		Text: text, Model: req.Model, Took: took,
		Usage: Usage{InputTokens: r.Usage.InputTokens, CachedTokens: r.Usage.CacheReadTokens, OutputTokens: r.Usage.OutputTokens},
	}
	if r.Status != agycli.StatusSuccess {
		return ans, fmt.Errorf("agy ended with %s: %s", r.Status, r.Said())
	}
	return ans, nil
}

func runAgy(ctx context.Context, dir string, args []string, stdin []byte, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, agycli.Program, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}
