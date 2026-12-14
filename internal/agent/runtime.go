package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/confined"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
	"github.com/silver2dream/ai-workflow-kit/internal/util"
)

// Envelope is one run's task: the role's settings, where it works, what it
// is told, and the shape its answer must have.
type Envelope struct {
	Profile Profile
	// Dir is where the agent works: a lane's worktree. A role without tools
	// works in an empty folder of its own when it is "".
	Dir    string
	Prompt string
	// Schema is the JSON Schema of the answer; nil for an answer in words.
	Schema json.RawMessage
	// StateRoot is the project: where the run is recorded, and the guard's
	// verdicts with it.
	StateRoot string
	Issue     int
	// RunDir keeps the run's files (its settings, schema, prompt and
	// answer); a temporary folder, removed after, when "".
	RunDir string
	// AllowControl lets the agent write .claude and .ai, as a ticket's
	// allow_script_changes does.
	AllowControl bool
	// Container runs the agent in its dispatch's container; nil runs it on
	// this computer.
	Container *Container
	// Awkit is the awkit whose `guard tool` is the command-policy hook; ""
	// is this one. It is another only where this program is not awkit: a
	// test, run against a build of awkit.
	Awkit string
}

// Status is how a run ended.
type Status string

const (
	StatusOK      Status = "ok"
	StatusFailed  Status = "failed"  // the CLI failed, or said it did
	StatusTimeout Status = "timeout" // the time limit ended it
	StatusBudget  Status = "budget"  // it spent what it may
	StatusSchema  Status = "schema"  // no answer matched the schema, as often as it was asked
	StatusRefused Status = "refused" // the backend cannot be held to the role's settings: it was not run
)

