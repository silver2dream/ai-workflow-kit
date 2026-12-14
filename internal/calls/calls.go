// Package calls keeps a record of every call awkit makes to an AI model:
// who made it and for what, which provider and model answered, how it ended,
// how long it took, what it used and cost, and where what it was asked and
// answered is kept. The record is JSON Lines under .ai/state/calls/, one
// file a process, for a person to trace and to analyse (awkit calls, the
// workbench). See docs/developer/specs/model-calls.
//
// A call is begun (a start line) and ended (a call line). Every call to a
// model goes through one of two places that do this: agent.Runner.Run, and
// Ask here, around a provider.
package calls

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Version is the version of the record's format. Version 2 adds what a
// call's thinking took (Usage.Thinking), how its time went (Phases), the
// documents its question carried (Files), and the outcome line: what became
// of its answer. A record of version 1 is read as it is: what it lacks is not
// known.
const Version = 2

// The kinds of a line.
const (
	KindStart = "start"
	KindCall  = "call"
	// KindOutcome says what became of a call's answer, once the one that
	// asked has used it, or could not.
	KindOutcome = "outcome"
)

// How a call is made.
const (
	// ModeAgent is a run of an agent: it may use tools, over many turns.
	ModeAgent = "agent"
	// ModeQuestion is one question and its answer.
	ModeQuestion = "question"
)

// How a call ended.
const (
	StatusOK      = "ok"
	StatusError   = "error"
	StatusStopped = "stopped"
	StatusTimeout = "timeout"
	StatusBudget  = "budget"
)

// What a call was for: For.Source.
const (
	SourceEngine    = "engine"
	SourceCouncil   = "council"
	SourceGuard     = "guard"
	SourceInterpret = "interpret"
	SourceLessons   = "lessons"
	SourceReview    = "review"
	SourceTry       = "try"
	SourceEval      = "eval"
	// SourceLogin is a CLI asked a word so that it shows its login (egress).
	SourceLogin = "login"
)

// Dir is the folder of the record, in a project's state.
func Dir(root string) string { return layout.State(root, "calls") }

// BodiesDir is where what a call was asked and answered is kept when it is
// kept nowhere else.
func BodiesDir(root string) string { return filepath.Join(Dir(root), "bodies") }

// For is what a call was for. Source says which part of awkit made it; the
// other fields are set where they mean something for that source.
type For struct {
	Source string `json:"source"`
	// Run is the engine's run; Plan the council's plan.
	Run  string `json:"run,omitempty"`
	Plan string `json:"plan,omitempty"`
	// Topic is the council's topic.
	Topic string `json:"topic,omitempty"`
	// Step is the step: of a lane, of a meeting, of a check.
	Step string `json:"step,omitempty"`
	// Role is the role that was asked: implementer, reviewer, skeptic…
	Role  string `json:"role,omitempty"`
	Issue int    `json:"issue,omitempty"`
	PR    int    `json:"pr,omitempty"`
	// Try counts the times the same thing was asked, from 1.
	Try int `json:"try,omitempty"`
	// Check is the guard's check (judge, moderation, personal); Piece where
	// what it read came from.
	Check string `json:"check,omitempty"`
	Piece string `json:"piece,omitempty"`
}

// merge lays the fields o sets over f.
func (f For) merge(o For) For {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&f.Source, o.Source)
	set(&f.Run, o.Run)
	set(&f.Plan, o.Plan)
	set(&f.Topic, o.Topic)
	set(&f.Step, o.Step)
	set(&f.Role, o.Role)
	set(&f.Check, o.Check)
	set(&f.Piece, o.Piece)
	if o.Issue != 0 {
		f.Issue = o.Issue
	}
	if o.PR != 0 {
		f.PR = o.PR
	}
	if o.Try != 0 {
		f.Try = o.Try
	}
	return f
}

// By is the awkit process that made a call.
type By struct {
	Command string `json:"command"`
	PID     int    `json:"pid"`
}

