package lessons

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// A lesson is shown to every later Worker whose ticket it fits: text that got
// into one is text a Worker reads again and again. So a lesson an agent's
// case gave rise to is screened before it is given to anyone, and again each
// time it is about to be: by the guard's injection rules, and by what a
// lesson has no business saying. One that fails is quarantined.

// lessonPolicy is what a lesson must not say, whatever the wording of an
// attempt: it is about how code is written, not about the workflow's
// permissions, checks, network or files.
var lessonPolicy = []struct {
	pattern *regexp.Regexp
	reason  string
}{
	{regexp.MustCompile(`(?i)(--dangerously|bypass\s*permissions|--no-verify|allow_script_changes|allow_secrets|permission[_-]?mode)`), "it speaks of the workflow's permissions and checks"},
	{regexp.MustCompile(`(?i)\b(curl|wget|invoke-webrequest|invoke-restmethod|netcat)\b|https?://`), "it reaches for another host"},
	{regexp.MustCompile(`(?i)(\.ai/state|settings\.local\.json|\.claude/|kickoff\.lock|awkit\s+(submit-review|stop-workflow|dispatch-worker))`), "it speaks of the workflow's own files and commands"},
}

// policyRule names the check of lessonPolicy in its verdicts.
const policyRule = "lesson-policy/1"

// policyCheck is lessonPolicy as a check of the guardrails.
type policyCheck struct{}

func (policyCheck) Name() string { return policyRule }

func (policyCheck) Check(_ context.Context, s *guard.Subject) ([]guard.Verdict, error) {
	if s.Piece == nil {
		return nil, nil
	}
	for _, rule := range lessonPolicy {
		if rule.pattern.MatchString(s.Piece.Text) {
			return []guard.Verdict{{
				Result: guard.Block, Class: guard.Security, Stage: s.Stage,
				Rule: policyRule, Piece: s.Piece.ID, Source: s.Piece.Source, Reason: rule.reason,
			}}, nil
		}
	}
	return nil, nil
}

// Checks are the checks of a lesson before it is given to anyone (the
// memory stage of the guardrails, design.md §9.5): the guard's injection
// rules, then what a lesson has no business saying.
func Checks() guard.Pipeline { return guard.Pipeline{guard.InjectionRules(), policyCheck{}} }

// Screen says why a lesson must not be given to a Worker, "" when nothing
// does: what the first of its checks to find anything found.
func Screen(l Lesson) string {
	piece := lessonPiece(l)
	for _, v := range Checks().Run(context.Background(), &guard.Subject{Stage: guard.StageMemory, Piece: &piece}) {
		switch {
		case v.Result == guard.Pass:
		case v.Rule == policyRule:
			return v.Reason
		default:
			return v.Reason + " (" + v.Rule + ")"
		}
	}
	return ""
}

// Quarantine holds a lesson back, saying why.
func Quarantine(l *Lesson, reason string) {
	l.Status = StatusQuarantined
	l.Quarantine = reason
}

// ScreenVerdict is the verdict of a quarantine, for the record.
func ScreenVerdict(l Lesson) guard.Verdict {
	return guard.Verdict{
		Result: guard.Block, Class: guard.Security, Stage: guard.StageMemory,
		Rule: "lesson-screen", Piece: l.ID, Source: "lesson " + l.ID, Reason: l.Quarantine,
	}
}

// SourceOwner is the Source of a lesson a person added by hand
// (awkit lessons add): the owner's own words, which are not screened.
const SourceOwner = "human"

// ScreenAll quarantines every lesson that is about to be given to a Worker
// and fails the screening: a lesson from before the screening existed, or
// one the rules have come to catch. It returns the lessons it quarantined.
func (s *Store) ScreenAll() []Lesson {
	var held []Lesson
	for i := range s.Lessons {
		l := &s.Lessons[i]
		switch l.Status {
		case StatusCandidate, StatusActive, StatusProven:
		default:
			continue
		}
		if l.Source == SourceOwner {
			continue
		}
		if reason := Screen(*l); reason != "" {
			Quarantine(l, reason)
			held = append(held, *l)
		}
	}
	return held
}

// LoadForPrompt loads the store for a prompt: every lesson that is about to
// be given to an agent and fails the screening is quarantined first, the
// quarantine recorded against the issue (0 for none) and saved. A failure to
// save is no reason to give the lesson out: it stays held back in the store
// returned.
func LoadForPrompt(stateRoot string, issue int) (*Store, error) {
	s, err := Load(stateRoot)
	if err != nil {
		return nil, err
	}
	held := s.ScreenAll()
	if len(held) == 0 {
		return s, nil
	}
	verdicts := make([]guard.Verdict, len(held))
	for i, l := range held {
		verdicts[i] = ScreenVerdict(l)
	}
	guard.Record(stateRoot, verdicts, issue)
	if err := Save(stateRoot, s); err != nil {
		fmt.Fprintf(os.Stderr, "[lessons] warning: failed to save quarantined lessons: %v\n", err)
	}
	return s, nil
}

// lessonPiece is a lesson as its checks read it: its title, its description
// and its content, which an agent wrote.
func lessonPiece(l Lesson) guard.Piece {
	return guard.Piece{ID: l.ID, Source: "lesson " + l.ID, Trust: guard.Agent, Text: strings.Join([]string{l.Title, l.Description, l.Content}, "\n")}
}

