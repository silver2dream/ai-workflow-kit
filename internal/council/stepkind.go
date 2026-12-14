package council

import (
	"regexp"
	"strings"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// The kinds of a meeting's steps, as the record of model calls adds them up
// and finds what could be done better (StepOf).
const (
	KindAgenda          = "agenda"
	KindSources         = "sources"
	KindProposal        = "proposal"
	KindSpeech          = "speech"
	KindDisputes        = "disputes"
	KindDispute         = "dispute"
	KindSummary         = "summary"
	KindDecision        = "decision"
	KindDocuments       = "documents"
	KindRevision        = "revision"
	KindRules           = "rules"
	KindData            = "data"
	KindReview          = "review"
	KindReread          = "reread"
	KindRereadRevision  = "reread revision"
	KindWorkList        = "work list"
	KindWorkListReview  = "work list review"
	KindWorkListRevised = "work list revision"
	KindOther           = "other"
)

// The suffixes of a step asked again for an answer that could not be used,
// and of a step asked for what an answer left undone.
const (
	againSuffix = " (again)"
)

var (
	ownerWords = `owner (?:W\d+(?:,? ?W\d+)*) `
	stepKinds  = []struct {
		pattern *regexp.Regexp
		kind    string
	}{
		{regexp.MustCompile(`^moderator sets the agenda$`), KindAgenda},
		{regexp.MustCompile(`^sources read( after the owner .*)?$`), KindSources},
		{regexp.MustCompile(`^topic \S+ \S+ proposes$`), KindProposal},
		{regexp.MustCompile(`^topic \S+ \S+ speaks$`), KindSpeech},
		{regexp.MustCompile(`^topic \S+ moderator picks the disputes$`), KindDisputes},
		{regexp.MustCompile(`^topic \S+ dispute \d+ round \d+$`), KindDispute},
		{regexp.MustCompile(`^topic \S+ moderator sums up$`), KindSummary},
		{regexp.MustCompile(`^topic \S+ decision$`), KindDecision},
		{regexp.MustCompile(`^topic \S+ documents revised \S+$`), KindRevision},
		{regexp.MustCompile(`^topic \S+ documents \S+$`), KindDocuments},
		{regexp.MustCompile(`^topic \S+ rules (?:re)?check \S+$`), KindRules},
		{regexp.MustCompile(`^topic \S+ game data revised \S+$`), KindData},
		{regexp.MustCompile(`^` + ownerWords + `review$`), KindReview},
		{regexp.MustCompile(`^` + ownerWords + `documents revised \S+$`), KindRereadRevision},
		{regexp.MustCompile(`^` + ownerWords + `documents \S+$`), KindReread},
		{regexp.MustCompile(`^` + ownerWords + `rules (?:re)?check \S+$`), KindRules},
		{regexp.MustCompile(`^work list review \S+$`), KindWorkListReview},
		{regexp.MustCompile(`^work list revised \S+$`), KindWorkListRevised},
		{regexp.MustCompile(`^work list (?:after the owner (?:W\d+(?:,? ?W\d+)*) )?\S+$`), KindWorkList},
	}
)

// StepOf reads a meeting's step from its name: its kind, and whether it was
// asked again for an answer that could not be used, or for what an answer
// left undone. A step it does not know is of KindOther.
func StepOf(step string) modelcalls.Step {
	var s modelcalls.Step
	step = strings.TrimSpace(step)
	if base, ok := strings.CutSuffix(step, againSuffix); ok {
		s.Again, step = true, base
	}
	if base, ok := strings.CutSuffix(step, restSuffix); ok {
		s.Rest, step = true, base
	}
	for _, k := range stepKinds {
		if k.pattern.MatchString(step) {
			s.Kind = k.kind
			return s
		}
	}
	s.Kind = KindOther
	return s
}

// CallStep is what a call's step is, for the record of model calls: a
// meeting's by its kind, any other by the role that was asked, or the part of
// awkit that asked when no role was.
func CallStep(r modelcalls.Record) modelcalls.Step {
	if r.For.Source == modelcalls.SourceCouncil {
		return StepOf(r.For.Step)
	}
	if r.For.Role != "" {
		return modelcalls.Step{Kind: r.For.Role}
	}
	return modelcalls.Step{Kind: r.For.Source}
}