// Usage is what a call used.
type Usage struct {
	Input  int `json:"input"`
	Cached int `json:"cached"`
	Output int `json:"output"`
	// Thinking is how many of the output tokens were thinking, as the one
	// that answered said; nil when it did not say.
	Thinking *int    `json:"thinking,omitempty"`
	Turns    int     `json:"turns,omitempty"`
	USD      float64 `json:"usd"`
	// USDKnown says the provider said what the call cost: without it, USD
	// is not known, which is not 0.
	USDKnown bool `json:"usd_known"`
}

// Phases are how a call's time went, in milliseconds, as far as the one that
// answered said: thinking; writing its answer and its tools' input; waiting
// for its tools. What is nil is not known. The rest of the call's time is
// starting, reading the question and waiting for the model.
type Phases struct {
	Thinking *int64 `json:"thinking_ms,omitempty"`
	Writing  *int64 `json:"writing_ms,omitempty"`
	Tools    *int64 `json:"tools_ms,omitempty"`
}

// File is a document a call's question carried: its path, how many bytes of
// it were shown, and whether it was cut short.
type File struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
	Cut   bool   `json:"cut,omitempty"`
}

// What became of a file an answer was about: FileOut.Did.
const (
	DidChanged   = "changed"
	DidWritten   = "written"
	DidUnchanged = "unchanged"
	DidRefused   = "refused"
	// DidMissing: the answer did not answer for a file it had to.
	DidMissing = "missing"
	// DidLeft: the answer answered for the file in a way that could not be
	// taken (a whole document too long, an empty one).
	DidLeft = "left"
)

// FileOut is what an answer did to a file: changed it (Changes, and NotMade
// of its changes that could not be made), wrote it whole, left it, or was
// turned away from it.
type FileOut struct {
	Path    string `json:"path"`
	Did     string `json:"did"`
	Changes int    `json:"changes,omitempty"`
	NotMade int    `json:"not_made,omitempty"`
}

// Outcome is what became of a call's answer: used, or not and why, and what
// it did to the files.
type Outcome struct {
	Used  bool      `json:"used"`
	Why   string    `json:"why,omitempty"`
	Files []FileOut `json:"files,omitempty"`
}

// Body is what a call was asked, or answered: its size, its hash, and the
// file it is kept in, from the project's root.
type Body struct {
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Kept   string `json:"kept,omitempty"`
}

// Tools counts the tools an agent used in a call.
type Tools struct {
	Count  int `json:"count"`
	Denied int `json:"denied"`
	Failed int `json:"failed"`
}

