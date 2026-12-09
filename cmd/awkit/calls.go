package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

func usageCalls() {
	fmt.Fprint(os.Stderr, `Every call this project made to an AI model: who made it and for what, the
provider and model, how it ended, the time, the tokens and the cost

Usage:
  awkit calls [list] [options]        The calls, the oldest first (the last 50 unless --all)
  awkit calls show <id>               One call: every field, and where what it was
                                      asked and answered is kept
  awkit calls stats [--by <key>]      The calls added up by a key: `+strings.Join(calls.StatKeys, ", ")+`
                                      (source unless said), and the room the record takes
  awkit calls prune --before <day>    Remove the record of the days before a day (YYYY-MM-DD)

Options of list and stats:
  --since <when>     from a time: 2026-12-09, 2026-12-09T10:00, or a while ago (2h, 3d)
  --until <when>     to a time, the same way
  --source <s>       engine, council, guard, interpret, lessons, review, try, eval, login
  --plan <id>        the calls of one plan's meeting
  --issue <n>        of one ticket
  --role <r>         of one role: implementer, reviewer, skeptic…
  --model <m>        of one model
  --provider <p>     of one provider: claude, codex, agy…
  --status <s>       ok, error, timeout, stopped, budget, running, lost
  --min-usd <n>      the calls that cost at least so much
  --all              list every call, not the last 50
  --json             list: one JSON object a line, as the record keeps them;
                     show and stats: one JSON object
  --state-root <dir> the project (default: the root of the git repository)

The record is .ai/state/calls/: one JSON line where a call began and one
where it ended, a file a process a day. A call that began and has not ended
is running while its process is there, and lost when it is gone. What a call
was asked and answered is not in the record: it is in a file of its own, on
this computer, which show names. A cost the provider does not say (Codex) is
not known, and is counted apart, not as 0.
`)
}

func cmdCalls(args []string) int { return runCalls(args, os.Stdout, os.Stderr) }

// callsAlive says whether the process of a call that began is there; a test
// sets it.
var callsAlive = kickoff.ProcessAlive

func runCalls(args []string, stdout, stderr io.Writer) int {
	what := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	switch what {
	case "list", "show", "stats", "prune":
	case "help":
		usageCalls()
		return 0
	default:
		fmt.Fprintf(stderr, "awkit calls: there is no %q (list, show, stats, prune)\n", what)
		return 2
	}
	args = flagsFirst(args, map[string]bool{"all": true, "json": true, "help": true, "h": true})
	fs := flag.NewFlagSet("calls "+what, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageCalls
	since := fs.String("since", "", "")
	until := fs.String("until", "", "")
	source := fs.String("source", "", "")
	plan := fs.String("plan", "", "")
	issue := fs.Int("issue", 0, "")
	role := fs.String("role", "", "")
	model := fs.String("model", "", "")
	prov := fs.String("provider", "", "")
	status := fs.String("status", "", "")
	minUSD := fs.Float64("min-usd", 0, "")
	all := fs.Bool("all", false, "")
	by := fs.String("by", "source", "")
	before := fs.String("before", "", "")
	asJSON := fs.Bool("json", false, "")
	stateRoot := fs.String("state-root", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	root := *stateRoot
	if root == "" {
		var err error
		if root, err = resolveGitRoot(); err != nil {
			fmt.Fprintf(stderr, "awkit calls: failed to resolve git root: %v\n", err)
			return 1
		}
	}

	switch what {
	case "show":
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "awkit calls show: name the call by its id (the list prints it), or by its start")
			return 2
		}
		return showCall(root, fs.Arg(0), *asJSON, stdout, stderr)
	case "prune":
		if *before == "" || fs.NArg() > 0 {
			fmt.Fprintln(stderr, "awkit calls prune --before <YYYY-MM-DD>: the days before it go")
			return 2
		}
		day, err := time.ParseInLocation("2006-01-02", *before, time.Local)
		if err != nil {
			fmt.Fprintf(stderr, "awkit calls prune: %q is not a day (YYYY-MM-DD)\n", *before)
			return 2
		}
		removed, err := calls.Prune(root, day)
		if err != nil {
			fmt.Fprintf(stderr, "awkit calls prune: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Removed %d day folder(s) of the record and its bodies before %s\n", removed, *before)
		return 0
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "awkit calls %s: %q is one argument too many\n", what, fs.Arg(0))
		return 2
	}
	q := calls.Query{Source: *source, Plan: *plan, Issue: *issue, Role: *role, Model: *model, Provider: *prov, Status: *status, MinUSD: *minUSD}
	for _, t := range []struct {
		flag string
		into *time.Time
	}{{*since, &q.Since}, {*until, &q.Until}} {
		if t.flag == "" {
			continue
		}
		at, err := parseWhen(t.flag, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "awkit calls: %v\n", err)
			return 2
		}
		*t.into = at
	}
	records, err := calls.Read(root, q, callsAlive)
	if err != nil {
		fmt.Fprintf(stderr, "awkit calls: %v\n", err)
		return 1
	}
	if what == "stats" {
		return callStats(root, records, *by, *asJSON, stdout, stderr)
	}
	return listCalls(records, *all, *asJSON, stdout)
}

