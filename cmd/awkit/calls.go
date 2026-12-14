package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

// statKeys are what the calls are added up by: the record's keys, and the
// kind of a meeting's step (or the role, or the part of awkit, of the
// others), which package council says; and what their tools are added up by.
var statKeys = append(append(append([]string(nil), calls.StatKeys...), "kind"), calls.ToolKeys...)

func usageCalls() {
	fmt.Fprint(os.Stderr, `Every call this project made to an AI model: who made it and for what, the
provider and model, how it ended, the time, the tokens and the cost

Usage:
  awkit calls [list] [options]        The calls, the oldest first (the last 50 unless --all)
  awkit calls show <id>               One call: every field, and where what it was
                                      asked and answered is kept
  awkit calls stats [--by <key>]      The calls added up by a key: `+strings.Join(statKeys, ", ")+`
                                      (source unless said), and the room the record takes;
                                      tool, path and command add up the tools the calls used
  awkit calls findings                What the calls show could be done better: answers of
                                      no use, steps that think at length, long calls,
                                      documents carried into many questions, steps asked again;
                                      slow, failing and refused tools, files read again and again
  awkit calls prune --before <day>    Remove the record of the days before a day (YYYY-MM-DD)

Options of list, stats and findings:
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

// callsAlive says whether the process of a call that began is there, and has
// been since the call began; a test sets it.
var callsAlive calls.Alive = kickoff.ProcessRunningSince

func runCalls(args []string, stdout, stderr io.Writer) int {
	what := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	switch what {
	case "list", "show", "stats", "findings", "prune":
	case "help":
		usageCalls()
		return 0
	default:
		fmt.Fprintf(stderr, "awkit calls: there is no %q (list, show, stats, findings, prune)\n", what)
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
	switch what {
	case "stats":
		return callStats(root, records, *by, *asJSON, stdout, stderr)
	case "findings":
		return callFindings(root, records, *asJSON, stdout, stderr)
	}
	return listCalls(records, *all, *asJSON, stdout)
}

// parseWhen reads a time a person writes: a day, a day and a time, a full
// time, or a while ago (2h, 90m, 3d).
func parseWhen(s string, now time.Time) (time.Time, error) { return calls.ParseWhen(s, now) }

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
		if u.Thinking != nil {
			row("thinking", fmt.Sprintf("%d of the %d out%s", *u.Thinking, u.Output, callShare(int64(*u.Thinking), int64(u.Output))))
		}
		row("cost", callCost(u))
	}
	if p := r.Phases; p != nil {
		row("time went to", callPhases(r.MS, p))
	}
	for i, f := range r.Files {
		name := ""
		if i == 0 {
			name = "read"
		}
		cut := ""
		if f.Cut {
			cut = ", cut short"
		}
		row(name, fmt.Sprintf("%s (%s%s)", f.Path, callBytes(int64(f.Bytes)), cut))
	}
	if o := r.Outcome; o != nil {
		if o.Used {
			row("answer", "used")
		} else {
			row("answer", "not used: "+o.Why)
		}
		for i, f := range o.Files {
			name := ""
			if i == 0 {
				name = "files"
			}
			did := f.Did
			if f.Changes > 0 {
				did += fmt.Sprintf(", %d change(s)", f.Changes)
			}
			if f.NotMade > 0 {
				did += fmt.Sprintf(", %d not made", f.NotMade)
			}
			row(name, f.Path+" ("+did+")")
		}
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
	tools, err := calls.ToolsOf(root, []calls.Record{r})
	if err != nil {
		fmt.Fprintf(stderr, "awkit calls show: %v\n", err)
		return 1
	}
	if len(tools) > 0 {
		fmt.Fprintf(stdout, "\nTools (%d):\n", len(tools))
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		for _, t := range tools {
			status := t.Status
			if t.DeniedBy != "" {
				status += " (" + t.DeniedBy + ")"
			}
			if t.Exit != nil {
				status += fmt.Sprintf(" exit %d", *t.Exit)
			}
			fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\t%s\t%s\n", t.Seq, t.At.Local().Format("15:04:05"), t.Name, callTook(t.MS), status, oneLineOf(t.Target(), 100))
			if t.Error != "" {
				fmt.Fprintf(tw, "  \t\t\t\t\t%s\n", oneLineOf(t.Error, 100))
			}
		}
		tw.Flush()
	}
	return 0
}

// oneLineOf is a text on one line, at most n characters.
func oneLineOf(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

func callEffort(effort string) string {
	if effort == "" {
		return ""
	}
	return "(effort " + effort + ")"
}

// callShare is a part of a whole as " (N%)", or nothing when the whole is 0.
func callShare(part, whole int64) string {
	if whole <= 0 {
		return ""
	}
	return fmt.Sprintf(" (%d%%)", (part*100+whole/2)/whole)
}

// callPhases says how a call's time went, as far as it is known.
func callPhases(ms int64, p *calls.Phases) string {
	var parts []string
	known := int64(0)
	for _, part := range []struct {
		name string
		ms   *int64
	}{{"thinking", p.Thinking}, {"writing", p.Writing}, {"tools", p.Tools}} {
		if part.ms != nil {
			parts = append(parts, fmt.Sprintf("%s %s", part.name, callTook(*part.ms)))
			known += *part.ms
		}
	}
	if rest := ms - known; ms > 0 && rest > 0 {
		parts = append(parts, "starting and waiting "+callTook(rest))
	}
	return strings.Join(parts, ", ")
}

func callStats(root string, records []calls.Record, by string, asJSON bool, stdout, stderr io.Writer) int {
	known := false
	for _, k := range statKeys {
		known = known || k == by
	}
	if !known {
		fmt.Fprintf(stderr, "awkit calls stats: there is no --by %q (%s)\n", by, strings.Join(statKeys, ", "))
		return 2
	}
	if slices.Contains(calls.ToolKeys, by) {
		return toolStats(root, records, by, asJSON, stdout, stderr)
	}
	var groups []calls.Group
	if by == "kind" {
		groups = calls.StatsBy(records, func(r calls.Record) string { return council.CallStep(r).Kind })
	} else {
		groups = calls.Stats(records, by)
	}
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
	fmt.Fprintf(w, "%s\tCALLS\tERRORS\tUNFINISHED\tNO USE\tIN\tCACHED\tOUT\tTHINKING\tCOST\tCOST UNKNOWN\tTIME\n", strings.ToUpper(by))
	line := func(g calls.Group) {
		thinking := "-"
		if g.ThinkingOf > 0 {
			thinking = strings.Trim(callShare(g.Thinking, g.ThinkingOf), " ()")
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t$%.2f\t%d\t%s\n", g.Key, g.Calls, g.Errors, g.Unfinished, g.Wasted,
			callCount(g.Input), callCount(g.Cached), callCount(g.Output), thinking, g.USD, g.UnknownUSD, callTook(g.MS))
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

// toolStats prints the tools of the calls added up by the tool, the file or
// the command.
func toolStats(root string, records []calls.Record, by string, asJSON bool, stdout, stderr io.Writer) int {
	tools, err := calls.ToolsOf(root, records)
	if err != nil {
		fmt.Fprintf(stderr, "awkit calls stats: %v\n", err)
		return 1
	}
	groups := calls.ToolStats(tools, by)
	if asJSON {
		if groups == nil {
			groups = []calls.ToolGroup{}
		}
		data, _ := json.MarshalIndent(map[string]any{"by": by, "groups": groups}, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(groups) == 0 {
		fmt.Fprintln(stdout, "No tool on record.")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s\tUSES\tCALLS\tFAILED\tDENIED\tTIME\tLONGEST\n", strings.ToUpper(by))
	for _, g := range groups {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%s\t%s\n", oneLineOf(g.Key, 80), g.Uses, g.Calls, g.Failed, g.Denied, callTook(g.MS), callTook(g.Longest))
	}
	w.Flush()
	return 0
}

// callFindings prints what the calls and their tools show could be done
// better.
func callFindings(root string, records []calls.Record, asJSON bool, stdout, stderr io.Writer) int {
	tools, err := calls.ToolsOf(root, records)
	if err != nil {
		fmt.Fprintf(stderr, "awkit calls findings: %v\n", err)
		return 1
	}
	found := calls.Findings(records, tools, council.CallStep)
	if asJSON {
		if found == nil {
			found = []calls.Finding{}
		}
		data, _ := json.MarshalIndent(found, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(found) == 0 {
		fmt.Fprintln(stdout, "Nothing the calls show could be done better.")
		return 0
	}
	for _, f := range found {
		if calls.ToolFinding(f.Kind) {
			// A finding of tools is of their uses, which cost nothing of
			// their own: what they took is in the calls'.
			fmt.Fprintf(stdout, "%s: %s — %d call(s)\n", f.Kind, f.Key, len(f.Calls))
		} else {
			cost := fmt.Sprintf("$%.2f", f.USD)
			if f.UnknownUSD > 0 {
				cost += fmt.Sprintf(" and %d of unknown cost", f.UnknownUSD)
			}
			fmt.Fprintf(stdout, "%s: %s — %d call(s), %s, %s\n", f.Kind, f.Key, len(f.Calls), callTook(f.MS), cost)
		}
		switch f.Kind {
		case calls.FindingThinking:
			fmt.Fprintf(stdout, "  %s of the output was thinking%s\n", callCount(f.Thinking), callShare(f.Thinking, f.Output))
		case calls.FindingInputs:
			fmt.Fprintf(stdout, "  carried %s in all\n", callBytes(f.Bytes))
		case calls.FindingSlowTool:
			fmt.Fprintf(stdout, "  %d use(s), %s in all, the longest %s\n", f.Uses, callTook(f.MS), callTook(f.Longest))
		case calls.FindingFailingTool:
			fmt.Fprintf(stdout, "  failed %d time(s)\n", f.Uses)
		case calls.FindingDeniedTool:
			fmt.Fprintf(stdout, "  refused %d time(s)\n", f.Uses)
		case calls.FindingRereadFile:
			fmt.Fprintf(stdout, "  read %d time(s)\n", f.Uses)
		}
		for _, why := range f.Why {
			fmt.Fprintf(stdout, "  why: %s\n", why)
		}
		fmt.Fprintf(stdout, "  calls: %s\n", strings.Join(f.Calls, " "))
	}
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
