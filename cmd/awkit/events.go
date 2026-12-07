package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

func usageEvents() {
	fmt.Fprint(os.Stderr, `Query unified event stream for debugging workflow issues

Usage:
  awkit events [options]

Options:
  --session <id>    Query one run (default: the current run): its session's
                    events, and those the engine, the guardrails and the
                    agents wrote to their own files while it went. Their
                    files (engine, guard, agent) are sessions too, read alone
  --all             Query all sessions (not just current)
  --level <level>   Filter by level: info, warn, error, decision
  --issue <n>       Filter by issue number (searches across all sessions)
  --pr <n>          Filter by PR number
  --component <c>   Filter by component: engine, principal, worker, reviewer, agent, github, hooks, audit, guard
  --type <t>        Filter by event type (comma-separated, e.g. hook_fired,worker_retry)
  --last <n>        Show only last N events (default: all)
  --json            Output raw JSON (for AI analysis)
  --list            List available sessions

Examples:
  awkit events                              # Show current session events
  awkit events --all                        # Show events from all sessions
  awkit events --level decision             # Show only decision points
  awkit events --level error                # Show only errors
  awkit events --issue 25                   # Show events for issue #25
  awkit events --type hook_fired,hook_failed  # Show only hook events
  awkit events --type worker_retry          # Show worker retries
  awkit events --last 50                    # Show last 50 events
  awkit events --session principal-xxx      # Query specific session
  awkit events --list                       # List available sessions
  awkit events --json > events.jsonl        # Export for AI analysis
`)
}

func cmdEvents(args []string) int {
	fs := flag.NewFlagSet("events", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageEvents

	sessionID := fs.String("session", "", "")
	allSessions := fs.Bool("all", false, "")
	level := fs.String("level", "", "")
	issueNum := fs.Int("issue", 0, "")
	prNum := fs.Int("pr", 0, "")
	component := fs.String("component", "", "")
	eventType := fs.String("type", "", "")
	last := fs.Int("last", 0, "")
	jsonOutput := fs.Bool("json", false, "")
	listSessions := fs.Bool("list", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageEvents()
		return 0
	}

	reader := trace.NewEventReader(".")

	// List sessions mode
	if *listSessions {
		sessions, err := reader.ListSessions()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error listing sessions: %v\n", err)
			return 1
		}
		if len(sessions) == 0 {
			fmt.Println("No sessions found")
			return 0
		}
		fmt.Println("Available sessions:")
		for _, s := range sessions {
			fmt.Printf("  %s\n", s)
		}
		return 0
	}

	// Build filter
	filter := trace.EventFilter{
		Level:     *level,
		IssueID:   *issueNum,
		PRNumber:  *prNum,
		Component: *component,
		Last:      *last,
	}

	// Parse --type flag (comma-separated)
	if *eventType != "" {
		filter.Types = strings.Split(*eventType, ",")
	}

	// Read events
	var events []trace.Event
	var err error

	// A run is read with what the engine, the guardrails and the agents
	// wrote to their own files while it went; a file of theirs, named, is
	// read alone.
	switch {
	case *sessionID != "":
		events, err = reader.ReadRun(*sessionID, filter)
	case *allSessions || *issueNum > 0:
		events, err = reader.ReadAllSessionsFiltered(filter)
	default:
		var current string
		if current, err = reader.CurrentSessionID(); err == nil {
			events, err = reader.ReadRun(current, filter)
		}
	}

	// No run yet: there is no session to read the events of. That is not an
	// error, and the other ways of asking (--all, --issue) say the same.
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("No events found: no run has been started in this project yet")
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading events: %v\n", err)
		return 1
	}

	if len(events) == 0 {
		fmt.Println("No events found")
		return 0
	}

	// Output
	if *jsonOutput {
		// Raw JSON Lines output for AI analysis
		for _, e := range events {
			data, _ := json.Marshal(e)
			fmt.Println(string(data))
		}
	} else {
		// Human readable output
		for _, e := range events {
			printEvent(e)
		}
		fmt.Printf("\nTotal: %d events\n", len(events))
	}

	return 0
}

