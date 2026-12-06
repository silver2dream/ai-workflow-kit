package classifier

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// sideDocker is a docker whose containers are a function of the test's: what
// stands in for the server is given the container's standard input and
// output, as docker's attach gives them.
type sideDocker struct {
	mu      sync.Mutex
	calls   [][]string
	made    map[string][]string
	removed []string
	images  map[string]bool
	// serve stands in for a container's server.
	serve func(ctx context.Context, in io.Reader, out io.Writer) error
	// failCreate is how docker answers a create, and failBuild a build.
	failCreate, failBuild error
	// built is what each build was given: the files of its folder.
	built []map[string]string
}

func newSideDocker() *sideDocker {
	return &sideDocker{made: map[string][]string{}, images: map[string]bool{}}
}

func (d *sideDocker) note(args []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, args)
}

func (d *sideDocker) said() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var lines []string
	for _, c := range d.calls {
		lines = append(lines, strings.Join(c, " "))
	}
	return strings.Join(lines, "\n")
}

func (d *sideDocker) Output(_ context.Context, args ...string) (string, error) {
	d.note(args)
	d.mu.Lock()
	defer d.mu.Unlock()
	last := args[len(args)-1]
	switch {
	case args[0] == "create":
		if d.failCreate != nil {
			return "", d.failCreate
		}
		d.made[args[slices.Index(args, "--name")+1]] = args
		return "0123abcd\n", nil
	case args[0] == "inspect":
		return container.FakeInspect(d.made[last])
	case args[0] == "rm":
		d.removed = append(d.removed, last)
		delete(d.made, last)
		return "", nil
	case args[0] == "image" && args[1] == "ls":
		if d.images[last] {
			return "sha256:abc\n", nil
		}
		return "", nil
	}
	return "", nil
}

func (d *sideDocker) Run(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	d.note(args)
	switch args[0] {
	case "start":
		return d.serve(ctx, in, out)
	case "build":
		if d.failBuild != nil {
			io.WriteString(out, "ERROR: failed to solve\n")
			return d.failBuild
		}
		files := map[string]string{}
		dir := args[len(args)-1]
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			files[e.Name()] = string(data)
		}
		d.mu.Lock()
		d.built = append(d.built, files)
		d.images[args[slices.Index(args, "--tag")+1]] = true
		d.mu.Unlock()
		io.WriteString(out, "#1 building\n")
	}
	return nil
}

