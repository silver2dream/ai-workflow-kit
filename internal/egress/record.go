package egress

import (
	"sync"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// The event of a connection.
const (
	Component      = "egress"
	TypeConnection = "egress"
)

// maxRefused is how many refused requests a connection's event lists; the
// rest are counted.
const maxRefused = 20

// Dispatch is whose connections a listener carries.
type Dispatch struct {
	// StateRoot is the project, where the events go when the process has
	// no event stream of its own.
	StateRoot string
	Issue     int
}

// Connection is what one connection of a container did. It keeps no
// content and no header: what went where, what was refused and why.
type Connection struct {
	Role string `json:"role"`
	Host string `json:"host"`
	// Allowed: the tunnel was opened. A refused request inside it is in
	// Refused.
	Allowed bool `json:"allowed"`
	// Reason is why the connection was refused or ended badly.
	Reason string `json:"reason,omitempty"`
	Rule   string `json:"rule,omitempty"`
	// Background: a refused host the CLI reaches on its own; no verdict
	// was made.
	Background bool `json:"background,omitempty"`
	Requests   int  `json:"requests"`
	// Login is the login the proxy put into requests of this connection, by
	// name (never the login itself), and LoginPut how many it was put into.
	Login    string `json:"login,omitempty"`
	LoginPut int    `json:"login_put,omitempty"`
	// Statuses counts what the host answered the requests let through, by
	// status: a host that refuses the login says so here.
	Statuses map[int]int `json:"statuses,omitempty"`
	// Refused are the requests refused inside the tunnel, the first
	// maxRefused of them; RefusedMore counts the rest.
	Refused     []Refusal `json:"refused,omitempty"`
	RefusedMore int       `json:"refused_more,omitempty"`
	Up          int64     `json:"bytes_up"`
	Down        int64     `json:"bytes_down"`
	Seconds     float64   `json:"seconds"`
}

// Refusal is one refused request: its method, its path without the query,
// and why.
type Refusal struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
	// Background: the CLI asked on its own; no verdict was made.
	Background bool `json:"background,omitempty"`
}

// Recorder is where the proxy says what it did.
type Recorder interface {
	Connection(d Dispatch, c Connection)
	Verdict(d Dispatch, v guard.Verdict)
}

// TraceRecorder writes the events to the event stream of the process, or,
// when it has none, to the project's egress file. Close it when the
// sessions that use it are closed.
type TraceRecorder struct {
	// Writer is where the events go; nil is the process's stream.
	Writer *trace.EventWriter

	mu  sync.Mutex
	own map[string]*trace.EventWriter
}

// Connection writes a connection's event.
func (r *TraceRecorder) Connection(d Dispatch, c Connection) {
	w := r.writer(d.StateRoot)
	if w == nil {
		return
	}
	level := trace.LevelInfo
	if !c.Allowed || len(c.Refused) > 0 || c.Reason != "" {
		level = trace.LevelWarn
	}
	opts := []trace.EventOption{trace.WithData(c)}
	if d.Issue > 0 {
		opts = append(opts, trace.WithIssue(d.Issue))
	}
	_ = w.Write(Component, TypeConnection, level, opts...)
}

// Verdict records a verdict where every verdict goes.
func (r *TraceRecorder) Verdict(d Dispatch, v guard.Verdict) {
	guard.Record(d.StateRoot, []guard.Verdict{v}, d.Issue)
}

// Close closes the files the recorder opened.
func (r *TraceRecorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for root, w := range r.own {
		w.Close()
		delete(r.own, root)
	}
	return nil
}

func (r *TraceRecorder) writer(stateRoot string) *trace.EventWriter {
	if r.Writer != nil {
		return r.Writer
	}
	if w := trace.GetGlobalWriter(); w != nil {
		return w
	}
	if stateRoot == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if w, ok := r.own[stateRoot]; ok {
		return w
	}
	w, err := trace.NewEventWriter(stateRoot, trace.SessionEgress)
	if err != nil {
		return nil
	}
	if r.own == nil {
		r.own = map[string]*trace.EventWriter{}
	}
	r.own[stateRoot] = w
	return w
}