func printEvent(e trace.Event) {
	// Format: [SEQ] TIMESTAMP LEVEL COMPONENT TYPE [ISSUE/PR] message
	// Convert UTC to local time for display
	ts := e.Timestamp.Local().Format("15:04:05")
	level := colorizeLevel(e.Level)
	component := colorizeComponent(e.Component)

	// Build context string
	var context []string
	if e.IssueID > 0 {
		context = append(context, fmt.Sprintf("#%d", e.IssueID))
	}
	if e.PRNumber > 0 {
		context = append(context, fmt.Sprintf("PR#%d", e.PRNumber))
	}
	contextStr := ""
	if len(context) > 0 {
		contextStr = " [" + strings.Join(context, " ") + "]"
	}

	// Decision events get special formatting
	if e.Decision != nil {
		fmt.Printf("[%d] %s %s %s %s%s\n", e.Seq, ts, level, component, e.Type, contextStr)
		fmt.Printf("    Rule: %s\n", e.Decision.Rule)
		fmt.Printf("    Conditions: %v\n", formatConditions(e.Decision.Conditions))
		fmt.Printf("    Result: %s\n", colorizeDecisionResult(e.Decision.Result))
		if e.Error != "" {
			fmt.Printf("    Error: %s\n", e.Error)
		}
	} else {
		msg := formatEventData(e)
		if e.Error != "" {
			msg = e.Error
		}
		fmt.Printf("[%d] %s %s %s %s%s %s\n", e.Seq, ts, level, component, e.Type, contextStr, msg)
	}
}

// formatVerdict prints what a guardrail decided, in a fixed order: what it
// decided, which rule, about what, why, and what matched.
func formatVerdict(data any) string {
	v, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	field := func(key string) string {
		if s, ok := v[key].(string); ok {
			return s
		}
		return ""
	}
	line := fmt.Sprintf("%s %s %s", field("result"), field("class"), field("rule"))
	if source := field("source"); source != "" {
		line += " in " + source
	}
	if piece := field("piece"); piece != "" {
		line += " (" + piece + ")"
	}
	if reason := field("reason"); reason != "" {
		line += ": " + reason
	}
	if evidence := field("evidence"); evidence != "" {
		line += fmt.Sprintf(" | %q", evidence)
	}
	return line
}

// formatDecision prints what a person decided on what a guardrail held back:
// "approve lesson-screen L-004 (in the workbench): <what the check said>".
func formatDecision(data any) string {
	d, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	field := func(key string) string {
		if s, ok := d[key].(string); ok {
			return s
		}
		return ""
	}
	line := fmt.Sprintf("%s %s %s", field("decision"), field("rule"), field("piece"))
	if by := field("by"); by != "" {
		if by == "cli" {
			by = "CLI"
		}
		line += " (in the " + by + ")"
	}
	if said := field("said"); said != "" {
		line += ": " + said
	}
	return line
}

// formatAsked prints what a classifier said of a piece, in a fixed order:
// "score 0.03 benign by judge/1:claude-code:haiku of PR #30 (c4), in 3
// parts (1 from what was kept), 4.2s".
// formatExamined says what a reader was asked about: how many places it
// pointed at, of what, and how long it took.
func formatExamined(data any) string {
	x, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	field := func(key string) string {
		s, _ := x[key].(string)
		return s
	}
	number := func(key string) float64 {
		n, _ := x[key].(float64)
		return n
	}
	line := "nothing found"
	if found := int(number("found")); found == 1 {
		line = "1 place found"
	} else if found > 1 {
		line = fmt.Sprintf("%d places found", found)
	}
	line += " by " + field("reader")
	if source := field("source"); source != "" {
		line += " in " + source
	}
	if parts := int(number("segments")); parts > 1 {
		line += fmt.Sprintf(", in %d parts", parts)
		if kept := int(number("cached")); kept > 0 {
			line += fmt.Sprintf(" (%d from what was kept)", kept)
		}
	}
	return line + fmt.Sprintf(", %.1fs", number("millis")/1000)
}