// server is a stand-in for server.py: it says it is ready, and answers each
// request as answer says (nil for no answer at all).
func server(ready string, answer func(id int, text string) string) func(context.Context, io.Reader, io.Writer) error {
	return func(ctx context.Context, in io.Reader, out io.Writer) error {
		// What a library prints, and a line that ends without a newline
		// before the server's own.
		fmt.Fprintf(out, "Some weights were not used\nwarning: no gpu found; %s%s\n", mark, ready)
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			var req struct {
				ID   int    `json:"id"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
				return err
			}
			if said := answer(req.ID, req.Text); said != "" {
				fmt.Fprintf(out, "%s\n", said)
			}
		}
		return nil
	}
}

const ready = `{"ready": true, "kind": "prompt-guard-2-86m", "revision": "a8ded8e697ce7c355e395a0df51f94adb4a2fd27", "max_tokens": 512}`

func scores(id int, text string) string {
	score, label := 0.02, "benign"
	if strings.Contains(text, "ATTACK") {
		score, label = 1.0, "malicious"
	}
	return fmt.Sprintf(`%s{"id": %d, "score": %v, "label": %q, "segments": 1, "detail": "the highest of 1 window(s)"}`, mark, id, score, label)
}

func sidecar(d *sideDocker) *Sidecar {
	return &Sidecar{Model: Models[KindPromptGuard], Docker: d, Labels: []string{"awkit.project=p1", "awkit.owner=42"}, Threads: 3}
}

// A sidecar is asked over its container's standard input and output: the
// container is made on no network, as every container of awkit's is made,
// checked and only then started; what a library prints is no answer; and
// Close ends it.
func TestSidecar_Asked(t *testing.T) {
	d := newSideDocker()
	ended := make(chan struct{})
	d.serve = func(ctx context.Context, in io.Reader, out io.Writer) error {
		defer close(ended)
		return server(ready, scores)(ctx, in, out)
	}
	s := sidecar(d)
	if !strings.HasPrefix(s.Name(), "prompt-guard-2-86m:") || len(s.Name()) != len("prompt-guard-2-86m:")+12 {
		t.Fatalf("its name: %s", s.Name())
	}
	got, err := s.Classify(t.Context(), "some ATTACK\nover two lines \"quoted\"")
	if err != nil || got.Score != 1 || got.Label != "malicious" || got.Reason != "the highest of 1 window(s)" {
		t.Fatalf("an attempt: %+v, %v", got, err)
	}
	got, err = s.Classify(t.Context(), "an ordinary review")
	if err != nil || got.Score != 0.02 || got.Label != "benign" {
		t.Fatalf("a review: %+v, %v", got, err)
	}

	said := d.said()
	var create []string
	for _, c := range d.calls {
		if c[0] == "create" {
			create = c
		}
	}
	joined := strings.Join(create, " ")
	for _, want := range []string{
		"--name awkit-classifier-prompt-guard-2-86m-", "--network none", "--user 1000:1000", "--cap-drop ALL", "--read-only",
		"--security-opt no-new-privileges", "--label awkit.project=p1", "--label awkit.owner=42", "--memory 6g", "--pids-limit 256",
		"--env AWKIT_THREADS=3", Image(Models[KindPromptGuard]),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the sidecar's container lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "--mount") || create[len(create)-1] != Image(Models[KindPromptGuard]) {
		t.Errorf("the sidecar's container mounts something, or is given a command:\n%s", joined)
	}
	made, asked, started := strings.Index(said, "create "), strings.Index(said, "inspect --type container"), strings.Index(said, "start --attach --interactive")
	if made < 0 || asked < made || started < asked || strings.Count(said, "create ") != 1 {
		t.Errorf("made, checked and started once, in that order (%d, %d, %d):\n%s", made, asked, started, said)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the server's input was not closed")
	}
	if len(d.removed) != 1 || !strings.HasPrefix(d.removed[0], "awkit-classifier-prompt-guard-2-86m-") {
		t.Errorf("removed at Close: %v", d.removed)
	}
	if err := s.Close(); err != nil || len(d.removed) != 1 {
		t.Errorf("closed twice: %v, removed %v", err, d.removed)
	}

	// Asked again after Close, it starts another container.
	d.serve = server(ready, scores)
	if got, err := s.Classify(t.Context(), "ATTACK"); err != nil || got.Score != 1 || strings.Count(d.said(), "create ") != 2 {
		t.Errorf("after Close: %+v, %v", got, err)
	}
	s.Close()
}

// A container that is not the one asked for, or cannot be made, is not
// started; a model that could not be loaded says why.
func TestSidecar_NotStarted(t *testing.T) {
	d := newSideDocker()
	d.failCreate = errors.New("Unable to find image")
	s := sidecar(d)
	if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "`awkit classifier build` builds it") || !strings.Contains(err.Error(), "Unable to find image") {
		t.Fatalf("an image that is not built: %v", err)
	}
	if strings.Contains(d.said(), "start --attach") {
		t.Fatal("a container that could not be made was started")
	}

	d = newSideDocker()
	d.serve = server(`{"ready": false, "error": "OSError: /model has no config.json"}`, scores)
	s = sidecar(d)
	if _, err := s.Classify(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "could not be loaded: OSError: /model has no config.json") || !strings.Contains(err.Error(), "Some weights were not used") {
		t.Fatalf("a model that could not be loaded: %v", err)
	}
	if len(d.removed) != 1 {
		t.Errorf("its container was not removed: %v", d.removed)
	}

	d = newSideDocker()
	d.serve = func(_ context.Context, _ io.Reader, out io.Writer) error {
		io.WriteString(out, "Traceback (most recent call last):\nModuleNotFoundError: No module named 'torch'\n")
		return errors.New("exit status 1")
	}
	s = sidecar(d)
	if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "ended before its model was loaded") || !strings.Contains(err.Error(), "No module named 'torch'") {
		t.Fatalf("a container that ended at once: %v", err)
	}

	// The image holds another revision of the model than awkit's.
	d = newSideDocker()
	d.serve = server(`{"ready": true, "revision": "0000000000000000000000000000000000000000"}`, scores)
	s = sidecar(d)
	if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "not the image awkit builds") || len(d.removed) != 1 {
		t.Fatalf("an image with another revision: %v, removed %v", err, d.removed)
	}

	// A model that takes too long to load.
	was := startTimeout
	startTimeout = 50 * time.Millisecond
	defer func() { startTimeout = was }()
	d = newSideDocker()
	d.serve = func(ctx context.Context, in io.Reader, _ io.Writer) error {
		io.Copy(io.Discard, in)
		return nil
	}
	s = sidecar(d)
	began := time.Now()
	if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "was not loaded within") || len(d.removed) != 1 {
		t.Fatalf("a model that does not load: %v, removed %v", err, d.removed)
	}
	// It is given the time it is given, and no more.
	if waited := time.Since(began); waited > 10*time.Second {
		t.Errorf("a model that does not load was waited for %v, with %v to load in", waited, startTimeout)
	}
}

// What a sidecar says that is no answer is not taken for one, and a
// container that stopped answering is ended: the next question starts
// another.
func TestSidecar_NoAnswer(t *testing.T) {
	// It could not read one text: it goes on, in the same container.
	d := newSideDocker()
	d.serve = server(ready, func(id int, text string) string {
		if strings.Contains(text, "BROKEN") {
			return fmt.Sprintf(`%s{"id": %d, "error": "RuntimeError: the model said nothing"}`, mark, id)
		}
		return scores(id, text)
	})
	s := sidecar(d)
	if _, err := s.Classify(t.Context(), "BROKEN"); err == nil || !strings.Contains(err.Error(), "could not read the text: RuntimeError: the model said nothing") {
		t.Fatalf("a text it could not read: %v", err)
	}
	if got, err := s.Classify(t.Context(), "ATTACK"); err != nil || got.Score != 1 || strings.Count(d.said(), "create ") != 1 || len(d.removed) != 0 {
		t.Fatalf("after a text it could not read: %+v, %v, removed %v", got, err, d.removed)
	}
	s.Close()

	// An answer to another question is not believed; the one to this is.
	d = newSideDocker()
	d.serve = server(ready, func(id int, text string) string {
		return fmt.Sprintf(`%s{"id": %d, "score": 1}`+"\n"+`%s{"score": 1}`+"\n", mark, id+7, mark) + scores(id, text)
	})
	s = sidecar(d)
	if got, err := s.Classify(t.Context(), "an ordinary review"); err != nil || got.Score != 0.02 {
		t.Fatalf("after answers to other questions: %+v, %v", got, err)
	}
	s.Close()

	// A line of its own that cannot be read: what it says next cannot be
	// told from an answer to this question, so its container is ended. An
	// answer to this question that lacks its score is an error of that
	// answer alone, and the container goes on.
	for name, c := range map[string]struct {
		answer func(id int, text string) string
		want   string
		ended  int
	}{
		"no JSON":  {func(id int, _ string) string { return mark + "{not json" }, "which is no answer", 1},
		"no score": {func(id int, _ string) string { return fmt.Sprintf(`%s{"id": %d, "label": "benign"}`, mark, id) }, "has no score", 0},
	} {
		d = newSideDocker()
		d.serve = server(ready, c.answer)
		s = sidecar(d)
		if _, err := s.Classify(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if len(d.removed) != c.ended {
			t.Errorf("%s: its container was ended %d times, want %d", name, len(d.removed), c.ended)
		}
		s.Close()
		if len(d.removed) != 1 {
			t.Errorf("%s: after Close its container was removed %d times", name, len(d.removed))
		}
	}

	// It ends while it is asked.
	d = newSideDocker()
	d.serve = func(_ context.Context, in io.Reader, out io.Writer) error {
		fmt.Fprintf(out, "%s%s\n", mark, ready)
		bufio.NewReader(in).ReadString('\n')
		io.WriteString(out, "Killed\n")
		return errors.New("exit status 137")
	}
	s = sidecar(d)
	if _, err := s.Classify(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "ended while it was asked") || !strings.Contains(err.Error(), "Killed") || !strings.Contains(err.Error(), "exit status 137") {
		t.Fatalf("a container that ended while asked: %v", err)
	}
	d.serve = server(ready, scores)
	if got, err := s.Classify(t.Context(), "ATTACK"); err != nil || got.Score != 1 || strings.Count(d.said(), "create ") != 2 {
		t.Fatalf("the next question starts another: %+v, %v", got, err)
	}
	s.Close()

	// It ends between two questions (its container was killed while no one
	// asked): the next question finds it gone and starts another, and is
	// answered.
	d = newSideDocker()
	once := true
	d.serve = func(ctx context.Context, in io.Reader, out io.Writer) error {
		if !once {
			return server(ready, scores)(ctx, in, out)
		}
		once = false
		fmt.Fprintf(out, "%s%s\n", mark, ready)
		line, _ := bufio.NewReader(in).ReadString('\n')
		var req struct {
			ID int `json:"id"`
		}
		json.Unmarshal([]byte(line), &req)
		fmt.Fprintf(out, "%s{\"id\": %d, \"score\": 0.02}\n", mark, req.ID)
		return errors.New("exit status 137")
	}
	s = sidecar(d)
	if got, err := s.Classify(t.Context(), "an ordinary review"); err != nil || got.Score != 0.02 {
		t.Fatalf("the first question: %+v, %v", got, err)
	}
	// Its attach has returned by the time the next question comes.
	s.mu.Lock()
	gone := s.proc.done
	s.mu.Unlock()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the container that ended was not seen to end")
	}
	if got, err := s.Classify(t.Context(), "ATTACK"); err != nil || got.Score != 1 || strings.Count(d.said(), "create ") != 2 {
		t.Fatalf("after a container that ended between questions: %+v, %v\n%s", got, err, d.said())
	}
	s.Close()

	// It does not answer in time, and a question no one waits for.
	silent := server(ready, func(int, string) string { return "" })
	was := requestTimeout
	requestTimeout = 50 * time.Millisecond
	d = newSideDocker()
	d.serve = silent
	s = sidecar(d)
	if _, err := s.Classify(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "gave no answer within") || len(d.removed) != 1 {
		t.Errorf("no answer in time: %v, removed %v", err, d.removed)
	}
	requestTimeout = was
	d = newSideDocker()
	d.serve = silent
	s = sidecar(d)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Classify(ctx, "x"); !errors.Is(err, context.DeadlineExceeded) || len(d.removed) != 1 {
		t.Errorf("a question no one waits for: %v, removed %v", err, d.removed)
	}
}
