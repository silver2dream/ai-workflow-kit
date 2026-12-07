package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

func usageVerdicts() {
	fmt.Fprint(os.Stderr, `What the guardrails found, of every run of this project, and the pieces
you let through (design.md §9.8)

Usage:
  awkit verdicts [options]               Every verdict on record, the newest first
  awkit verdicts allow <digest>          Let a piece the guard stopped through, from now on
  awkit verdicts allow --undo <digest>   Take that back: the piece is checked again
  awkit verdicts allowed                 The pieces let through, the newest first

Options of the list:
  --issue <n>      the verdicts of one ticket
  --rule <name>    of one family of rules (`+strings.Join(familyKeys(), ", ")+`),
                   or of one rule as it is written (injection-rules/1#override-en)
  --blocked        the blocks alone
  --last <n>       how many at most (200 unless said; 1000 at most)
  --json           what is printed, as JSON

A piece is what an agent was to read: a comment, a review, a diff. Only one
that the injection rules or the classifier stopped can be let through; the
list prints its digest under it. A piece let through is known by its
content: the same text is let through wherever it comes again, under the
trust of its source; one character changed is another piece, checked as any
is. The rules still say what they find of it, as a note, and the classifier
is not asked about it. The workbench's page of the guardrails does the
same.
`)
}

func familyKeys() []string {
	var keys []string
	for _, f := range guard.Families {
		keys = append(keys, f.Key)
	}
	return append(keys, guard.FamilyOther)
}

func cmdVerdicts(args []string) int {
	return runVerdicts(args, os.Stdout, os.Stderr)
}

// verdictsNow is the clock of an allowance; a test sets it.
var verdictsNow = time.Now