// Usage is what a run took, over every time it was asked.
type Usage struct {
	DurationMS   int64   `json:"duration_ms"`
	Turns        int     `json:"turns,omitempty"`
	InputTokens  int     `json:"input_tokens,omitempty"`
	CachedTokens int     `json:"cached_tokens,omitempty"`
	OutputTokens int     `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

func (u *Usage) add(o Usage) {
	u.DurationMS += o.DurationMS
	u.Turns += o.Turns
	u.InputTokens += o.InputTokens
	u.CachedTokens += o.CachedTokens
	u.OutputTokens += o.OutputTokens
	u.CostUSD += o.CostUSD
}

// Expanded is what a role's settings became for the CLI: what was run, so
// that what limits a run had can be looked up after it.
type Expanded struct {
	Program string `json:"program"`
	// Image is the image of the container the run ran in; "" on this
	// computer.
	Image string   `json:"image,omitempty"`
	Args  []string `json:"args"`
	// Settings are the CLI settings the run was given, as written.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Env are the names of the environment variables it had.
	Env []string `json:"env"`
	// Capabilities are what the CLI was found to support, and which of the
	// role's limits it could not be held to (enforced by the runtime
	// instead, or only recorded).
	Unenforced []string `json:"unenforced,omitempty"`
}

// Result is how a run ended and what it answered.
type Result struct {
	Status Status `json:"status"`
	// Output is the structured answer, checked against the schema.
	Output json.RawMessage `json:"output,omitempty"`
	// Text is the answer as the agent gave it.
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
	Usage Usage  `json:"usage"`
	// Tries counts the times it was asked: more than one when an answer did
	// not match the schema.
	Tries int `json:"tries"`
	// Denials counts the tool calls the CLI or the command policy refused.
	Denials  int      `json:"denials,omitempty"`
	Expanded Expanded `json:"expanded"`
	// Unkept says which of a container's files could not be kept in the
	// run's folder, and why: the record lacks them. The answer was read
	// before.
	Unkept string `json:"unkept,omitempty"`
	// Calls are the run's calls in the record of model calls (package
	// calls), one a try.
	Calls []string `json:"calls,omitempty"`
}

// invocation is a run of a CLI.
type invocation struct {
	program  string
	args     []string
	stdin    string
	env      []string
	settings json.RawMessage
	// unenforced are the role's limits this CLI cannot be held to.
	unenforced []string
}

// answer is what a CLI's output says.
type answer struct {
	text    string
	output  json.RawMessage // the backend's structured answer, when it has one
	usage   Usage
	denials int
	// failed is the CLI's own word that the run failed; budget, that it
	// stopped at the spend limit.
	failed string
	budget bool
	// thinking is how many of the output tokens were thinking, as the CLI
	// said; phases how the run's time went, as far as its output says.
	thinking *int
	phases   *modelcalls.Phases
}

// adapter turns a role's settings into a CLI's invocation, and its output
// into an answer.
type adapter interface {
	prepare(env Envelope, files runFiles) (invocation, error)
	parse(stdout, stderr []byte, files runFiles) (answer, error)
	// watch follows a run's output as it comes, for the tools the run uses
	// (watch.go); c is the run's call on the record.
	watch(c *modelcalls.Call, files runFiles, env Envelope) watcher
}

// held is an adapter whose runs are held, when they end, to a record of the
// tool calls the command policy was asked about: a CLI that does not always
// ask (agy, design.md §5.5, 5.2b). unchecked names the calls of a run that
// are not on its record; c is the run's container, when it has one.
type held interface {
	unchecked(stdout []byte, files runFiles, c *Container) []string
}

// runFiles are where one try's files go.
type runFiles struct {
	dir string
	// root is the run's folder, which a container mounts.
	root string
}

func (f runFiles) path(name string) string { return filepath.Join(f.dir, name) }

// A container writes the run's folder, and an earlier try's can have left a
// link where this try's files go: what this computer reads and writes there
// follows no link out of the folder (design.md §5.8, 3.3e).

// base is the folder the try's files may not leave.
func (f runFiles) base() string {
	if f.root != "" {
		return f.root
	}
	return f.dir
}

// make makes the try's folder.
func (f runFiles) make() error {
	if f.root == "" {
		return os.MkdirAll(f.dir, 0o755)
	}
	return confined.MkdirAll(f.root, f.dir, 0o755)
}

// read reads one of the try's files.
func (f runFiles) read(name string) ([]byte, error) { return confined.ReadFile(f.base(), f.path(name)) }

// write writes one of the try's files.
func (f runFiles) write(name string, data []byte) error {
	return confined.WriteFile(f.base(), f.path(name), data, 0o644)
}

// Runner runs agents.
type Runner struct {
	// Writer is the event stream runs are written to; nil writes to the
	// process's stream, or, when it has none, to the project's agent file.
	Writer *trace.EventWriter
	// Providers are the providers of the project's configuration, by
	// name: a role with no tools whose backend names one is asked through
	// it, with no CLI run (design.md §5.5, 5.1).
	Providers map[string]provider.Provider
	// adapters, now, environ and minute are replaced in tests.
	adapters map[string]adapter
	now      func() time.Time
	environ  func() []string
	minute   time.Duration
}

// NewRunner is a runner for the backends this machine may have.
func NewRunner() *Runner {
	return &Runner{
		adapters: map[string]adapter{ClaudeCode: &claudeAdapter{}, Codex: &codexAdapter{}, Agy: &agyAdapter{}},
		now:      time.Now,
		environ:  os.Environ,
		minute:   time.Minute,
	}
}

// UseProviders gives the runner the providers of a project's configuration
// (providers), which a role with no tools may be asked through.
func (r *Runner) UseProviders(cfg *config.Config) error {
	all, err := provider.FromConfig(cfg)
	if err != nil {
		return err
	}
	r.Providers = all
	return nil
}

// Run runs an agent for an envelope. It never returns an error: how the run
// ended is the result's Status, and what went wrong its Error.
func (r *Runner) Run(ctx context.Context, env Envelope) Result {
	res := r.run(ctx, env)
	r.record(env, res)
	return res
}

func (r *Runner) run(ctx context.Context, env Envelope) (res Result) {
	p := env.Profile
	if lim, ok := limits[p.Role]; !ok {
		return Result{Status: StatusRefused, Error: fmt.Sprintf("no agent role %q", p.Role)}
	} else if err := p.check(lim); err != nil {
		return Result{Status: StatusRefused, Error: err.Error()}
	}
	if prov, ok := r.Providers[p.Backend]; ok {
		return r.runProvider(ctx, env, prov)
	}
	ad, ok := r.adapters[p.Backend]
	if !ok {
		if config.ProviderNamed(p.Backend) {
			return Result{Status: StatusRefused, Error: fmt.Sprintf("no provider %q: the configuration's providers name none by that name", p.Backend)}
		}
		return Result{Status: StatusRefused, Error: fmt.Sprintf("no backend %q", p.Backend)}
	}
	var sch *schema
	if env.Schema != nil {
		s, err := parseSchema(env.Schema)
		if err != nil {
			return Result{Status: StatusRefused, Error: err.Error()}
		}
		sch = s
	}

	runDir := env.RunDir
	if runDir == "" {
		dir, err := os.MkdirTemp("", "awkit-agent-")
		if err != nil {
			return Result{Status: StatusFailed, Error: err.Error()}
		}
		defer os.RemoveAll(dir)
		runDir = dir
	}
	if env.Dir == "" {
		if p.Tools != NoTools {
			return Result{Status: StatusRefused, Error: fmt.Sprintf("the %s works in a folder, and none was given", p.Role)}
		}
		// A role without tools still starts in a folder: an empty one.
		env.Dir = filepath.Join(runDir, "work")
		if err := os.MkdirAll(env.Dir, 0o755); err != nil {
			return Result{Status: StatusFailed, Error: err.Error()}
		}
	}

	// A container's files are in a folder of their own that it mounts, kept
	// in the run's folder when the run ends: Docker Desktop on Windows
	// mounts no folder more than 16 deep, and a run's folder in a project's
	// state is deeper (design.md §5.8, 3.3a).
	filesRoot := runDir
	if env.Container != nil {
		staged, err := os.MkdirTemp("", "awkit-run-")
		if err != nil {
			return Result{Status: StatusFailed, Error: err.Error()}
		}
		defer func() {
			if err := keepFiles(staged, runDir); err != nil {
				res.Unkept = err.Error()
			}
			os.RemoveAll(staged)
		}()
		filesRoot = staged
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Minutes)*r.minute)
	defer cancel()

	prompt := env.Prompt
	for try := 0; try <= p.SchemaRetries; try++ {
		res.Tries = try + 1
		files := runFiles{dir: filepath.Join(filesRoot, fmt.Sprintf("try-%d", try+1)), root: filesRoot}
		if err := files.make(); err != nil {
			res.Status, res.Error = StatusFailed, err.Error()
			return res
		}
		asked := env
		asked.Prompt = prompt
		inv, err := ad.prepare(asked, files)
		if err != nil {
			res.Status, res.Error = StatusRefused, err.Error()
			return res
		}
		// The agent's environment, and what its adapter adds to it (agy's
		// hook reads the run's policy there).
		inv.env = append(guard.AgentEnv(r.environ(), credentialsOf(p.Backend)...), inv.env...)
		res.Expanded = Expanded{Program: inv.program, Args: inv.args, Settings: inv.settings, Env: names(inv.env), Unenforced: inv.unenforced}
		var container string
		if env.Container != nil {
			// The agent is told what its container is told, nothing of this
			// computer's environment.
			container = fmt.Sprintf("%s-%d", env.Container.Name, try+1)
			res.Expanded.Env, res.Expanded.Image = names(env.Container.Env), env.Container.Image
			// The arguments as the CLI saw them: its folder of files here is
			// gone when the run ends.
			res.Expanded.Args = make([]string, len(inv.args))
			for i, a := range inv.args {
				res.Expanded.Args[i] = containerPath(filesRoot, a)
			}
			// The container is made and checked before the CLI starts in
			// it: one that is not what was asked for runs nothing.
			spec, command := containerOf(env, inv, filesRoot, container)
			if err := makeContainer(ctx, spec, command...); err != nil {
				switch {
				case ctx.Err() != nil:
					res.Status, res.Error = StatusFailed, "the run was stopped"
				case errors.Is(err, containerNotAsAsked):
					res.Status, res.Error = StatusRefused, err.Error()
				default:
					res.Status, res.Error = StatusFailed, err.Error()
				}
				return res
			}
			inv = started(inv, container)
		}

		call := modelcalls.Begin(callContext(ctx, env, try), p.Backend, modelcalls.ModeAgent, p.Model, p.Effort)
		res.Calls = append(res.Calls, call.ID())
		call.Asked(prompt)
		// The tools the run uses go on the record as it uses them.
		watch := ad.watch(call, files, env)
		started := r.now()
		stdout, stderr, runErr := r.exec(ctx, env.Dir, inv, watch)
		if container != "" {
			removeContainer(container)
		}
		ans, parseErr := ad.parse(stdout, stderr, files)
		if h, ok := ad.(held); ok {
			// A tool call the command policy was not asked about: the run is
			// not kept, whatever it answered, and the verdict is on record.
			if missing := h.unchecked(stdout, files, env.Container); len(missing) > 0 {
				ans.failed = fmt.Sprintf("the %s made %d tool call(s) the command policy was not asked about (%s): %s did not run its hook for them, so the run is not kept", p.Role, len(missing), strings.Join(missing, ", "), p.Backend)
				guard.Record(env.StateRoot, []guard.Verdict{{
					Result: guard.Block, Class: guard.Security, Stage: guard.StageTool, Rule: guard.UncheckedRule,
					Source: string(p.Role) + " " + p.Backend, Reason: ans.failed,
				}}, env.Issue)
			}
		}
		used := watch.end(ctx.Err() != nil)
		ans.usage.DurationMS = r.now().Sub(started).Milliseconds()
		res.Usage.add(ans.usage)
		res.Denials += ans.denials
		res.Text = ans.text
		answer := ans.text
		if answer == "" && len(ans.output) > 0 {
			answer = string(ans.output)
		}
		tools := modelcalls.Summary(used)
		phases := ans.phases
		if phases == nil && len(used) > 0 {
			// What the run waited for its tools, where its output says no
			// more of its time.
			waited := toolsTime(used)
			phases = &modelcalls.Phases{Tools: &waited}
		}
		usage := callUsage(ans.usage)
		usage.Thinking = ans.thinking
		ended := func(status string) {
			call.End(modelcalls.Ended{Status: status, Error: res.Error, Answer: answer, Usage: usage, Tools: tools, Phases: phases})
		}

		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			res.Status, res.Error = StatusTimeout, fmt.Sprintf("the %s ran past its %d minutes", p.Role, p.Minutes)
			ended(modelcalls.StatusTimeout)
			return res
		case ctx.Err() != nil:
			res.Status, res.Error = StatusFailed, "the run was stopped"
			ended(modelcalls.StatusStopped)
			return res
		case ans.budget:
			res.Status, res.Error = StatusBudget, fmt.Sprintf("the %s spent its $%.2f", p.Role, p.USD)
			ended(modelcalls.StatusBudget)
			return res
		case ans.failed != "":
			res.Status, res.Error = StatusFailed, ans.failed
			ended(modelcalls.StatusError)
			return res
		case runErr != nil:
			res.Status, res.Error = StatusFailed, failure(runErr, stdout, stderr)
			ended(modelcalls.StatusError)
			return res
		case parseErr != nil:
			res.Status, res.Error = StatusFailed, parseErr.Error()
			ended(modelcalls.StatusError)
			return res
		}
		if p.USD > 0 && res.Usage.CostUSD > p.USD {
			res.Status, res.Error = StatusBudget, fmt.Sprintf("the %s spent $%.2f of its $%.2f", p.Role, res.Usage.CostUSD, p.USD)
			ended(modelcalls.StatusBudget)
			return res
		}
		if sch == nil {
			res.Status = StatusOK
			ended(modelcalls.StatusOK)
			return res
		}

		out := ans.output
		if out == nil {
			out = json.RawMessage(strings.TrimSpace(stripFence(ans.text)))
		}
		if err := validate(env.Schema, out); err != nil {
			res.Status, res.Error = StatusSchema, err.Error()
			ended(modelcalls.StatusError)
			// Asked again, in a new process, with what was wrong.
			prompt = env.Prompt + "\n\nYour last answer did not match the required JSON schema: " + err.Error() + ". Answer again with only a JSON value that matches it."
			continue
		}
		res.Status, res.Error, res.Output = StatusOK, "", compact(out)
		ended(modelcalls.StatusOK)
		return res
	}
	return res
}

// callContext is what the record of model calls is told of a try of a run:
// the project, the role and the ticket, and the try. What the caller said
// stands; a role says what part of awkit it is of when the caller did not.
func callContext(ctx context.Context, env Envelope, try int) context.Context {
	if modelcalls.RootOf(ctx) == "" && env.StateRoot != "" {
		ctx = modelcalls.In(ctx, env.StateRoot)
	}
	ctx = modelcalls.Default(ctx, modelcalls.For{Source: sourceOf(env.Profile.Role), Role: string(env.Profile.Role), Issue: env.Issue})
	return modelcalls.With(ctx, modelcalls.For{Try: try + 1})
}

// sourceOf is the part of awkit a role is of.
func sourceOf(role Role) string {
	switch role {
	case Judge:
		return modelcalls.SourceGuard
	case Interpreter:
		return modelcalls.SourceInterpret
	case Distiller:
		return modelcalls.SourceLessons
	default:
		return modelcalls.SourceEngine
	}
}

// callUsage is a try's usage as the record of model calls has it.
func callUsage(u Usage) modelcalls.Usage {
	return modelcalls.Usage{Input: u.InputTokens, Cached: u.CachedTokens, Output: u.OutputTokens, Turns: u.Turns, USD: u.CostUSD}
}

// runProvider asks a provider for a role with no tools: no CLI is run, and
// nothing is written but what the role is asked and answers. The answer is
// held to the role's time, spend and schema as a CLI's is, and asked for
// again with what was wrong as often as the role may be.
func (r *Runner) runProvider(ctx context.Context, env Envelope, prov provider.Provider) (res Result) {
	p := env.Profile
	if p.Tools != NoTools {
		return Result{Status: StatusRefused, Error: fmt.Sprintf("the %s has tools, and a provider has none", p.Role)}
	}
	if env.Schema != nil {
		if _, err := parseSchema(env.Schema); err != nil {
			return Result{Status: StatusRefused, Error: err.Error()}
		}
	}
	res.Expanded = Expanded{Program: "provider " + prov.Name()}
	if p.Model != "" {
		res.Expanded.Args = []string{"--model", p.Model}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Minutes)*r.minute)
	defer cancel()

	prompt := env.Prompt
	for try := 0; try <= p.SchemaRetries; try++ {
		res.Tries = try + 1
		call := modelcalls.Begin(callContext(ctx, env, try), prov.Name(), modelcalls.ModeQuestion, p.Model, p.Effort)
		res.Calls = append(res.Calls, call.ID())
		call.Asked(prompt)
		started := r.now()
		ans, err := prov.Ask(ctx, provider.Request{Model: p.Model, Effort: p.Effort, Prompt: prompt, Schema: env.Schema})
		used := Usage{
			Turns: 1, InputTokens: ans.Usage.InputTokens, CachedTokens: ans.Usage.CachedTokens, OutputTokens: ans.Usage.OutputTokens,
			CostUSD: ans.Usage.USD, DurationMS: r.now().Sub(started).Milliseconds(),
		}
		res.Usage.add(used)
		res.Text = ans.Text
		ended := func(status string) {
			e := modelcalls.Ended{Status: status, Error: res.Error, Answer: ans.Text, Usage: callUsage(used)}
			if ans.Model != "" && ans.Model != p.Model {
				e.AnsweredBy = ans.Model
			}
			call.End(e)
		}
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			res.Status, res.Error = StatusTimeout, fmt.Sprintf("the %s ran past its %d minutes", p.Role, p.Minutes)
			ended(modelcalls.StatusTimeout)
			return res
		case ctx.Err() != nil:
			res.Status, res.Error = StatusFailed, "the run was stopped"
			ended(modelcalls.StatusStopped)
			return res
		case err != nil:
			res.Status, res.Error = StatusFailed, err.Error()
			ended(modelcalls.StatusError)
			return res
		}
		if p.USD > 0 && res.Usage.CostUSD > p.USD {
			res.Status, res.Error = StatusBudget, fmt.Sprintf("the %s spent $%.2f of its $%.2f", p.Role, res.Usage.CostUSD, p.USD)
			ended(modelcalls.StatusBudget)
			return res
		}
		if env.Schema == nil {
			res.Status = StatusOK
			ended(modelcalls.StatusOK)
			return res
		}
		out := json.RawMessage(strings.TrimSpace(stripFence(ans.Text)))
		if err := validate(env.Schema, out); err != nil {
			res.Status, res.Error = StatusSchema, err.Error()
			ended(modelcalls.StatusError)
			prompt = env.Prompt + "\n\nYour last answer did not match the required JSON schema: " + err.Error() + ". Answer again with only a JSON value that matches it."
			continue
		}
		res.Status, res.Error, res.Output = StatusOK, "", compact(out)
		ended(modelcalls.StatusOK)
		return res
	}
	return res
}

// exec runs an invocation to its end, and the processes it started with it
// when the time is up. watch is given its output a line at a time, as it
// comes.
func (r *Runner) exec(ctx context.Context, dir string, inv invocation, watch watcher) (stdout, stderr []byte, err error) {
	cmd := exec.CommandContext(ctx, inv.program, inv.args...)
	cmd.Dir = dir
	cmd.Env = inv.env
	cmd.Stdin = strings.NewReader(inv.stdin)
	var out, errOut limitedBuffer
	out.max, out.tail, errOut.max = 32<<20, 8<<20, 1<<20
	lines := &lineSplitter{w: watch, now: r.now}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(&out, lines), &errOut
	cmd.WaitDelay = 10 * time.Second
	err = util.RunWithChildren(cmd)
	lines.flush()
	return out.Bytes(), errOut.Bytes(), err
}

// limitedBuffer keeps the first max bytes of what is written to it, and, when
// tail is set, the last tail bytes after them: a CLI that says what it does
// as it does it ends with its result, which is kept however long the run
// went on.
type limitedBuffer struct {
	bytes.Buffer
	max  int
	tail int
	last []byte
	cut  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := b.max - b.Len(); room > 0 {
		if len(p) <= room {
			b.Buffer.Write(p)
			return n, nil
		}
		b.Buffer.Write(p[:room])
		p = p[room:]
	}
	if b.tail <= 0 {
		return n, nil
	}
	b.cut = true
	b.last = append(b.last, p...)
	// Cut down to the tail once it holds twice as much: each byte is
	// copied a few times at most, however much the run writes.
	if len(b.last) >= 2*b.tail {
		b.last = append(b.last[:0:0], b.last[len(b.last)-b.tail:]...)
	}
	return n, nil
}

// Bytes is the head that was kept, and, when more was written, the tail
// from its first whole line, after a line that says some was left out.
func (b *limitedBuffer) Bytes() []byte {
	if !b.cut {
		return b.Buffer.Bytes()
	}
	tail := b.last
	if over := len(tail) - b.tail; over > 0 {
		tail = tail[over:]
	}
	if i := bytes.IndexByte(tail, '\n'); i >= 0 {
		tail = tail[i+1:]
	}
	out := append([]byte(nil), b.Buffer.Bytes()...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, "(awkit: the output was longer than it keeps; the middle of it is left out)\n"...)
	return append(out, tail...)
}

// toolsTime is how long, of a run, a tool was under way: the tools' times
// together, what two ran of the same moment counted once.
func toolsTime(tools []modelcalls.Tool) int64 {
	type span struct{ from, to time.Time }
	var spans []span
	for _, t := range tools {
		if t.Ended != nil && t.Ended.After(t.At) {
			spans = append(spans, span{t.At, *t.Ended})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from.Before(spans[j].from) })
	var total time.Duration
	var cur *span
	for i := range spans {
		s := spans[i]
		switch {
		case cur == nil:
			cur = &s
		case !s.from.After(cur.to):
			if s.to.After(cur.to) {
				cur.to = s.to
			}
		default:
			total += cur.to.Sub(cur.from)
			cur = &s
		}
	}
	if cur != nil {
		total += cur.to.Sub(cur.from)
	}
	return total.Milliseconds()
}

// failure says why a CLI that exited with an error did: the end of what it
// wrote to standard error, or else of what it wrote to standard output.
func failure(err error, stdout, stderr []byte) string {
	said := strings.TrimSpace(string(stderr))
	if said == "" {
		said = strings.TrimSpace(string(stdout))
	}
	if lines := strings.Split(said, "\n"); len(lines) > 6 {
		said = strings.Join(lines[len(lines)-6:], "\n")
	}
	if r := []rune(said); len(r) > 600 {
		said = "…" + string(r[len(r)-600:])
	}
	if said == "" {
		return err.Error()
	}
	return err.Error() + ": " + said
}

// stripFence takes an answer out of a markdown code fence, the way a model
// that was asked for JSON in words sometimes wraps it.
func stripFence(text string) string {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "```") {
		return t
	}
	t = strings.TrimPrefix(t, "```")
	if nl := strings.IndexByte(t, '\n'); nl >= 0 {
		t = t[nl+1:]
	}
	return strings.TrimSuffix(strings.TrimSpace(t), "```")
}

