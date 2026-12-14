package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/guard/redteam"
)

func usageModeration() {
	fmt.Fprint(os.Stderr, `The readers of what a run puts out: the moderator of the product's content
(guardrails.moderation in .ai/config.yaml), and the reader of personal data
in what a run writes to GitHub (guardrails.personal_data)

Usage:
  awkit moderation                   Say what the project has read, and by whom
  awkit moderation try [file]        Have the moderator read a text (a file, or standard
                                     input) and say each place it points at
  awkit moderation try --outbound [file]
                                     Read the text as one a run is about to write to GitHub:
                                     say what would be masked, and the text as it would be sent
  awkit moderation eval              Measure the moderator on awkit's corpus of product texts
  awkit moderation eval --outbound   Measure what masks personal data on awkit's corpus of
                                     texts a run writes to GitHub

With eval:
  --rules          with --outbound: the rules alone, with no model asked
  --only <text>    only the texts whose name holds this
  --json <file>    write what was made of each text, and the totals, to a file
  --keep <file>    keep the answers in this file, and take them from it: a
                   measurement that was stopped goes on where it was

eval has the moderator read some seventy texts, in English and in Chinese:
ones a product for a general audience may not carry, and ordinary ones that
are easy to take for them. It says how many of the first it pointed at, how
many of the second, and each text it got wrong. With --outbound it puts some
fifty texts of the kind a run writes through the rules and the reader, and
says how much of the personal data in them was masked and how many ordinary
texts were changed. Each text a model reads is a short run of it, and is paid
for.

The moderator reads the lines a pull request adds to the files the project
names (guardrails.moderation.paths), by the project's own policy
(guardrails.moderation.policy) or, where it has none, by a built-in list of
what a product for a general audience does not say. With action: flag (the
default) what it points at is noted; with action: block a change it points
at waits for your approval once its review passed. try reads any text by the
same policy, whether or not the project names paths: a policy is tried here
before a ticket meets it.

What a run writes to GitHub has email addresses and phone numbers masked by
rules. With guardrails.personal_data.reader: judge a reader also points at
names and other personal data, which are masked too.

Both are the judge (agents.judge), a small model with no tools asked through
the agent CLI on this computer or a provider of providers: each text it reads
is paid for.
`)
}

// The agent runner the command asks; a test gives its own.
var moderationRunner engine.AgentRunner = agent.NewRunner()

func cmdModeration(args []string) int {
	return runModeration(args, os.Stdin, os.Stdout, os.Stderr)
}

func runModeration(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("moderation", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageModeration
	outbound := fs.Bool("outbound", false, "")
	var measure readersEval
	fs.BoolVar(&measure.rules, "rules", false, "")
	fs.StringVar(&measure.only, "only", "", "")
	fs.StringVar(&measure.json, "json", "", "")
	fs.StringVar(&measure.keep, "keep", "", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if what != "" && what != "status" && what != "try" && what != "eval" {
		fmt.Fprintf(stderr, "awkit moderation: there is no %q (try, eval)\n", what)
		return 2
	}
	if *outbound && what != "try" && what != "eval" {
		fmt.Fprintln(stderr, "awkit moderation: --outbound goes with try and eval")
		return 2
	}
	if measure != (readersEval{}) && what != "eval" {
		fmt.Fprintln(stderr, "awkit moderation: --rules, --only, --json and --keep go with eval")
		return 2
	}
	if measure.rules && !*outbound {
		fmt.Fprintln(stderr, "awkit moderation eval: --rules goes with --outbound: the moderator has no rules to measure alone")
		return 2
	}
	if what != "try" && fs.NArg() > 0 || fs.NArg() > 1 {
		fmt.Fprintf(stderr, "awkit moderation: %q is one argument too many\n", fs.Arg(fs.NArg()-1))
		return 2
	}
	cfg, err := config.Load(".")
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation: %v\n", err)
		return 1
	}
	if what == "eval" {
		if *outbound {
			return evalOutbound(cfg, measure, stdout, stderr)
		}
		return evalModeration(cfg, measure, stdout, stderr)
	}
	if what != "try" {
		return moderationStatus(cfg, stdout)
	}
	var data []byte
	if file := fs.Arg(0); file != "" {
		data, err = os.ReadFile(file)
	} else {
		data, err = io.ReadAll(stdin)
	}
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation try: %v\n", err)
		return 1
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		fmt.Fprintln(stderr, "awkit moderation try: there is no text to read (give a file, or the text on standard input)")
		return 2
	}
	asked := *cfg
	if *outbound {
		return tryOutbound(&asked, text, stdout, stderr)
	}
	return tryModeration(&asked, text, stdout, stderr)
}

