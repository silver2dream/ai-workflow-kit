package council

import (
	"context"
	"testing"
	"time"
)

// deadlineModel answers every question, and keeps how long each call was
// given.
type deadlineModel struct{ given map[string]time.Duration }

func (m *deadlineModel) Ask(ctx context.Context, _ Voice, prompt string) (string, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		m.given[prompt] = 0
		return "ok", nil
	}
	m.given[prompt] = time.Until(deadline).Round(time.Minute)
	return "ok", nil
}

// A step that writes or rereads documents is given the writing limit; a
// speech, a dispute or a decision the other. The id of a topic that happens
// to be one of those words does not make a speech long.
func TestSessionCall_WritingStepsGetTheLongerLimit(t *testing.T) {
	model := &deadlineModel{given: map[string]time.Duration{}}
	s, err := newSession(model, Limits{Calls: 100, TimeoutSeconds: 600, WritingTimeoutSeconds: 1800}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.roles = map[string]bool{"moderator": true, "skeptic": true}
	steps := map[string]time.Duration{
		"topic scope documents skeptic":                  30 * time.Minute,
		"topic scope documents revised skeptic":          30 * time.Minute,
		"topic scope rules check skeptic":                30 * time.Minute,
		"topic scope rules recheck skeptic":              30 * time.Minute,
		"topic scope game data revised skeptic":          30 * time.Minute,
		"work list planner":                              30 * time.Minute,
		"work list review skeptic":                       30 * time.Minute,
		"work list after the owner W1 W2 planner":        30 * time.Minute,
		"owner W3 W4 W5 review":                          30 * time.Minute,
		"owner W3 review documents skeptic":              30 * time.Minute,
		"sources read":                                   30 * time.Minute,
		"moderator sets the agenda":                      10 * time.Minute,
		"topic scope skeptic proposes":                   10 * time.Minute,
		"topic scope skeptic speaks":                     10 * time.Minute,
		"topic scope dispute 1 round 2":                  10 * time.Minute,
		"topic scope moderator sums up":                  10 * time.Minute,
		"topic scope decision":                           10 * time.Minute,
		"topic data skeptic speaks":                      10 * time.Minute,
		"topic sources-and-licences moderator sums up":   10 * time.Minute,
		"topic scope moderator picks the disputes":       10 * time.Minute,
		"topic scope documents skeptic (again)":          30 * time.Minute,
		"topic scope skeptic speaks (again)":             10 * time.Minute,
		"the owner answers":                              10 * time.Minute,
		"topic list-of-courts skeptic proposes":          10 * time.Minute,
		"topic review-flow documents skeptic":            30 * time.Minute,
		"topic review-flow moderator picks the disputes": 10 * time.Minute,
	}
	for step := range steps {
		if _, _, err := s.call(context.Background(), step, Voice{}, step); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	for step, want := range steps {
		if got := model.given[step]; got != want {
			t.Errorf("%q was given %v, want %v", step, got, want)
		}
	}
}

// A roster that names no writing limit gets the default; one whose limit of
// a call is longer than that gets its own for writing too, since a writing
// step is never given less than a speech.
func TestParseRoster_WritingLimit(t *testing.T) {
	const roles = `
roles:
  - id: a
    decides: true
    stance: stands for a
  - id: b
    plans: true
    stance: stands for b
`
	for _, c := range []struct {
		limits        string
		call, writing int
	}{
		{"", 600, 1800},
		{"limits:\n  timeout_seconds: 300\n", 300, 1800},
		{"limits:\n  timeout_seconds: 2400\n", 2400, 2400},
		{"limits:\n  writing_timeout_seconds: 3600\n", 600, 3600},
		{"limits:\n  timeout_seconds: 900\n  writing_timeout_seconds: 300\n", 900, 900},
	} {
		roster, err := ParseRoster([]byte(c.limits + roles))
		if err != nil {
			t.Fatalf("%q: %v", c.limits, err)
		}
		if roster.Limits.TimeoutSeconds != c.call || roster.Limits.WritingTimeoutSeconds != c.writing {
			t.Errorf("%q: limits %d and %d, want %d and %d", c.limits, roster.Limits.TimeoutSeconds, roster.Limits.WritingTimeoutSeconds, c.call, c.writing)
		}
	}
}