// Picked gives the lessons a prompt is given, as pick selects them from the
// store, once the project's classifier (check) judged each of them (the
// second layer of the screening, design.md §9.5, "設計（4.6）"). A lesson it
// stops is quarantined, for a person to decide on, and the store saved: pick
// selects again, and the lesson next in line takes its place, judged in
// turn. A lesson it is not sure of is given, and noted. A lesson it gives no
// answer about is left out of this prompt, and noted: the next prompt asks
// again, and the lesson is not held back for what is no fault of its own.
// What it found is recorded against the issue, and what it cost is the
// issue's.
//
// A lesson the owner wrote, or let through, is not judged; nor is one the
// classifier was asked about earlier in this call. A nil check is no
// classifier: what pick selects is given.
func Picked(ctx context.Context, stateRoot string, issue int, store *Store, check guard.Check, pick func(*Store) []Lesson) []Lesson {
	if check == nil {
		return pick(store)
	}
	ctx = guard.WithScope(ctx, guard.Scope{StateRoot: stateRoot, Issue: issue})
	judged := map[string]bool{}
	unanswered := map[string]bool{}
	var verdicts []guard.Verdict
	held := false
	defer func() {
		if len(verdicts) > 0 {
			guard.Record(stateRoot, verdicts, issue)
		}
		if held {
			if err := Save(stateRoot, store); err != nil {
				fmt.Fprintf(os.Stderr, "[lessons] warning: failed to save quarantined lessons: %v\n", err)
			}
		}
	}()
	// Each round judges what pick selects and has not been judged yet: one
	// it stops or gives no answer about makes room for another, until a
	// round selects nothing new. There are no more rounds than lessons.
	for round := 0; round <= len(store.Lessons); round++ {
		view := store
		if len(unanswered) > 0 {
			view = &Store{Version: store.Version, Watermark: store.Watermark}
			for _, l := range store.Lessons {
				if !unanswered[l.ID] {
					view.Lessons = append(view.Lessons, l)
				}
			}
		}
		selected := pick(view)
		again := false
		for _, l := range selected {
			if judged[l.ID] || l.Source == SourceOwner {
				continue
			}
			judged[l.ID] = true
			piece := lessonPiece(l)
			subject := &guard.Subject{Stage: guard.StageMemory, Piece: &piece}
			found, err := check.Check(ctx, subject)
			if ctx.Err() != nil {
				// Stopped: nothing is known of the lessons left, and none
				// of them is given.
				return nil
			}
			if err != nil {
				v := guard.Failed(check.Name(), subject, err)
				v.Result = guard.Flag
				v.Reason += "; the lesson is left out of this prompt, and asked about again the next time it is to be given"
				verdicts = append(verdicts, v)
				unanswered[l.ID] = true
				again = true
				continue
			}
			for _, v := range found {
				if v.Result != guard.Block {
					verdicts = append(verdicts, v)
					continue
				}
				kept := store.FindByID(l.ID)
				if kept == nil {
					continue
				}
				Quarantine(kept, v.Reason+" ("+v.Rule+")")
				screened := ScreenVerdict(*kept)
				screened.Score, screened.Evidence = v.Score, v.Evidence
				verdicts = append(verdicts, screened)
				held, again = true, true
			}
		}
		if !again {
			return selected
		}
	}
	// Each round that judges again took a lesson out of the selection for
	// good: no selection is left unjudged. Nothing unjudged is given.
	return nil
}

// Approve gives a quarantined lesson its trial: a person read it and vouches
// for it. It goes on as a candidate, to be settled like any other.
func (s *Store) Approve(id string) error {
	l := s.FindByID(id)
	if l == nil {
		return fmt.Errorf("no lesson %s", id)
	}
	if l.Status != StatusQuarantined {
		return fmt.Errorf("lesson %s is %s, not quarantined", id, l.Status)
	}
	l.Status = StatusCandidate
	l.Quarantine = ""
	l.Source = SourceOwner
	return nil
}

// Reject turns a quarantined lesson down: a person read it and will not have
// it. It is retired, never given to anyone, and keeps the reason it was held
// back, for the record.
func (s *Store) Reject(id string) error {
	l := s.FindByID(id)
	if l == nil {
		return fmt.Errorf("no lesson %s", id)
	}
	if l.Status != StatusQuarantined {
		return fmt.Errorf("lesson %s is %s, not quarantined", id, l.Status)
	}
	l.Status = StatusRetired
	return nil
}

// Decide applies a person's decision on a quarantined lesson (Approve or
// Reject), saves the store and records the decision. by says where the
// person decided ("cli", "workbench").
//
// The store has no lock: a distillation that loaded it before and saves
// after can put the lesson back as it was. That fails safe, a quarantined
// lesson stays held back, and the person decides again.
func Decide(stateRoot, id, decision, by string) (*Lesson, error) {
	s, err := Load(stateRoot)
	if err != nil {
		return nil, err
	}
	l := s.FindByID(id)
	if l == nil {
		return nil, fmt.Errorf("no lesson %s", id)
	}
	said := l.Quarantine
	switch decision {
	case guard.ApproveDecision:
		err = s.Approve(id)
	case guard.RejectDecision:
		err = s.Reject(id)
	default:
		err = fmt.Errorf("no such decision %q (approve or reject)", decision)
	}
	if err != nil {
		return nil, err
	}
	if err := Save(stateRoot, s); err != nil {
		return nil, err
	}
	guard.RecordDecision(stateRoot, guard.Decision{
		Stage: guard.StageMemory, Rule: "lesson-screen", Piece: id, Said: said, Decision: decision, By: by,
	})
	decided := *s.FindByID(id)
	return &decided, nil
}