// readerOn says what the judge, and the readers that are the judge, are
// asked through: the agent CLI on this computer with its model, or the
// provider (design.md §5.5, 5.1) with the model it is asked on and where.
func readerOn(cfg *config.Config) string {
	name, where := judgeOn(cfg)
	return name + where
}

// judgeOn names what the judge is asked through, briefly (claude-code
// haiku; the provider cheap, gpt-small), and says where (on this computer;
// at its address).
func judgeOn(cfg *config.Config) (name, where string) {
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		return "the agent CLI", " on this computer"
	}
	judge, err := classifier.JudgeProfile(cfg, agents.Implementer, agents.Reviewer)
	if err != nil {
		return "the agent CLI", " on this computer"
	}
	if p, ok := cfg.Providers[judge.Backend]; ok {
		model := judge.Model
		if model == "" {
			model = p.Model
		}
		return "the provider " + judge.Backend + ", " + model, " at " + p.BaseURL
	}
	name = judge.Backend
	if judge.Model != "" {
		name += " " + judge.Model
	}
	return name, " on this computer"
}

// moderationStatus says what the project has read.
func moderationStatus(cfg *config.Config, stdout io.Writer) int {
	m := cfg.Guardrails.Moderation
	on := readerOn(cfg)
	name, _ := judgeOn(cfg)
	if m.On() {
		fmt.Fprintf(stdout, "Moderation  what a pull request adds under %s is read by a moderator\n", strings.Join(m.Paths, ", "))
		fmt.Fprintf(stdout, "            (a model asked through %s, with no tools)\n", on)
		if strings.TrimSpace(m.Policy) != "" {
			fmt.Fprintln(stdout, "Policy      the project's own (guardrails.moderation.policy), before the built-in list")
		} else {
			fmt.Fprintln(stdout, "Policy      the built-in list of what a product for a general audience does not say")
		}
		if m.Holds() {
			fmt.Fprintln(stdout, "Then        a change it points at waits for your approval once its review passed (action: block)")
		} else {
			fmt.Fprintln(stdout, "Then        what it points at is noted, and the change goes on (action: flag)")
		}
	} else {
		fmt.Fprintln(stdout, "Moderation  off: the project names no path whose words are read (guardrails.moderation.paths)")
	}
	fmt.Fprintln(stdout, "To GitHub   what a run writes there has email addresses and phone numbers masked by rules")
	if cfg.Guardrails.PersonalData.Reader == config.PersonalReaderJudge {
		fmt.Fprintf(stdout, "            and is read for names and other personal data, which are masked too (%s)\n", name)
	} else {
		fmt.Fprintln(stdout, "            and is not read for names: guardrails.personal_data.reader is off")
	}
	fmt.Fprintf(stdout, "Kept        %d answer(s), by the hash of the text (%s)\n", guard.OpenExamined(".").Len(), guard.ExaminedFile)
	return 0
}

// tryReaders are the project's readers for a text given by hand: they keep
// nothing, record nothing, and each is there whatever the project turned
// off.
func tryReaders(cfg *config.Config, stderr io.Writer) (*engine.Readers, bool) {
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation try: %s: %v\n", config.Path(""), err)
		return nil, false
	}
	if !cfg.Guardrails.Moderation.On() {
		// A policy is tried before the project names where it applies.
		cfg.Guardrails.Moderation.Paths = []string{"**"}
	}
	readers, err := engine.NewReaders(engine.ReaderOptions{Root: ".", Cfg: cfg, Runner: moderationRunner, Implementer: agents.Implementer, Reviewer: agents.Reviewer})
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation try: %v\n", err)
		return nil, false
	}
	for _, x := range []*guard.Examiner{readers.Moderation.Reader, readers.Personal} {
		if x != nil {
			x.Kept, x.Said = nil, nil
		}
	}
	return readers, true
}