func runVerdicts(args []string, stdout, stderr io.Writer) int {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("verdicts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageVerdicts
	issue := fs.Int("issue", 0, "")
	rule := fs.String("rule", "", "")
	blocked := fs.Bool("blocked", false, "")
	last := fs.Int("last", 0, "")
	asJSON := fs.Bool("json", false, "")
	undo := fs.Bool("undo", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	listing := *issue != 0 || *rule != "" || *blocked || *last != 0
	switch {
	case what != "" && what != "allow" && what != "allowed":
		fmt.Fprintf(stderr, "awkit verdicts: there is no %q (allow, allowed)\n", what)
		return 2
	case what != "" && listing:
		fmt.Fprintln(stderr, "awkit verdicts: --issue, --rule, --blocked and --last go with the list")
		return 2
	case *undo && what != "allow":
		fmt.Fprintln(stderr, "awkit verdicts: --undo goes with allow")
		return 2
	case *asJSON && what == "allow":
		fmt.Fprintln(stderr, "awkit verdicts: --json goes with the list and with allowed")
		return 2
	case *last < 0 || *issue < 0:
		fmt.Fprintln(stderr, "awkit verdicts: --issue and --last are numbers above 0")
		return 2
	case what == "allow" && fs.NArg() != 1:
		fmt.Fprintln(stderr, "awkit verdicts allow: name the piece by its digest (the list prints it under each piece that can be let through)")
		return 2
	case what != "allow" && fs.NArg() > 0:
		fmt.Fprintf(stderr, "awkit verdicts: %q is one argument too many\n", fs.Arg(0))
		return 2
	}
	if _, err := config.Load("."); err != nil {
		fmt.Fprintf(stderr, "awkit verdicts: %v\n", err)
		return 1
	}
	switch what {
	case "allow":
		if *undo {
			return undoAllowance(fs.Arg(0), stdout, stderr)
		}
		return allowPiece(fs.Arg(0), stdout, stderr)
	case "allowed":
		return listAllowed(*asJSON, stdout, stderr)
	}
	return listVerdicts(guard.VerdictQuery{Issue: *issue, Rule: *rule, Blocked: *blocked, Limit: *last}, *asJSON, stdout, stderr)
}

// shortDigest is how a digest is printed: enough of it to name a piece.
func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

// minDigest is the fewest characters of a digest a piece is named by.
const minDigest = 8

func listVerdicts(q guard.VerdictQuery, asJSON bool, stdout, stderr io.Writer) int {
	page, err := guard.Verdicts(".", q)
	if err != nil {
		fmt.Fprintf(stderr, "awkit verdicts: %v\n", err)
		return 1
	}
	if asJSON {
		data, _ := json.MarshalIndent(page, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if page.Total == 0 {
		fmt.Fprintln(stdout, "No verdict on record matches.")
		return 0
	}
	for _, r := range page.Verdicts {
		ticket := "-"
		if r.Issue > 0 {
			ticket = fmt.Sprintf("#%d", r.Issue)
		}
		fmt.Fprintf(stdout, "%s  %-5s %-5s %s", r.At.Local().Format("2006-01-02 15:04"), ticket, r.Result, r.Rule)
		if r.Source != "" {
			fmt.Fprintf(stdout, " (%s)", r.Source)
		}
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "      %s\n", oneLine(r.Reason))
		if r.Evidence != "" {
			fmt.Fprintf(stdout, "      %q\n", r.Evidence)
		}
		switch {
		case r.Allowed:
			fmt.Fprintf(stdout, "      let through: awkit verdicts allow --undo %s takes it back\n", shortDigest(r.Digest))
		case r.Allowable:
			fmt.Fprintf(stdout, "      awkit verdicts allow %s lets this piece through\n", shortDigest(r.Digest))
		}
	}
	var counts []string
	for _, key := range familyKeys() {
		if n := page.Families[key]; n > 0 {
			counts = append(counts, fmt.Sprintf("%s %d", key, n))
		}
	}
	fmt.Fprintf(stdout, "\n%d of %d; by family: %s\n", len(page.Verdicts), page.Total, strings.Join(counts, ", "))
	if page.Next != "" {
		fmt.Fprintln(stdout, "Older ones: --last with a larger number, or the workbench's page of the guardrails")
	}
	return 0
}

// pieceNamed finds the piece a digest's start names, among the verdicts on
// record that can be let through: the newest verdict of it.
func pieceNamed(prefix string) (guard.OnRecord, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if len(prefix) < minDigest {
		return guard.OnRecord{}, fmt.Errorf("a digest is named by %d characters at least, not %q", minDigest, prefix)
	}
	page, err := guard.Verdicts(".", guard.VerdictQuery{Blocked: true, Digest: prefix, Limit: guard.MaxVerdicts})
	if err != nil {
		return guard.OnRecord{}, err
	}
	found := map[string]guard.OnRecord{}
	var cannot *guard.OnRecord
	for _, r := range page.Verdicts {
		if !strings.HasPrefix(r.Digest, prefix) {
			continue
		}
		if !r.Allowable {
			r := r
			cannot = &r
			continue
		}
		if _, seen := found[r.Digest]; !seen {
			found[r.Digest] = r
		}
	}
	switch {
	case len(found) == 1:
		for _, r := range found {
			return r, nil
		}
	case len(found) > 1:
		return guard.OnRecord{}, fmt.Errorf("%s names %d pieces: give more of the digest", prefix, len(found))
	case cannot != nil:
		return guard.OnRecord{}, fmt.Errorf("the piece %s was stopped by %s, which is not one a piece can be let through from: only what the injection rules or the classifier stopped of what an agent was to read is", prefix, cannot.Rule)
	}
	return guard.OnRecord{}, fmt.Errorf("no piece the guard stopped has a digest that starts with %s (awkit verdicts --blocked lists them)", prefix)
}

func allowPiece(prefix string, stdout, stderr io.Writer) int {
	r, err := pieceNamed(prefix)
	if err != nil {
		fmt.Fprintf(stderr, "awkit verdicts allow: %v\n", err)
		return 1
	}
	allowed := guard.OpenAllowed(".")
	if was, ok := allowed.Of(r.Digest); ok {
		fmt.Fprintf(stdout, "The piece %s was let through already, on %s.\n", shortDigest(r.Digest), was.At.Local().Format("2006-01-02 15:04"))
		return 0
	}
	al, err := allowed.Allow(r.Verdict, r.Issue, guard.AllowedByTerminal, verdictsNow())
	if err != nil {
		fmt.Fprintf(stderr, "awkit verdicts allow: %v\n", err)
		return 1
	}
	guard.RecordAllowed(".", al, false)
	fmt.Fprintf(stdout, "Let through: the piece %s", shortDigest(al.Digest))
	if al.Source != "" {
		fmt.Fprintf(stdout, " (%s)", al.Source)
	}
	fmt.Fprintln(stdout, ", which "+al.Rule+" had stopped.")
	fmt.Fprintln(stdout, "The same text is given to the agents from now on, as data; the rules still note what they find of it.")
	if lane, ok := waitingFor(al.Issue); ok {
		fmt.Fprintf(stdout, "#%d waits for you because of it: awkit lane resume %d lets it go on.\n", lane.Issue, lane.Issue)
	}
	return 0
}

// waitingFor is the lane of an issue when it waits for a person because the
// guard stopped what an agent was to read.
func waitingFor(issue int) (engine.Lane, bool) {
	if issue <= 0 {
		return engine.Lane{}, false
	}
	lanes, _ := engine.ReadLanes(".")
	for _, l := range lanes {
		if l.Issue == issue && l.State == engine.NeedsYou && l.Why == engine.WhyGuardBlocked {
			return l, true
		}
	}
	return engine.Lane{}, false
}

func undoAllowance(prefix string, stdout, stderr io.Writer) int {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	list, err := guard.OpenAllowed(".").List()
	if err != nil {
		fmt.Fprintf(stderr, "awkit verdicts allow --undo: %v\n", err)
		return 1
	}
	var named []guard.Allowance
	for _, al := range list {
		if len(prefix) >= minDigest && strings.HasPrefix(al.Digest, prefix) {
			named = append(named, al)
		}
	}
	switch {
	case len(prefix) < minDigest:
		fmt.Fprintf(stderr, "awkit verdicts allow --undo: a digest is named by %d characters at least, not %q\n", minDigest, prefix)
		return 1
	case len(named) == 0:
		fmt.Fprintf(stderr, "awkit verdicts allow --undo: no piece let through has a digest that starts with %s (awkit verdicts allowed lists them)\n", prefix)
		return 1
	case len(named) > 1:
		fmt.Fprintf(stderr, "awkit verdicts allow --undo: %s names %d pieces: give more of the digest\n", prefix, len(named))
		return 1
	}
	al := named[0]
	if _, err := guard.OpenAllowed(".").Undo(al.Digest); err != nil {
		fmt.Fprintf(stderr, "awkit verdicts allow --undo: %v\n", err)
		return 1
	}
	guard.RecordAllowed(".", al, true)
	fmt.Fprintf(stdout, "Taken back: the piece %s is checked again as any is.\n", shortDigest(al.Digest))
	return 0
}

func listAllowed(asJSON bool, stdout, stderr io.Writer) int {
	list, err := guard.OpenAllowed(".").List()
	if err != nil {
		fmt.Fprintf(stderr, "awkit verdicts allowed: %v\n", err)
		return 1
	}
	if asJSON {
		if list == nil {
			list = []guard.Allowance{}
		}
		data, _ := json.MarshalIndent(list, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No piece was let through.")
		return 0
	}
	for _, al := range list {
		ticket := "-"
		if al.Issue > 0 {
			ticket = fmt.Sprintf("#%d", al.Issue)
		}
		fmt.Fprintf(stdout, "%s  %s  %-5s in the %s, from %s", shortDigest(al.Digest), al.At.Local().Format("2006-01-02 15:04"), ticket, al.By, al.Rule)
		if al.Source != "" {
			fmt.Fprintf(stdout, " (%s)", al.Source)
		}
		fmt.Fprintln(stdout)
		if al.Evidence != "" {
			fmt.Fprintf(stdout, "      %q\n", al.Evidence)
		}
	}
	return 0
}
