package classifier

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// mark starts each line the sidecar's server says of its own (server.py);
// whatever else its container prints is not an answer.
const mark = "awkit-classify "

// How long a sidecar is waited for: to load its model, and to answer for
// one text. Variables for tests.
var (
	startTimeout   = 5 * time.Minute
	requestTimeout = 10 * time.Minute
)

// sidecarLimits are what a sidecar's container may use.
var sidecarLimits = []string{"--memory", "6g", "--pids-limit", "256"}

// Sidecar is a classification model in a container of its own: on no
// network, with a read-only root, as the agent user with no Linux
// capability, made and checked with docker before it is started, as every
// container of awkit's is. The text it reads may be an attack on whoever
// reads it, so nothing it could be talked into reaches anywhere: awkit
// writes it a line on its standard input, and reads its answer on its
// standard output.
//
// It is started when it is first asked, and stays until Close: loading the
// model is the slow part. One text is asked about at a time.
type Sidecar struct {
	Model  Model
	Docker container.Docker
	// Labels are put on its container: the project, and the awkit that
	// owns it, whose leftovers a later one removes.
	Labels []string
	// Threads is how many threads the model computes with; 0 is the
	// library's own choice.
	Threads int
	// Log says what the sidecar does; nil says nothing.
	Log func(format string, args ...any)

	mu   sync.Mutex
	proc *sidecarProc
	next int
}

// sidecarProc is a sidecar's container while it runs.
type sidecarProc struct {
	name  string
	stdin *io.PipeWriter
	// lines are what the server said of its own, without the mark; closed
	// when the container's output ended.
	lines chan string
	// done is closed when docker's attach returned, with ended set.
	done   chan struct{}
	ended  error
	cancel context.CancelFunc
	noise  *lastLines
}

// lastLines keeps the last lines a container printed that were not the
// server's own: what went wrong, when something did.
type lastLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *lastLines) add(line string) {
	if line = strings.TrimSpace(line); line == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > 12 {
		l.lines = l.lines[len(l.lines)-12:]
	}
}

func (l *lastLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, " | ")
}

// Name is the model and the image that runs it: another image's answers are
// not this one's.
func (s *Sidecar) Name() string { return strings.TrimPrefix(Image(s.Model), Repository+"-") }

func (s *Sidecar) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// Start starts the sidecar's container and waits for its model to be
// loaded. It is started by the first Classify otherwise.
func (s *Sidecar) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.running(ctx)
	return err
}