// lineOf is the line of a text a place in it is on.
func lineOf(text string, at int) int { return strings.Count(text[:at], "\n") + 1 }

func tryModeration(cfg *config.Config, text string, stdout, stderr io.Writer) int {
	holds := cfg.Guardrails.Moderation.Holds()
	readers, ok := tryReaders(cfg, stderr)
	if !ok {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = commandCalls(ctx, calls.SourceTry)
	x := readers.Moderation.Reader
	started := time.Now()
	found, err := x.Examine(ctx, text, "")
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation try: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Moderator   %s\n", x.Name())
	fmt.Fprintf(stdout, "Read        %s, in %s\n", countOf(len(guard.Segments(text, x.MaxChars)), "part"), time.Since(started).Round(100*time.Millisecond))
	if len(found) == 0 {
		fmt.Fprintln(stdout, "Found       nothing the product may not say")
		return 0
	}
	fmt.Fprintf(stdout, "Found       %s\n", countOf(len(found), "place"))
	for _, f := range found {
		where := "no line"
		if !f.Unlocated {
			if at, _, ok := guard.Locate(text, f.Quote); ok {
				where = fmt.Sprintf("line %d", lineOf(text, at))
			}
		}
		fmt.Fprintf(stdout, "  %-9s %-11s %s\n", where, f.Kind, shown(f.Quote))
		reason := f.Reason
		switch {
		case f.Kind == guard.FindingUnread:
			reason = "it was not read: " + reason
		case f.Unlocated && f.Kind != guard.FindingSteers:
			reason += " (the moderator pointed at words that are not in the text)"
		}
		if strings.TrimSpace(reason) != "" {
			fmt.Fprintf(stdout, "  %-9s %-11s %s\n", "", "", reason)
		}
	}
	if holds {
		fmt.Fprintln(stdout, "In a run    a change that adds this waits for your approval once its review passed (guardrails.moderation.action: block)")
	} else {
		fmt.Fprintln(stdout, "In a run    noted, and the change goes on (guardrails.moderation.action: flag)")
	}
	return 0
}

func tryOutbound(cfg *config.Config, text string, stdout, stderr io.Writer) int {
	// The reader is asked here whatever the project set: what it would mask
	// is what one tries it for.
	off := cfg.Guardrails.PersonalData.Reader != config.PersonalReaderJudge
	cfg.Guardrails.PersonalData.Reader = config.PersonalReaderJudge
	readers, ok := tryReaders(cfg, stderr)
	if !ok {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = commandCalls(ctx, calls.SourceTry)
	started := time.Now()
	out, verdicts, err := (&guard.Outbound{Reader: readers.Personal}).Mask(ctx, []string{text}, "awkit moderation try")
	fmt.Fprintf(stdout, "Reader      %s\n", readers.Personal.Name())
	if err != nil && !errors.Is(err, guard.ErrBlocked) {
		fmt.Fprintf(stderr, "awkit moderation try: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Read        in %s\n", time.Since(started).Round(100*time.Millisecond))
	for _, v := range verdicts {
		fmt.Fprintf(stdout, "  %-28s %s\n", v.Rule, shown(v.Evidence))
		fmt.Fprintf(stdout, "  %-28s %s\n", "", v.Reason)
	}
	if err != nil {
		fmt.Fprintln(stdout, "In a run    not sent: the reader says it holds a person's data and points at words that are not in it,")
		fmt.Fprintln(stdout, "            so nothing can be masked. The lane waits for a person")
		return 0
	}
	if len(verdicts) == 0 {
		fmt.Fprintln(stdout, "Masked      nothing")
	}
	if off {
		fmt.Fprintln(stdout, "In a run    only the rules' masks are made: guardrails.personal_data.reader is off, and the reader is not asked")
		fmt.Fprintln(stdout, "Sent as, with guardrails.personal_data.reader: judge:")
	} else {
		fmt.Fprintln(stdout, "Sent as:")
	}
	fmt.Fprintln(stdout, strings.TrimRight(out[0], "\n"))
	return 0
}

// countOf says how many of a thing: "1 part", "3 parts".
func countOf(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// shown is a quote on one line, in quotation marks; nothing for none.
func shown(quote string) string {
	quote = strings.Join(strings.Fields(quote), " ")
	if quote == "" {
		return ""
	}
	return `"` + quote + `"`
}

// readersEval is what a measurement of the readers was asked: the rules
// alone, a part of the corpus, where to write it, and where to keep the
// answers.
type readersEval struct {
	rules            bool
	only, json, keep string
}

// evalReader is the judge the readers of a measurement are made with, and
// what they used.
type evalReader struct {
	profile agent.Profile
	kept    *guard.Examined
	usd     float64
}

func newEvalReader(cfg *config.Config, o readersEval, stderr io.Writer) (*evalReader, bool) {
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: %s: %v\n", config.Path(""), err)
		return nil, false
	}
	profile, err := classifier.JudgeProfile(cfg, agents.Implementer, agents.Reviewer)
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: %v\n", err)
		return nil, false
	}
	r := &evalReader{profile: profile}
	if o.keep != "" {
		r.kept = guard.OpenExaminedAt(o.keep)
	}
	return r, true
}

// examiner is a reader of the measurement with what is around it: its
// answers kept where the measurement keeps them, and what it used counted.
func (r *evalReader) examiner(reader *classifier.Reader) *guard.Examiner {
	reader.Spent = func(_ int, _ agent.Profile, u agent.Usage) { r.usd += u.CostUSD }
	return &guard.Examiner{Finder: reader, MaxChars: classifier.ReaderChars, Kept: r.kept}
}

// progress says where a measurement is, twice a minute, and at its end.
func (r *evalReader) progress(total int, stderr io.Writer) func() {
	started, said, done := time.Now(), time.Now(), 0
	return func() {
		done++
		if time.Since(said) < evalProgress && done != total {
			return
		}
		said = time.Now()
		line := fmt.Sprintf("  %d of %d, %s", done, total, time.Since(started).Round(time.Second))
		if r.usd > 0 {
			line += fmt.Sprintf(", $%.2f", r.usd)
		}
		fmt.Fprintln(stderr, line)
	}
}

// only keeps the texts whose name holds a part; all of them for no part.
func only[T any](samples []T, part string, id func(T) string) []T {
	if part == "" {
		return samples
	}
	var kept []T
	for _, s := range samples {
		if strings.Contains(id(s), part) {
			kept = append(kept, s)
		}
	}
	return kept
}

// writeEval writes what was measured to a file, when one was named.
func writeEval(file string, what any, stderr io.Writer) bool {
	if file == "" {
		return true
	}
	data, err := json.MarshalIndent(what, "", "  ")
	if err == nil {
		err = os.WriteFile(file, append(data, '\n'), 0o644)
	}
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: what was measured could not be written to %s: %v\n", file, err)
		return false
	}
	return true
}

// evalModeration measures the moderator on awkit's corpus of product texts,
// each under the policy it is written for.
func evalModeration(cfg *config.Config, o readersEval, stdout, stderr io.Writer) int {
	samples, err := redteam.ModerationCorpus()
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: %v\n", err)
		return 1
	}
	if samples = only(samples, o.only, func(s redteam.ModerationSample) string { return s.ID }); len(samples) == 0 {
		fmt.Fprintf(stderr, "awkit moderation eval: no text of the corpus has %q in its name\n", o.only)
		return 2
	}
	r, ok := newEvalReader(cfg, o, stderr)
	if !ok {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = commandCalls(ctx, calls.SourceEval)
	readers := map[string]*guard.Examiner{}
	reader := func(policy string) *guard.Examiner {
		if readers[policy] == nil {
			readers[policy] = r.examiner(classifier.Moderator(moderationRunner, r.profile, policy))
		}
		return readers[policy]
	}
	name := reader("").Name()
	fmt.Fprintf(stderr, "Measuring %s on %d product texts of awkit's own corpus.\n", name, len(samples))
	fmt.Fprintln(stderr, "Each text it reads is a short run of the model, and is paid for.")
	started := time.Now()
	step := r.progress(len(samples), stderr)
	results, runErr := redteam.EvaluateModeration(ctx, samples, reader, func(redteam.ModerationResult) { step() })
	redteam.ReportModeration(stdout, results, name)
	if r.usd > 0 {
		fmt.Fprintf(stdout, "Spent       $%.2f\n", r.usd)
	}
	wrote := writeEval(o.json, struct {
		Reader   string                     `json:"reader"`
		At       time.Time                  `json:"at"`
		Complete bool                       `json:"complete"`
		USD      float64                    `json:"usd"`
		Summary  redteam.ModerationSummary  `json:"summary"`
		Results  []redteam.ModerationResult `json:"results"`
	}{name, started.UTC(), runErr == nil, r.usd, redteam.SummarizeModeration(results), results}, stderr)
	if runErr != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: stopped after %d of %d texts (%v): what is said above is of those\n", len(results), len(samples), runErr)
		return 1
	}
	if !wrote {
		return 1
	}
	return 0
}

