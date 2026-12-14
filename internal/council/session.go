package council

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// ErrBudget is returned when a plan has made as many model calls as its
// roster allows.
var ErrBudget = errors.New("the plan has used up the model calls its roster allows")

// session asks the model on behalf of the roles. It counts the calls, keeps
// every prompt and answer on disk, and remembers the answers it could use, so
// that a plan that was interrupted can go on where it stopped.
type session struct {
	model    Model
	limits   Limits
	stateDir string // every prompt and answer of the plan
	progress func(string)
	telling  sync.Mutex // one line of progress at a time

	mu      sync.Mutex
	answers map[string]string // step -> the answer that was used
	asked   map[string]bool   // the steps this run had to ask the model for
	calls   int               // model calls made in this run
	running int               // model calls under way
	seq     int
	// roles are the ids of the roles at the table, and the moderator's: a
	// step names the one asked.
	roles map[string]bool
	// outs are what the answer of a step did to the files, as the one that
	// used it said (did), for the record of model calls.
	outs map[string][]modelcalls.FileOut
}

func newSession(model Model, limits Limits, stateDir string, progress func(string)) (*session, error) {
	if progress == nil {
		progress = func(string) {}
	}
	s := &session{model: model, limits: limits, stateDir: stateDir, progress: progress,
		answers: map[string]string{}, asked: map[string]bool{}, outs: map[string][]modelcalls.FileOut{}}
	if err := os.MkdirAll(filepath.Join(stateDir, "calls"), 0o755); err != nil {
		return nil, err
	}
	// The record of the calls only grows: a run that goes on with a plan
	// numbers its calls after the ones that are there.
	if records, err := os.ReadDir(filepath.Join(stateDir, "calls")); err == nil {
		for _, record := range records {
			if number, err := strconv.Atoi(strings.SplitN(record.Name(), "-", 2)[0]); err == nil && number > s.seq {
				s.seq = number
			}
		}
	}
	data, err := os.ReadFile(s.answersFile())
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &s.answers); err != nil {
			return nil, fmt.Errorf("%s cannot be read: %w", s.answersFile(), err)
		}
	}
	return s, nil
}

func (s *session) answersFile() string {
	return filepath.Join(s.stateDir, "answers.json")
}

// remembered returns the answer a step was settled with in an earlier run.
func (s *session) remembered(step string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer, ok := s.answers[step]
	return answer, ok
}

// isRemembered reports whether an earlier run settled a step.
func (s *session) isRemembered(step string) bool {
	_, ok := s.remembered(step)
	return ok
}

// remember keeps the answer a step was settled with. Only answers that could
// be used are kept: a plan that is resumed asks again where it failed.
func (s *session) remember(step, answer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[step] = answer
	s.asked[step] = true
	return s.save()
}

// leftKey is where what an answer of a step left undone is kept, beside the
// answers: a change found in the document when the answer was given is not
// there to be found once it is made, so a plan that is resumed cannot work
// it out again.
func leftKey(step string) string { return step + " (left)" }

// keepLeft keeps what an answer of a step left undone, or forgets that it
// left anything.
func (s *session) keepLeft(step string, left []leftItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(left) == 0 {
		if _, ok := s.answers[leftKey(step)]; !ok {
			return nil
		}
		delete(s.answers, leftKey(step))
		return s.save()
	}
	data, err := json.Marshal(left)
	if err != nil {
		return err
	}
	s.answers[leftKey(step)] = string(data)
	return s.save()
}

// leftBy is what the answer an earlier run remembered for a step left
// undone; false when it left nothing.
func (s *session) leftBy(step string) ([]leftItem, bool) {
	text, ok := s.remembered(leftKey(step))
	if !ok {
		return nil, false
	}
	var left []leftItem
	if json.Unmarshal([]byte(text), &left) != nil {
		return nil, false
	}
	return left, true
}

// save writes the answers; s.mu is held.
func (s *session) save() error {
	data, err := json.MarshalIndent(s.answers, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.answersFile(), data, 0o644)
}