// Record is a line of the record: the start of a call, or the call.
type Record struct {
	V    int       `json:"v"`
	Kind string    `json:"kind"`
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	// Ended and MS are when the call ended and how long it took.
	Ended *time.Time `json:"ended,omitempty"`
	MS    int64      `json:"ms,omitempty"`
	By    By         `json:"by"`
	For   For        `json:"for"`
	// Provider is who answered: claude, codex, agy, or a provider of the
	// configuration.
	Provider string `json:"provider"`
	Mode     string `json:"mode"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// AnsweredBy is the model the provider says answered, when it says.
	AnsweredBy string  `json:"answered_by,omitempty"`
	Status     string  `json:"status,omitempty"`
	Error      string  `json:"error,omitempty"`
	Usage      *Usage  `json:"usage,omitempty"`
	Phases     *Phases `json:"phases,omitempty"`
	Tools      *Tools  `json:"tools,omitempty"`
	// Files are the documents the question carried.
	Files  []File `json:"files,omitempty"`
	Prompt *Body  `json:"prompt,omitempty"`
	Answer *Body  `json:"answer,omitempty"`
	// Outcome is what became of the answer: on its own line, and on the
	// call once read.
	Outcome *Outcome `json:"outcome,omitempty"`
	// Redacted counts the credentials and personal data masked in what the
	// record says (its error).
	Redacted int `json:"redacted,omitempty"`
}

type scopeKey struct{}

// scope is what a context says of the calls made with it.
type scope struct {
	root string
	f    For
	kept string
	// reads are the documents the next call's question carries; noted is
	// where the id of the call made with the context is told.
	reads []File
	noted *noted
}

// noted is the id of a call, told to the one that made it.
type noted struct {
	mu sync.Mutex
	id string
}

func scopeOf(ctx context.Context) scope {
	if ctx == nil {
		return scope{}
	}
	s, _ := ctx.Value(scopeKey{}).(scope)
	return s
}

// In says the calls made with the context are of the project at root: their
// record is kept there. A call made with no project is not recorded.
func In(ctx context.Context, root string) context.Context {
	s := scopeOf(ctx)
	s.root = root
	return context.WithValue(ctx, scopeKey{}, s)
}

// With says what the calls made with the context are for: the fields f sets
// are laid over the ones the context had.
func With(ctx context.Context, f For) context.Context {
	s := scopeOf(ctx)
	s.f = s.f.merge(f)
	return context.WithValue(ctx, scopeKey{}, s)
}

// KeptAt says what the next call made with the context is asked and answers
// is kept in a file of its own, at path (from the project's root, or whole):
// the record points there and keeps no copy.
func KeptAt(ctx context.Context, path string) context.Context {
	s := scopeOf(ctx)
	s.kept = path
	return context.WithValue(ctx, scopeKey{}, s)
}

// Reading says the next call made with the context carries these documents
// in its question.
func Reading(ctx context.Context, files []File) context.Context {
	s := scopeOf(ctx)
	s.reads = files
	return context.WithValue(ctx, scopeKey{}, s)
}

// Noting returns a context whose call tells its id, and the way to ask for
// it once the call began: the one that asked writes what became of the
// answer under that id (Settled). The id is "" while no call began.
func Noting(ctx context.Context) (context.Context, func() string) {
	s := scopeOf(ctx)
	n := &noted{}
	s.noted = n
	return context.WithValue(ctx, scopeKey{}, s), func() string {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.id
	}
}

// Settled writes what became of the answer of the call of id, to the
// project the context names. A call of no project, or no id, has none.
func Settled(ctx context.Context, id string, o Outcome) error {
	root := RootOf(ctx)
	if root == "" || id == "" {
		return nil
	}
	if o.Why != "" {
		o.Why, _ = guard.Redact(o.Why)
	}
	at := now()
	return write(root, Record{V: Version, Kind: KindOutcome, ID: id, At: at, By: By{Command: command, PID: os.Getpid()}, Outcome: &o})
}

// ForOf is what the context says the calls made with it are for.
func ForOf(ctx context.Context) For { return scopeOf(ctx).f }

// RootOf is the project the context's calls are of; "" when it names none.
func RootOf(ctx context.Context) string { return scopeOf(ctx).root }

var (
	// started names this process's file: a process writes a file of its
	// own, so that processes do not write one file at once.
	started = time.Now()
	command = commandName()
	// now tells the time; replaced in tests.
	now = time.Now

	writing sync.Mutex
)

func commandName() string {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		return os.Args[1]
	}
	return filepath.Base(os.Args[0])
}

// fileOf is the file of this process for the day of at.
func fileOf(root string, at time.Time) string {
	return filepath.Join(Dir(root), at.Local().Format("2006-01-02"), fmt.Sprintf("%s-%d.jsonl", started.Format("150405"), os.Getpid()))
}

// write adds a record's line to this process's file.
func write(root string, rec Record) error { return writeLine(root, rec.At, rec) }

// writeLine adds a line to this process's file of the day of at. The file is
// opened and closed for each line: a test's folder, or a project, is never
// held open.
func writeLine(root string, at time.Time, line any) error {
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	file := fileOf(root, at)
	writing.Lock()
	defer writing.Unlock()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// newID names a call: the time, then a few random digits, so that the names
// sort as the calls began.
func newID(at time.Time) string {
	raw := make([]byte, 3)
	_, _ = rand.Read(raw)
	return at.UTC().Format("20060102T150405.000Z") + "-" + hex.EncodeToString(raw)
}

// Call is a call that began: End it.
type Call struct {
	root  string
	rec   Record
	kept  string
	ended bool
}

// Begin writes the start of a call to the project the context names, and
// returns it, to End. With no project in the context, nothing is written and
// End does nothing.
func Begin(ctx context.Context, provider, mode, model, effort string) *Call {
	s := scopeOf(ctx)
	at := now()
	c := &Call{root: s.root, kept: s.kept, rec: Record{
		V: Version, Kind: KindStart, ID: newID(at), At: at,
		By: By{Command: command, PID: os.Getpid()}, For: s.f,
		Provider: provider, Mode: mode, Model: model, Effort: effort,
		Files: s.reads,
	}}
	if n := s.noted; n != nil {
		n.mu.Lock()
		n.id = c.rec.ID
		n.mu.Unlock()
	}
	if c.root != "" {
		_ = write(c.root, c.rec)
	}
	return c
}

// ID is the call's name in the record.
func (c *Call) ID() string { return c.rec.ID }

// Asked says what the call was asked.
func (c *Call) Asked(prompt string) {
	c.rec.Prompt = c.body(prompt, "prompt.md")
}

// Ended is how a call ended.
type Ended struct {
	Status string
	Error  string
	Usage  Usage
	// Answer is what it answered; AnsweredBy the model that did, when the
	// provider said.
	Answer     string
	AnsweredBy string
	Tools      *Tools
	// Phases are how its time went, as far as the one that answered said.
	Phases *Phases
}

// End writes how the call ended. A call is ended once; another End does
// nothing.
func (c *Call) End(e Ended) {
	if c == nil || c.ended {
		return
	}
	c.ended = true
	if c.root == "" {
		return
	}
	end := now()
	rec := c.rec
	rec.Kind, rec.Ended, rec.MS = KindCall, &end, end.Sub(rec.At).Milliseconds()
	rec.Status, rec.AnsweredBy, rec.Tools, rec.Phases = e.Status, e.AnsweredBy, e.Tools, e.Phases
	if rec.Status == "" {
		rec.Status = StatusOK
	}
	if e.Error != "" {
		masked, found := guard.Redact(e.Error)
		rec.Error, rec.Redacted = masked, len(found)
	}
	u := e.Usage
	u.USDKnown = u.USDKnown || u.USD > 0 || CostReported(rec.Provider)
	// A call that did not end well and said nothing of what it used (one
	// stopped, or that timed out, before its CLI reported) used what is not
	// known: no usage, rather than none.
	if rec.Status == StatusOK || u.Input+u.Cached+u.Output > 0 || u.USD > 0 {
		rec.Usage = &u
	}
	if e.Answer != "" || rec.Status == StatusOK {
		rec.Answer = c.body(e.Answer, "answer.txt")
	}
	_ = write(c.root, rec)
}

// body is the record of a prompt or an answer, kept where the context said,
// or in the call's folder of bodies.
func (c *Call) body(text, name string) *Body {
	sum := sha256.Sum256([]byte(text))
	b := &Body{Bytes: len(text), SHA256: hex.EncodeToString(sum[:])}
	if c.root == "" {
		return b
	}
	if c.kept != "" {
		b.Kept = c.relative(c.kept)
		return b
	}
	file := filepath.Join(BodiesDir(c.root), c.rec.At.Local().Format("2006-01-02"), c.rec.ID, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err == nil && os.WriteFile(file, []byte(text), 0o644) == nil {
		b.Kept = c.relative(file)
	}
	return b
}

func (c *Call) relative(path string) string {
	if rel, err := filepath.Rel(c.root, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

// CostReported says whether a provider says what a call cost even when it
// cost nothing: the Claude CLI does; codex does not.
func CostReported(provider string) bool {
	return provider == "claude" || provider == "claude-code"
}