// parseWhen reads a time a person writes: a day, a day and a time, a full
// time, or a while ago (2h, 90m, 3d).
func parseWhen(s string, now time.Time) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%q is not a time: give 2026-12-09, 2026-12-09T10:00, or a while ago (2h, 3d)", s)
}

const listedCalls = 50

func listCalls(records []calls.Record, all, asJSON bool, stdout io.Writer) int {
	shown := records
	if !all && len(shown) > listedCalls {
		shown = shown[len(shown)-listedCalls:]
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		for _, r := range shown {
			_ = enc.Encode(r)
		}
		return 0
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "No model call on record.")
		return 0
	}
	if len(shown) < len(records) {
		fmt.Fprintf(stdout, "The last %d of %d calls (--all for every one)\n\n", len(shown), len(records))
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tSTATUS\tFOR\tWHO\tMODEL\tTOOK\tIN\tCACHED\tOUT\tCOST\tID")
	for _, r := range shown {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			callWhen(r.At), r.Status, callFor(r.For), callWho(r), callModel(r), callTook(r.MS),
			callTokens(r.Usage, "in"), callTokens(r.Usage, "cached"), callTokens(r.Usage, "out"), callCost(r.Usage), r.ID)
	}
	w.Flush()
	return 0
}

func callWhen(t time.Time) string {
	local := t.Local()
	if local.Format("2006-01-02") == time.Now().Format("2006-01-02") {
		return local.Format("15:04:05")
	}
	return local.Format("01-02 15:04")
}

// forWords says what a call was for, in a few words.
func callFor(f calls.For) string {
	parts := []string{f.Source}
	switch {
	case f.Plan != "":
		parts = append(parts, f.Plan)
	case f.Issue != 0:
		parts = append(parts, "#"+strconv.Itoa(f.Issue))
	}
	if f.Check != "" {
		parts = append(parts, f.Check)
	}
	return strings.Join(parts, " ")
}

func callWho(r calls.Record) string {
	text := r.For.Role
	if r.For.Step != "" && !strings.Contains(r.For.Step, r.For.Role) {
		text = strings.TrimSpace(text + " " + r.For.Step)
	} else if r.For.Step != "" {
		text = r.For.Step
	}
	if r.For.Try > 1 {
		text += fmt.Sprintf(" (try %d)", r.For.Try)
	}
	if r := []rune(text); len(r) > 48 {
		text = string(r[:47]) + "…"
	}
	return text
}

func callModel(r calls.Record) string {
	model := r.Model
	if r.AnsweredBy != "" {
		model = r.AnsweredBy
	}
	if model == "" {
		model = "(default)"
	}
	return r.Provider + " " + model
}

func callTook(ms int64) string {
	if ms <= 0 {
		return "-"
	}
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return d.String()
	}
	return d.Round(time.Second).String()
}

// callTokens is one of a call's counts of tokens: in (not from the cache),
// cached, out.
func callTokens(u *calls.Usage, which string) string {
	if u == nil {
		return "-"
	}
	n := u.Input
	switch which {
	case "cached":
		n = u.Cached
	case "out":
		n = u.Output
	}
	return callCount(int64(n))
}

func callCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%dk", n/1000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return strconv.FormatInt(n, 10)
}

func callCost(u *calls.Usage) string {
	if u == nil || !u.USDKnown {
		return "?"
	}
	return fmt.Sprintf("$%.4f", u.USD)
}