func compact(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return raw
	}
	return b.Bytes()
}

func credentialsOf(backend string) []string {
	switch backend {
	case Codex:
		return guard.CodexCredentialEnv
	case ClaudeCode:
		return guard.ClaudeCredentialEnv
	}
	// agy signs in through the system's credential store: no variable.
	return nil
}

func names(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			out = append(out, kv[:eq])
		}
	}
	return out
}

// Session is the event file of the runs, for a process that has no event
// stream of its own.
const Session = trace.SessionAgent

// The event of a run.
const (
	Component = "agent"
	TypeRun   = "agent_run"
)

// runEvent is what the event log keeps of a run: never the prompt or the
// answer, which may carry what is not to be kept.
type runEvent struct {
	Role     Role     `json:"role"`
	Backend  string   `json:"backend"`
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	Tools    Tools    `json:"tools"`
	Minutes  int      `json:"minutes"`
	USD      float64  `json:"usd,omitempty"`
	Status   Status   `json:"status"`
	Error    string   `json:"error,omitempty"`
	Tries    int      `json:"tries"`
	Denials  int      `json:"denials,omitempty"`
	Usage    Usage    `json:"usage"`
	Expanded Expanded `json:"expanded"`
	Unkept   string   `json:"unkept,omitempty"`
	// Calls are the run's calls in the record of model calls.
	Calls []string `json:"calls,omitempty"`
}

func (r *Runner) record(env Envelope, res Result) {
	w := r.Writer
	if w == nil {
		w = trace.GetGlobalWriter()
	}
	if w == nil {
		if env.StateRoot == "" {
			return
		}
		own, err := trace.NewEventWriter(env.StateRoot, Session)
		if err != nil {
			return
		}
		defer own.Close()
		w = own
	}
	p := env.Profile
	level := trace.LevelInfo
	if res.Status != StatusOK {
		level = trace.LevelWarn
	}
	opts := []trace.EventOption{trace.WithData(runEvent{
		Role: p.Role, Backend: p.Backend, Model: p.Model, Effort: p.Effort, Tools: p.Tools, Minutes: p.Minutes, USD: p.USD,
		Status: res.Status, Error: res.Error, Tries: res.Tries, Denials: res.Denials, Usage: res.Usage, Expanded: res.Expanded, Unkept: res.Unkept,
		Calls: res.Calls,
	})}
	if env.Issue > 0 {
		opts = append(opts, trace.WithIssue(env.Issue))
	}
	_ = w.Write(Component, TypeRun, level, opts...)
}
