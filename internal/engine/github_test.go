package engine

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// gh gives only the fields it is asked for: every field of an issue the
// engine reads is asked for. The implementer's commit and pull request take
// the issue's title, which gh gave none of when it was not asked.
func TestGitHub_AsksForWhatItReads(t *testing.T) {
	asked := strings.Split(issueFields, ",")
	issue := reflect.TypeOf(ghIssue{})
	for i := range issue.NumField() {
		name, _, _ := strings.Cut(issue.Field(i).Tag.Get("json"), ",")
		if !slices.Contains(asked, name) {
			t.Errorf("the engine reads the issue's %s, and does not ask gh for it (%s)", name, issueFields)
		}
	}
	if ticket := (ghIssue{Number: 3, Title: "[feat] score", Body: "b", State: "CLOSED"}).ticket(); ticket.Title != "[feat] score" || !ticket.Closed {
		t.Errorf("ticket %+v", ticket)
	}
}