// wasAsked reports whether this run asked the model for a step, rather than
// taking the answer an earlier run remembered.
func (s *session) wasAsked(step string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked[step]
}

var unsafeInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// call makes one model call and records it: in the plan's own record of
// prompts and answers, and in the project's record of model calls, with the
// documents the prompt carries. It returns the call's id in that record.
func (s *session) call(ctx context.Context, step string, voice Voice, prompt string) (string, string, error) {
	s.mu.Lock()
	if s.calls >= s.limits.Calls {
		s.mu.Unlock()
		return "", "", ErrBudget
	}
	s.calls++
	s.seq++
	seq := s.seq
	s.mu.Unlock()

	name := fmt.Sprintf("%03d-%s.md", seq, unsafeInName.ReplaceAllString(step, "-"))
	file := filepath.Join(s.stateDir, "calls", name)
	callCtx, cancel := context.WithTimeout(ctx, s.timeout(step))
	defer cancel()
	// The record of model calls says what the call was for, and points to
	// the file below for what it was asked and answered.
	callCtx = modelcalls.KeptAt(modelcalls.With(callCtx, modelcalls.For{Step: step, Topic: stepTopic(step), Role: s.roleIn(step)}), file)
	callCtx = modelcalls.Reading(callCtx, documentsIn(prompt))
	callCtx, idOf := modelcalls.Noting(callCtx)
	s.mu.Lock()
	s.running++
	s.mu.Unlock()
	answer, err := s.model.Ask(callCtx, voice, prompt)
	s.mu.Lock()
	s.running--
	s.mu.Unlock()

	record := fmt.Sprintf("# %s (%s)\n\n## prompt\n\n%s\n\n## answer\n\n%s\n", step, voice, prompt, answer)
	if err != nil {
		record += "\n## error\n\n" + err.Error() + "\n"
	}
	_ = os.WriteFile(file, []byte(record), 0o644)
	if err != nil {
		return "", idOf(), fmt.Errorf("%s: %w", step, err)
	}
	return answer, idOf(), nil
}

// did keeps what the answer of a step did to the files, as the one that used
// it says, for what is written of the answer (settled).
func (s *session) did(step string, files []modelcalls.FileOut) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outs[step] = files
}

// settled writes in the record of model calls what became of the answer of
// a call: used (with what it did to the files), or not and why.
func (s *session) settled(ctx context.Context, id, step string, problem error) {
	s.mu.Lock()
	files := s.outs[step]
	delete(s.outs, step)
	s.mu.Unlock()
	o := modelcalls.Outcome{Used: problem == nil}
	if problem != nil {
		o.Why = oneLine(problem.Error())
	} else {
		o.Files = files
	}
	// The record is kept as far as it can be: a meeting does not stop
	// because a line of it could not be written.
	_ = modelcalls.Settled(ctx, id, o)
}

// timeout is how long one call of a step may take: the writing limit for a
// step that writes or reads documents, the other for the rest.
func (s *session) timeout(step string) time.Duration {
	seconds := s.limits.TimeoutSeconds
	if s.writes(step) {
		seconds = max(seconds, s.limits.WritingTimeoutSeconds)
	}
	return time.Duration(seconds) * time.Second
}

// writingWords are the words of the steps that write or read documents: a
// role's documents and game data, the rules check and recheck, the work list
// and its review, the owner's review, the sources read.
var writingWords = []string{"documents", "data", "rules", "list", "review", "sources"}

// writes says whether a step writes or reads documents, and so answers at
// length. The id of the step's topic is not one of its words: a topic called
// "data" does not make its speeches long. A role's id is: a role called
// "review" would wait longer than it needs to, which is the safe way to be
// wrong, where the owner's review must never get the short limit.
func (s *session) writes(step string) bool {
	words := strings.Fields(step)
	if len(words) > 1 && words[0] == "topic" {
		words = words[2:]
	}
	for _, word := range words {
		if slices.Contains(writingWords, word) {
			return true
		}
	}
	return false
}