// formatAllowed prints an owner's leave for a piece: given or taken back,
// where, of what the rule had stopped.
func formatAllowed(data any) string {
	x, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	field := func(key string) string {
		s, _ := x[key].(string)
		return s
	}
	digest := field("digest")
	if len(digest) > 12 {
		digest = digest[:12]
	}
	line := "let through"
	if undone, _ := x["undone"].(bool); undone {
		line = "taken back"
	}
	line += " in the " + field("by") + ": the piece " + digest + ", which " + field("rule") + " had stopped"
	if source := field("source"); source != "" {
		line += " (" + source + ")"
	}
	return line
}

func formatAsked(data any) string {
	a, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	field := func(key string) string {
		if s, ok := a[key].(string); ok {
			return s
		}
		return ""
	}
	number := func(key string) float64 {
		n, _ := a[key].(float64)
		return n
	}
	line := "score " + strconv.FormatFloat(number("score"), 'f', 2, 64)
	if label := field("label"); label != "" {
		line += " " + label
	}
	line += " by " + field("classifier")
	if source := field("source"); source != "" {
		line += " of " + source
	}
	if piece := field("piece"); piece != "" {
		line += " (" + piece + ")"
	}
	if parts := int(number("segments")); parts > 1 {
		line += fmt.Sprintf(", in %d parts", parts)
		if kept := int(number("cached")); kept > 0 {
			line += fmt.Sprintf(" (%d from what was kept)", kept)
		}
	}
	return line + fmt.Sprintf(", %.1fs", number("millis")/1000)
}

func colorizeLevel(level string) string {
	switch level {
	case "error":
		return "\033[31mERROR\033[0m"
	case "warn":
		return "\033[33mWARN\033[0m"
	case "decision":
		return "\033[35mDECISION\033[0m"
	default:
		return "\033[32mINFO\033[0m"
	}
}

func colorizeComponent(component string) string {
	switch component {
	case "principal":
		return "\033[36mprincipal\033[0m"
	case "worker":
		return "\033[34mworker\033[0m"
	case "reviewer":
		return "\033[33mreviewer\033[0m"
	case "github":
		return "\033[35mgithub\033[0m"
	case "hooks":
		return "\033[90mhooks\033[0m"
	case "audit":
		return "\033[36;1maudit\033[0m"
	default:
		return component
	}
}

func colorizeDecisionResult(result string) string {
	switch result {
	case "CONTINUE", "RETRY", "SUCCESS":
		return "\033[32m" + result + "\033[0m"
	case "STOP_COMPLETE":
		return "\033[32m" + result + "\033[0m"
	case "STOP_NONE", "FAIL_FINAL", "PAUSE":
		return "\033[31m" + result + "\033[0m"
	default:
		return "\033[33m" + result + "\033[0m"
	}
}

func formatConditions(conditions map[string]any) string {
	if len(conditions) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(conditions))
	for k, v := range conditions {
		parts = append(parts, fmt.Sprintf("%s=%v", k, v))
	}
	return strings.Join(parts, ", ")
}

func formatEventData(e trace.Event) string {
	if e.Data == nil {
		return ""
	}
	if e.Type == trace.TypeGuardrailVerdict {
		return formatVerdict(e.Data)
	}
	if e.Type == trace.TypeGuardrailDecision {
		return formatDecision(e.Data)
	}
	if e.Type == trace.TypeGuardrailClassified {
		return formatAsked(e.Data)
	}
	if e.Type == trace.TypeGuardrailExamined {
		return formatExamined(e.Data)
	}
	if e.Type == trace.TypeGuardrailAllowed {
		return formatAllowed(e.Data)
	}

	switch data := e.Data.(type) {
	case map[string]any:
		parts := make([]string, 0)
		for k, v := range data {
			if v != nil && v != "" && v != 0 {
				parts = append(parts, fmt.Sprintf("%s=%v", k, v))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	case map[string]string:
		parts := make([]string, 0)
		for k, v := range data {
			if v != "" {
				parts = append(parts, fmt.Sprintf("%s=%s", k, v))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	return ""
}