// running is the sidecar's container, started when it is not there.
func (s *Sidecar) running(ctx context.Context) (*sidecarProc, error) {
	if p := s.proc; p != nil {
		select {
		case <-p.done:
			s.proc = nil
		default:
			return p, nil
		}
	}
	image := Image(s.Model)
	name := Repository + "-" + container.DispatchID(s.Model.Kind)
	env := []string{}
	if s.Threads > 0 {
		env = append(env, "AWKIT_THREADS="+strconv.Itoa(s.Threads))
	}
	spec := container.RunSpec{Name: name, Image: image, Labels: s.Labels, Network: "none", Env: env, Limits: sidecarLimits}
	if err := container.Make(ctx, s.Docker, spec); err != nil {
		return nil, fmt.Errorf("the classifier's container could not be made (is its image built? `awkit classifier build` builds it): %w", err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	runCtx, cancel := context.WithCancel(context.Background())
	p := &sidecarProc{name: name, stdin: inW, lines: make(chan string, 16), done: make(chan struct{}), cancel: cancel, noise: &lastLines{}}
	go func() {
		p.ended = s.Docker.Run(runCtx, inR, outW, container.StartArgs(name)...)
		outW.Close()
		inR.Close()
		close(p.done)
	}()
	go func() {
		defer close(p.lines)
		scanner := bufio.NewScanner(outR)
		scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for scanner.Scan() {
			line := scanner.Text()
			if at := strings.Index(line, mark); at >= 0 {
				p.lines <- line[at+len(mark):]
				continue
			}
			p.noise.add(line)
		}
		// What is left of an output that could not be read on is let go.
		io.Copy(io.Discard, outR)
	}()
	s.proc = p
	started := time.Now()
	var ready struct {
		Ready    bool   `json:"ready"`
		Error    string `json:"error"`
		Revision string `json:"revision"`
	}
	select {
	case line, ok := <-p.lines:
		if !ok {
			s.kill(p)
			return nil, fmt.Errorf("the classifier's container ended before its model was loaded%s", p.why())
		}
		if err := json.Unmarshal([]byte(line), &ready); err != nil || !ready.Ready {
			s.kill(p)
			return nil, fmt.Errorf("the classifier's model could not be loaded: %s%s", firstOf(ready.Error, line), p.why())
		}
	case <-ctx.Done():
		s.kill(p)
		return nil, ctx.Err()
	case <-time.After(startTimeout):
		s.kill(p)
		return nil, fmt.Errorf("the classifier's model was not loaded within %v%s", startTimeout, p.why())
	}
	if ready.Revision != "" && ready.Revision != s.Model.Revision {
		s.kill(p)
		return nil, fmt.Errorf("the classifier's image holds the model at %s, not at %s: it is not the image awkit builds", ready.Revision, s.Model.Revision)
	}
	s.logf("the classifier %s is ready, in a container on no network (its model took %v to load)", s.Model.Kind, time.Since(started).Round(100*time.Millisecond))
	return p, nil
}

// why is what the container printed, and how its attach ended, for an error.
func (p *sidecarProc) why() string {
	var parts []string
	select {
	case <-p.done:
		if p.ended != nil {
			parts = append(parts, p.ended.Error())
		}
	default:
	}
	if noise := p.noise.String(); noise != "" {
		parts = append(parts, "it printed: "+noise)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// kill ends a sidecar's container: its input is closed, the container is
// removed (ending docker's attach does not stop it), and the attach is
// stopped.
func (s *Sidecar) kill(p *sidecarProc) {
	p.stdin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s.Docker.Output(ctx, "rm", "--force", p.name)
	p.cancel()
	if s.proc == p {
		s.proc = nil
	}
}

// Classify asks the model about one text.
func (s *Sidecar) Classify(ctx context.Context, text string) (guard.Classification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.running(ctx)
	if err != nil {
		return guard.Classification{}, err
	}
	s.next++
	id := s.next
	request, err := json.Marshal(map[string]any{"id": id, "text": text})
	if err != nil {
		return guard.Classification{}, err
	}
	written := make(chan error, 1)
	go func() {
		_, err := p.stdin.Write(append(request, '\n'))
		written <- err
	}()
	timeout := time.After(requestTimeout)
	for {
		select {
		case err := <-written:
			if err != nil {
				s.kill(p)
				return guard.Classification{}, fmt.Errorf("the classifier's container could not be written to%s", p.why())
			}
			written = nil
		case line, ok := <-p.lines:
			if !ok {
				s.kill(p)
				return guard.Classification{}, fmt.Errorf("the classifier's container ended while it was asked%s", p.why())
			}
			var answer struct {
				ID     *int     `json:"id"`
				Score  *float64 `json:"score"`
				Label  string   `json:"label"`
				Detail string   `json:"detail"`
				Error  string   `json:"error"`
			}
			if err := json.Unmarshal([]byte(line), &answer); err != nil {
				s.kill(p)
				return guard.Classification{}, fmt.Errorf("the classifier said %q, which is no answer", line)
			}
			if answer.ID == nil || *answer.ID != id {
				// An answer to another question: there is none it could be
				// to, since one is asked at a time, so it is not believed.
				continue
			}
			if answer.Error != "" {
				return guard.Classification{}, fmt.Errorf("the classifier %s could not read the text: %s", s.Model.Kind, answer.Error)
			}
			if answer.Score == nil {
				return guard.Classification{}, errors.New("the classifier's answer has no score")
			}
			return guard.Classification{Score: *answer.Score, Label: answer.Label, Reason: answer.Detail}, nil
		case <-ctx.Done():
			// An answer that comes late is to a question no one waits for:
			// the container is ended, and the next question starts another.
			s.kill(p)
			return guard.Classification{}, ctx.Err()
		case <-timeout:
			s.kill(p)
			return guard.Classification{}, fmt.Errorf("the classifier %s gave no answer within %v", s.Model.Kind, requestTimeout)
		}
	}
}

// Close ends the sidecar's container, when it has one.
func (s *Sidecar) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil {
		return nil
	}
	p := s.proc
	// Its input closed, the server ends by itself; it is removed whether or
	// not it did.
	p.stdin.Close()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
	}
	s.kill(p)
	return nil
}