// stepTopic is the topic a step is of ("topic <id> …"); "" for a step of the
// whole meeting.
func stepTopic(step string) string {
	words := strings.Fields(step)
	if len(words) > 1 && words[0] == "topic" {
		return words[1]
	}
	return ""
}

// roleIn is the role a step names: the first of its words that is the id of
// a role at the table, or the moderator.
func (s *session) roleIn(step string) string {
	for _, word := range strings.Fields(step) {
		if s.roles[word] {
			return word
		}
	}
	return ""
}

// broken marks a failure that is not the answer's fault: a file that cannot
// be written, say. The step fails with it; the role is not asked again.
type broken struct{ err error }

func (b broken) Error() string { return b.err.Error() }
func (b broken) Unwrap() error { return b.err }

// settle gets a usable answer for a step: the one remembered from an earlier
// run, or a new one from the model. use reads the answer and says whether it
// can be used; replay tells it that the answer is a remembered one, which was
// acted on when it was given. An answer that cannot be used is asked for once
// more, with what was wrong with it; a second unusable answer fails the step.
func (s *session) settle(ctx context.Context, step string, voice Voice, prompt string, use func(answer string, replay bool) error) error {
	if answer, ok := s.remembered(step); ok {
		if err := use(answer, true); err == nil {
			s.say("  %s: kept from the earlier run", step)
			return nil
		}
		// What was remembered no longer fits (the roster changed, say): ask again.
	}
	started := time.Now()
	answer, id, err := s.call(ctx, step, voice, prompt)
	if err != nil {
		return err
	}
	problem := use(answer, false)
	s.settled(ctx, id, step, problem)
	if problem != nil {
		var fatal broken
		if errors.As(problem, &fatal) {
			return fmt.Errorf("%s: %w", step, fatal.err)
		}
		s.say("  %s: the answer could not be used (%s); asking again", step, oneLine(problem.Error()))
		again := prompt + "\n\nYour previous answer could not be used: " + problem.Error() +
			"\nAnswer again, in exactly the form asked for and with nothing else."
		answer, id, err = s.call(ctx, step+" (again)", voice, again)
		if err != nil {
			return err
		}
		problem = use(answer, false)
		s.settled(ctx, id, step, problem)
		if problem != nil {
			if errors.As(problem, &fatal) {
				return fmt.Errorf("%s: %w", step, fatal.err)
			}
			return fmt.Errorf("%s: the answer could not be used: %w", step, problem)
		}
	}
	if err := s.remember(step, answer); err != nil {
		return err
	}
	s.say("  %s (%s)", step, time.Since(started).Round(time.Second))
	return nil
}

// settleJSON settles a step whose answer is one JSON object.
func settleJSON[T any](ctx context.Context, s *session, step string, voice Voice, prompt string, check func(*T) error) (*T, error) {
	var result *T
	err := s.settle(ctx, step, voice, prompt, func(answer string, _ bool) error {
		value := new(T)
		if err := decodeJSON(answer, value); err != nil {
			return err
		}
		if check != nil {
			if err := check(value); err != nil {
				return err
			}
		}
		result = value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// each runs n pieces of work, a few at a time, and returns the first error in
// the order of the pieces. Every piece runs even when one fails, so that what
// can be settled is settled and remembered.
func (s *session) each(n int, work func(i int) error) error {
	parallel := s.limits.Parallel
	if parallel < 1 {
		parallel = 1
	}
	errs := make([]error, n)
	gate := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		gate <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-gate }()
			errs[i] = work(i)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// isLive reports whether the meeting is past what an earlier run did: the
// step that follows (next) is not remembered, or, when it is not known, this
// run has asked the model already.
func (s *session) isLive(next string) bool {
	if next != "" {
		return !s.isRemembered(next)
	}
	return s.callsMade() > 0
}

// underWay is how many model calls are under way.
func (s *session) underWay() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *session) callsMade() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// say tells the progress of the meeting. Roles are asked several at a time;
// whoever listens is told one line at a time.
func (s *session) say(format string, args ...any) {
	s.telling.Lock()
	defer s.telling.Unlock()
	s.progress(strings.TrimRight(fmt.Sprintf(format, args...), "\n"))
}