func showCall(root, id string, asJSON bool, stdout, stderr io.Writer) int {
	r, err := calls.Find(root, id, callsAlive)
	if err != nil {
		fmt.Fprintf(stderr, "awkit calls show: %v\n", err)
		return 1
	}
	if asJSON {
		data, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(w, "%s\t%s\n", k, v)
		}
	}
	row("id", r.ID)
	row("status", r.Status)
	row("error", r.Error)
	row("began", r.At.Local().Format("2006-01-02 15:04:05"))
	if r.Ended != nil {
		row("ended", r.Ended.Local().Format("2006-01-02 15:04:05")+" ("+callTook(r.MS)+")")
	}
	row("by", fmt.Sprintf("awkit %s, pid %d", r.By.Command, r.By.PID))
	f, _ := json.Marshal(r.For)
	row("for", string(f))
	row("provider", r.Provider+" ("+r.Mode+")")
	row("model", strings.TrimSpace(r.Model+" "+callEffort(r.Effort)))
	row("answered by", r.AnsweredBy)
	if u := r.Usage; u != nil {
		row("tokens", fmt.Sprintf("%d in, %d cached, %d out, %d turn(s)", u.Input, u.Cached, u.Output, u.Turns))
		row("cost", callCost(u))
	}
	if t := r.Tools; t != nil {
		row("tools", fmt.Sprintf("%d used, %d denied, %d failed", t.Count, t.Denied, t.Failed))
	}
	for _, b := range []struct {
		name string
		body *calls.Body
	}{{"asked", r.Prompt}, {"answered", r.Answer}} {
		if b.body != nil {
			row(b.name, fmt.Sprintf("%d bytes, sha256 %s, in %s", b.body.Bytes, b.body.SHA256[:12], b.body.Kept))
		}
	}
	if r.Redacted > 0 {
		row("redacted", fmt.Sprintf("%d credential(s) or piece(s) of personal data masked", r.Redacted))
	}
	w.Flush()
	return 0
}

func callEffort(effort string) string {
	if effort == "" {
		return ""
	}
	return "(effort " + effort + ")"
}

func callStats(root string, records []calls.Record, by string, asJSON bool, stdout, stderr io.Writer) int {
	known := false
	for _, k := range calls.StatKeys {
		known = known || k == by
	}
	if !known {
		fmt.Fprintf(stderr, "awkit calls stats: there is no --by %q (%s)\n", by, strings.Join(calls.StatKeys, ", "))
		return 2
	}
	groups := calls.Stats(records, by)
	total := calls.Stats(records, "")
	recordBytes, bodyBytes := calls.Size(root)
	if asJSON {
		out := map[string]any{"by": by, "groups": groups, "size": map[string]int64{"record": recordBytes, "bodies": bodyBytes}}
		if len(total) == 1 {
			out["total"] = total[0]
		}
		data, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "No model call on record.")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s\tCALLS\tERRORS\tUNFINISHED\tIN\tCACHED\tOUT\tCOST\tCOST UNKNOWN\tTIME\n", strings.ToUpper(by))
	line := func(g calls.Group) {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%s\t%s\t%s\t$%.2f\t%d\t%s\n", g.Key, g.Calls, g.Errors, g.Unfinished,
			callCount(g.Input), callCount(g.Cached), callCount(g.Output), g.USD, g.UnknownUSD, callTook(g.MS))
	}
	for _, g := range groups {
		line(g)
	}
	if len(groups) > 1 && len(total) == 1 {
		t := total[0]
		t.Key = "total"
		line(t)
	}
	w.Flush()
	fmt.Fprintf(stdout, "\nThe record takes %s; what the calls were asked and answered, %s.\n", callBytes(recordBytes), callBytes(bodyBytes))
	return 0
}

func callBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// flagsFirst puts the flags of args before what is not a flag, so that a
// flag may follow an id (awkit calls show <id> --json). A flag takes the
// argument after it, unless it is one of the booleans or says its value
// itself (--by=role).
func flagsFirst(args []string, booleans map[string]bool) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			rest = append(rest, arg)
			continue
		}
		flags = append(flags, arg)
		name := strings.TrimLeft(arg, "-")
		if !strings.Contains(name, "=") && !booleans[name] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return append(flags, rest...)
}