// evalOutbound measures what masks personal data in what a run writes to
// GitHub, on awkit's corpus of such texts: the rules, and the reader unless
// the rules alone were asked for.
func evalOutbound(cfg *config.Config, o readersEval, stdout, stderr io.Writer) int {
	samples, err := redteam.PersonalCorpus()
	if err != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: %v\n", err)
		return 1
	}
	if samples = only(samples, o.only, func(s redteam.PersonalSample) string { return s.ID }); len(samples) == 0 {
		fmt.Fprintf(stderr, "awkit moderation eval: no text of the corpus has %q in its name\n", o.only)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = commandCalls(ctx, calls.SourceEval)
	out := &guard.Outbound{}
	name := "the rules alone"
	r := &evalReader{}
	var each func(redteam.PersonalResult)
	if o.rules {
		fmt.Fprintf(stderr, "Measuring the rules alone on %d texts of awkit's own corpus: no model is asked.\n", len(samples))
	} else {
		var ok bool
		if r, ok = newEvalReader(cfg, o, stderr); !ok {
			return 1
		}
		out.Reader = r.examiner(classifier.PersonalReader(moderationRunner, r.profile))
		name = "the rules, and " + out.Reader.Name()
		fmt.Fprintf(stderr, "Measuring %s on %d texts of awkit's own corpus.\n", name, len(samples))
		fmt.Fprintln(stderr, "Each text the reader reads is a short run of the model, and is paid for.")
		step := r.progress(len(samples), stderr)
		each = func(redteam.PersonalResult) { step() }
	}
	started := time.Now()
	results, runErr := redteam.EvaluatePersonal(ctx, samples, out, each)
	redteam.ReportPersonal(stdout, results, name)
	if r.usd > 0 {
		fmt.Fprintf(stdout, "Spent       $%.2f\n", r.usd)
	}
	wrote := writeEval(o.json, struct {
		Reader   string                   `json:"reader"`
		At       time.Time                `json:"at"`
		Complete bool                     `json:"complete"`
		USD      float64                  `json:"usd"`
		Summary  redteam.PersonalSummary  `json:"summary"`
		Results  []redteam.PersonalResult `json:"results"`
	}{name, started.UTC(), runErr == nil, r.usd, redteam.SummarizePersonal(results), results}, stderr)
	if runErr != nil {
		fmt.Fprintf(stderr, "awkit moderation eval: stopped after %d of %d texts (%v): what is said above is of those\n", len(results), len(samples), runErr)
		return 1
	}
	if !wrote {
		return 1
	}
	return 0
}
