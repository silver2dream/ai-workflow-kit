package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

func TestSplitFlags(t *testing.T) {
	takesValue := map[string]bool{"--resume": true, "--brief-file": true}
	tests := []struct {
		args      []string
		wantFlags []string
		wantWords []string
	}{
		{[]string{"a brief", "--resume", "x"}, []string{"--resume", "x"}, []string{"a brief"}},
		{[]string{"--brief-file", "b.md", "--help"}, []string{"--brief-file", "b.md", "--help"}, nil},
		{[]string{"two", "words", "--dry-run", "more"}, []string{"--dry-run"}, []string{"two", "words", "more"}},
		{[]string{"--", "--not-a-flag", "x"}, nil, []string{"--not-a-flag", "x"}},
		{[]string{"--resume"}, []string{"--resume"}, nil},
		{nil, nil, nil},
	}
	for _, tt := range tests {
		flags, words := splitFlags(tt.args, takesValue)
		if !reflect.DeepEqual(flags, tt.wantFlags) || !reflect.DeepEqual(words, tt.wantWords) {
			t.Errorf("splitFlags(%q) = %q, %q; want %q, %q", tt.args, flags, words, tt.wantFlags, tt.wantWords)
		}
	}
}

// What a plan cannot start from is refused before anything is asked.
func TestCmdPlan_Arguments(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"--help"}, 0},
		{"no brief", []string{"--state-root", dir}, 2},
		{"a brief and a plan to go on with", []string{"more words", "--resume", "20261114-x", "--state-root", dir}, 2},
		{"a brief twice", []string{"words", "--brief-file", "brief.md", "--state-root", dir}, 2},
		{"a brief file that is not there", []string{"--brief-file", filepath.Join(dir, "absent.md"), "--state-root", dir}, 1},
		{"a project without a config", []string{"a brief", "--state-root", dir}, 1},
		{"approve: no plan named", []string{"approve", "--state-root", dir}, 2},
		{"approve: two plans named", []string{"approve", "a", "b", "--state-root", dir}, 2},
		{"approve: help", []string{"approve", "--help"}, 0},
		{"an option that does not exist", []string{"a brief", "--fast"}, 2},
	}
	for _, tt := range tests {
		if got := cmdPlan(tt.args); got != tt.want {
			t.Errorf("%s: cmdPlan(%q) = %d, want %d", tt.name, tt.args, got, tt.want)
		}
	}
}

func writePlanConfig(t *testing.T, dir, repos string) {
	t.Helper()
	path := layout.Config(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("git:\n  integration_branch: develop\n"+repos), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A ticket can be for a repo of the config or for the repository root.
func TestPlanRepos(t *testing.T) {
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n  - {name: frontend, path: frontend/, language: godot}\n")
	got, err := planRepos(dir)
	want := []council.Repo{{Name: "root", Path: "./"}, {Name: "backend", Language: "go", Path: "backend/"}, {Name: "frontend", Language: "godot", Path: "frontend/"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("planRepos = %+v, %v; want %+v", got, err, want)
	}

	// A config that lists the root itself: once, with what the config says.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: root, path: ./, language: go}\n")
	got, err = planRepos(dir)
	if want := []council.Repo{{Name: "root", Language: "go", Path: "./"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("planRepos = %+v, %v; want %+v", got, err, want)
	}

	// Written with a capital it is still the root: once, under the name
	// tickets use, with what the config says.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: Root, path: ./, language: go}\n  - {name: Backend, path: backend/, language: go}\n")
	got, err = planRepos(dir)
	if want := []council.Repo{{Name: "root", Language: "go", Path: "./"}, {Name: "Backend", Language: "go", Path: "backend/"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("planRepos = %+v, %v; want %+v", got, err, want)
	}

	if _, err := planRepos(t.TempDir()); err == nil || !strings.Contains(err.Error(), "awkit init") {
		t.Errorf("without a config: err = %v, want it to say what to do", err)
	}
}

func TestRosterPresetFor(t *testing.T) {
	tests := []struct {
		languages []string
		want      string
	}{
		{[]string{"go", "godot"}, "godot-go"},
		{[]string{"go", "csharp"}, "godot-go"},
		{[]string{"go"}, "generic"},
		{[]string{"godot"}, "generic"},
		{[]string{"", "python"}, "generic"},
		{nil, "generic"},
	}
	for _, tt := range tests {
		var repos []council.Repo
		for i, language := range tt.languages {
			repos = append(repos, council.Repo{Name: fmt.Sprintf("r%d", i), Language: language})
		}
		if got := rosterPresetFor(repos); got != tt.want {
			t.Errorf("rosterPresetFor(%v) = %q, want %q", tt.languages, got, tt.want)
		}
	}
}

// A project without a roster gets the one that fits its repos, once. A roster
// that is there is the project's own.
func TestPlanRoster(t *testing.T) {
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: server, path: apps/server/, type: directory, language: go}\n  - {name: client, path: client/, type: directory, language: godot}\n")
	game, err := planRepos(dir)
	if err != nil {
		t.Fatalf("planRepos: %v", err)
	}

	roster, _, err := planRoster(dir, "", "", game)
	if err != nil {
		t.Fatalf("planRoster: %v", err)
	}
	if roster.Role("numerical-designer") == nil {
		t.Errorf("a Go and Godot project did not get the game studio's roster: %v", roster.IDs())
	}
	// It is written for the repos the configuration names: their engineering
	// documents are kept with them. The root of the repository, which a
	// ticket can be for, is not a repo of the configuration and gets none.
	if want := []string{"apps/server/docs/", "client/docs/"}; !reflect.DeepEqual(roster.Role("tech-lead").Owns, want) {
		t.Errorf("the tech lead owns %v, want %v", roster.Role("tech-lead").Owns, want)
	}
	file := layout.Roster(dir)
	want, err := council.DefaultRoster("godot-go", []council.Repo{{Name: "server", Language: "go", Path: "apps/server/"}, {Name: "client", Language: "godot", Path: "client/"}})
	if err != nil {
		t.Fatalf("DefaultRoster: %v", err)
	}
	written, err := os.ReadFile(file)
	if err != nil || string(written) != string(want) {
		t.Errorf("the roster was not written to %s: %v\n%s", file, err, written)
	}

	// A repo that is the whole repository keeps its engineering documents in
	// docs/engineering/, whatever path the configuration gives it.
	whole := t.TempDir()
	writePlanConfig(t, whole, "repos:\n  - {name: root, path: app/, type: root, language: go}\n")
	if got := configuredRepos(whole); !reflect.DeepEqual(got, []council.Repo{{Name: "root", Language: "go", Path: "./"}}) {
		t.Errorf("configuredRepos = %+v", got)
	}
	repos, err := planRepos(whole)
	if err != nil {
		t.Fatalf("planRepos: %v", err)
	}
	single, _, err := planRoster(whole, "", "", repos)
	if err != nil {
		t.Fatalf("planRoster: %v", err)
	}
	if want := []string{"docs/engineering/"}; single.Role("architect") == nil || !reflect.DeepEqual(single.Role("architect").Owns, want) {
		t.Errorf("the roster of a project that is one repo: %v, want the architect to own %v", single.IDs(), want)
	}
	if got := configuredRepos(t.TempDir()); got != nil {
		t.Errorf("a project without a configuration has the repos %+v", got)
	}

	// Changed by the project: kept, and used.
	own := "roles:\n  - {id: lead, decides: true, plans: true, stance: leads}\n  - {id: critic, stance: criticises}\n"
	if err := os.WriteFile(file, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	roster, _, err = planRoster(dir, "", "", game)
	if err != nil || !reflect.DeepEqual(roster.IDs(), []string{"lead", "critic"}) {
		t.Errorf("the project's own roster was not used: %v, %v", roster, err)
	}
	if after, _ := os.ReadFile(file); string(after) != own {
		t.Error("the project's own roster was rewritten")
	}

	// A roster that cannot hold a meeting is an error that names the file.
	if err := os.WriteFile(file, []byte("roles:\n  - {id: lead, decides: true, plans: true, stance: leads}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := planRoster(dir, "", "", game); err == nil || !strings.Contains(err.Error(), "roster.yaml") || !strings.Contains(err.Error(), "at least two") {
		t.Errorf("err = %v", err)
	}
	// A roster named on the command line is not written for the caller.
	absent := filepath.Join(t.TempDir(), "mine.yaml")
	if _, _, err := planRoster(dir, absent, "", game); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("err = %v", err)
	}
	if fileExists(absent) {
		t.Error("a roster named on the command line was written")
	}

	// Going on with a plan seats the roles it began with, with the rest of
	// the project's roster, and keeps nothing more; a roster named on the
	// command line still wins, and a plan that keeps none reads the
	// project's.
	if err := os.WriteFile(file, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	began := "roles:\n  - {id: owner, decides: true, plans: true, stance: owns}\n  - {id: skeptic, stance: doubts}\n"
	kept := council.KeptRoster(dir, "p1")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte(began), 0o644); err != nil {
		t.Fatal(err)
	}
	roster, source, err := planRoster(dir, "", "p1", game)
	if err != nil || !reflect.DeepEqual(roster.IDs(), []string{"owner", "skeptic"}) || source != nil {
		t.Errorf("going on with p1: %v, %q, %v", roster, source, err)
	}
	if roster, source, err = planRoster(dir, file, "p1", game); err != nil || !reflect.DeepEqual(roster.IDs(), []string{"lead", "critic"}) || string(source) != own {
		t.Errorf("going on with p1 and a roster named: %v, %q, %v", roster, source, err)
	}
	if roster, source, err = planRoster(dir, "", "p2", game); err != nil || !reflect.DeepEqual(roster.IDs(), []string{"lead", "critic"}) || string(source) != own {
		t.Errorf("going on with p2, which keeps none: %v, %q, %v", roster, source, err)
	}
}

// scriptedCouncil answers every question of a plan in the simplest way that
// is accepted, for whatever roster it is asked as.
type scriptedCouncil struct {
	mu    sync.Mutex
	calls int
	// curious puts two questions for the owner on the agenda, and makes the
	// deciding role assume an answer to one of them.
	curious bool
	// toldOwner counts the questions in which a role was told what the owner
	// answered.
	toldOwner int
	// leaves makes every role leave the documents that are written as they are.
	leaves bool
	// finds makes the reader of the documents find the architect's document
	// at odds with a rule, and the architect leave it as it is.
	finds bool
	// rules counts the questions that carried the rule about documents, by
	// what was asked.
	rules map[string]int
	// sourced makes the table say where its decisions and tickets come from:
	// one decision rests on the brief and one on nothing, one ticket on a
	// decision and one on nothing; the reader finds the ticket not carried.
	// noReader makes the reader of the sources fail. allCarried makes every
	// decision and ticket name a source that is there, and the reader find
	// nothing.
	sourced, noReader, allCarried bool
}

var councilRole = regexp.MustCompile(`^You are the .+? \(([a-z0-9-]+)\) at a planning meeting`)
var councilOwned = regexp.MustCompile(`(?m)^- (\S+\.(?:md|csv))$`)

// councilSeat reads a role of the table, and what it writes, from the
// moderator's question about the agenda.
var councilSeat = regexp.MustCompile(`(?m)^- ([a-z0-9-]+) \([^)]*\)([^\n]*)\n  Stands for: [^\n]*\n  Writes: ([^\n]*)$`)

// councilFiles names the documents a role writes in a folder of its own.
var councilFiles = map[string][]string{
	"product-owner": {"requirements.md"},
	"user-advocate": {"journeys.md"},
	"architect":     {"architecture.md"},
	"skeptic":       {"risks.md", "test-strategy.md"},
	"numbers":       {"racket.csv"},
}

// councilAgenda is an agenda of one topic for the table the moderator is
// shown: the deciding role leads, every other role speaks, and every role
// writes its documents.
func councilAgenda(prompt string, questions string) string {
	lead := ""
	var speakers, writes []string
	for _, seat := range councilSeat.FindAllStringSubmatch(prompt, -1) {
		id, note, owns := seat[1], seat[2], seat[3]
		if strings.Contains(note, "decides") {
			lead = id
		} else {
			speakers = append(speakers, `"`+id+`"`)
		}
		for _, entry := range strings.Split(owns, ", ") {
			switch {
			case entry == "nothing":
			case strings.HasSuffix(entry, "/"):
				names := councilFiles[id]
				if len(names) == 0 {
					names = []string{"notes.md"}
				}
				for _, name := range names {
					writes = append(writes, `"`+entry+name+`"`)
				}
			default:
				writes = append(writes, `"`+entry+`"`)
			}
		}
	}
	return `{"topics": [{"id": "scope", "title": "What is built", "question": "What is built, and how?", "lead": "` + lead + `", "speakers": [` +
		strings.Join(speakers, ", ") + `], "reads": [], "writes": [` + strings.Join(writes, ", ") + `]}], "questions": [` + questions + `]}`
}

func (m *scriptedCouncil) Ask(ctx context.Context, voice council.Voice, prompt string) (string, error) {
	m.mu.Lock()
	m.calls++
	if strings.Contains(prompt, "  The owner: A readiness probe.\n") {
		m.toldOwner++
	}
	m.mu.Unlock()
	role := "moderator"
	if match := councilRole.FindStringSubmatch(prompt); match != nil {
		role = match[1]
	}
	block := func(json string) (string, error) { return "```json\n" + json + "\n```\n", nil }
	carried := func(question string) {
		if strings.Contains(prompt, "<rule file=\".claude/rules/docs.md\" about=\"the files that match docs/**, **/docs/**\">\n# Docs\n\nA document says how far it is.\n</rule>") {
			m.mu.Lock()
			if m.rules == nil {
				m.rules = map[string]int{}
			}
			m.rules[question]++
			m.mu.Unlock()
		}
	}
	switch {
	case strings.Contains(prompt, "Your task now: put right what the check of the game data found"):
		// The table is left as it is: what the check found still stands.
		return "<<<UNCHANGED gamedata/Datas/racket.csv>>>\n", nil
	case strings.Contains(prompt, "You check documents against the rules of a software project"):
		carried("read")
		if m.finds && strings.Contains(prompt, "the Architect (architect).") {
			return block(`{"findings": [{"document": "backend/docs/architecture.md", "rule": "docs.md", "point": "It does not say   how far it is.", "fix": "Say so."}]}`)
		}
		return block(`{"findings": []}`)
	case strings.Contains(prompt, "Your task now: put right what the check found"):
		carried("put right")
		return "<<<UNCHANGED backend/docs/architecture.md>>>\n", nil
	case strings.Contains(prompt, "You check where the decisions and the tickets of a plan come from"):
		if m.noReader {
			return "", errors.New("claude failed: exit status 1")
		}
		if m.allCarried {
			return block(`{"decisions": [], "tickets": []}`)
		}
		return block(`{"decisions": [], "tickets": [{"key": "t1", "point": "D1 asks for   no handler"}]}`)
	case strings.Contains(prompt, "Before the meeting you set its agenda"):
		questions := ""
		if m.curious {
			questions = `"Who calls the endpoint?", "May it be reached from outside?"`
		}
		return block(councilAgenda(prompt, questions))
	case strings.Contains(prompt, "Your task now: you lead this topic"):
		return block(`{"says": "` + role + ` proposes to build it.", "proposals": ["build it"], "concerns": []}`)
	case strings.Contains(prompt, "Your task now: speak to the topic"):
		return block(`{"says": "` + role + ` agrees.", "proposals": [], "concerns": [], "objections": []}`)
	case strings.Contains(prompt, "Your task now: object to the work list"):
		return block(`{"objections": []}`)
	case strings.Contains(prompt, "Say where the topic below stands"):
		return block(`{"consensus": ["build it"], "open": [], "questions": []}`)
	case strings.Contains(prompt, "Your task now: decide this topic"):
		assumptions := ""
		if m.curious {
			assumptions = `{"question": "May it be reached   from outside?", "assumption": "No: it is internal only.", "if_wrong": "It needs a token."}, {"question": "", "assumption": "The database is PostgreSQL.", "if_wrong": ""}`
		}
		if m.allCarried {
			return block(`{"decisions": [{"title": "scope", "decision": "Build the endpoint.", "rationale": "It is small.", "dissent": "", "sources": ["B1"]}], "assumptions": []}`)
		}
		if m.sourced {
			return block(`{"decisions": [{"title": "scope", "decision": "Build the endpoint.", "rationale": "It is small.", "dissent": "", "sources": ["B1"]},
				{"title": "alerts", "decision": "Page somebody when it fails.", "rationale": "Somebody should know.", "dissent": ""}], "assumptions": []}`)
		}
		return block(`{"decisions": [{"title": "scope", "decision": "Build the endpoint.", "rationale": "It is small.", "dissent": ""}], "assumptions": [` + assumptions + `]}`)
	case strings.Contains(prompt, "Your task now: write your documents of this topic"):
		carried("write")
		// The documents asked for are listed right under the task.
		task := prompt[strings.Index(prompt, "Your task now: write your documents of this topic"):]
		task = task[:strings.Index(task, "A document is the current truth")]
		var b strings.Builder
		for _, match := range councilOwned.FindAllStringSubmatch(task, -1) {
			if m.leaves {
				fmt.Fprintf(&b, "<<<UNCHANGED %s>>>\n", match[1])
				continue
			}
			if strings.HasSuffix(match[1], ".csv") {
				// A table with a number left blank.
				fmt.Fprintf(&b, "<<<DOCUMENT %s>>>\n##var,id,power\n,wood,\n<<<END>>>\n", match[1])
				continue
			}
			fmt.Fprintf(&b, "<<<DOCUMENT %s>>>\n# %s\n<<<END>>>\n", match[1], match[1])
		}
		return b.String(), nil
	case m.allCarried && strings.Contains(prompt, "Your task now: lay the plan out in milestones"):
		return block(`{"milestones": [{"key": "m1", "title": "The endpoint answers", "goal": "It works.", "done_when": ["GET /healthz answers 200"]}], "tickets": [
			{"key": "t1", "title": "[feat] serve /healthz", "repo": "backend", "summary": "The endpoint.", "scope": ["handler"], "acceptance": ["answers 200"], "testing": ["a test"], "paths": ["backend/internal/health/**"], "risk": "low", "sources": ["D1"]}
		], "later": []}`)
	case m.sourced && strings.Contains(prompt, "Your task now: lay the plan out in milestones"):
		return block(`{"milestones": [{"key": "m1", "title": "The endpoint answers", "goal": "It works.", "done_when": ["GET /healthz answers 200"]}], "tickets": [
			{"key": "t1", "title": "[feat] serve /healthz", "repo": "backend", "summary": "The endpoint.", "scope": ["handler"], "acceptance": ["answers 200"], "testing": ["a test"], "paths": ["backend/internal/health/**"], "risk": "low", "sources": ["D1"]},
			{"key": "t2", "title": "[docs] describe   /healthz", "repo": "root", "summary": "The docs.", "scope": ["README"], "acceptance": ["the README names the endpoint"], "testing": [], "depends_on": ["t1"], "paths": ["README.md"], "risk": "low"}
		], "later": []}`)
	case strings.Contains(prompt, "Your task now: lay the plan out in milestones"):
		return block(`{"milestones": [{"key": "m1", "title": "The endpoint answers", "goal": "It works.", "done_when": ["GET /healthz answers 200"]},
			{"key": "m2", "title": "It is watched", "goal": "Somebody hears of it.", "done_when": ["an alert fires"]}], "tickets": [
			{"key": "t1", "title": "[feat] serve /healthz", "repo": "backend", "summary": "The endpoint.", "scope": ["handler"], "acceptance": ["answers 200"], "testing": ["a test"], "paths": ["backend/internal/health/**"], "risk": "low"},
			{"key": "t2", "title": "[docs] describe /healthz", "repo": "root", "summary": "The docs.", "scope": ["README"], "acceptance": ["the README names the endpoint"], "testing": [], "depends_on": ["t1"], "paths": ["README.md"], "risk": "low"}
		], "later": []}`)
	}
	return "", fmt.Errorf("the test does not know this prompt: %.200s", prompt)
}

// From a brief to issues: the plan writes its files and creates nothing; the
// approval creates the issues once.
func TestCmdPlan_FromABriefToIssues(t *testing.T) {
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	model := &scriptedCouncil{}
	origModel, origCreate := planModel, planCreate
	t.Cleanup(func() { planModel, planCreate = origModel, origCreate })
	planModel = model
	var created []string
	planCreate = func(ctx context.Context, stateRoot, title, bodyFile string) (int, error) {
		body, err := os.ReadFile(bodyFile)
		if err != nil {
			return 0, err
		}
		if stateRoot != dir {
			return 0, fmt.Errorf("the issue is created for %s, want the project %s", stateRoot, dir)
		}
		created = append(created, title+"\n"+string(body))
		return 100 + len(created), nil
	}

	if code := cmdPlan([]string{"Add a health endpoint", "to the API server.", "--state-root", dir}); code != 0 {
		t.Fatalf("cmdPlan = %d", code)
	}

	plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
	if len(plans) != 1 {
		t.Fatalf("%d plans under docs/plans, want one", len(plans))
	}
	id := filepath.Base(plans[0])
	if !strings.HasSuffix(id, "-add-a-health-endpoint-to") {
		t.Errorf("plan id = %q", id)
	}
	if brief, _ := os.ReadFile(filepath.Join(plans[0], "brief.md")); string(brief) != "Add a health endpoint to the API server.\n" {
		t.Errorf("brief = %q", brief)
	}
	for _, rel := range []string{"minutes.md", "tickets.yaml"} {
		if !fileExists(filepath.Join(plans[0], rel)) {
			t.Errorf("the plan has no %s", rel)
		}
	}
	// The project had no roster: it got the generic one, and its documents.
	if !fileExists(layout.Roster(dir)) {
		t.Error("no roster was written")
	}
	for _, doc := range []string{"docs/product/requirements.md", "backend/docs/architecture.md", "docs/qa/risks.md", "docs/decisions.md", "docs/README.md"} {
		if !fileExists(filepath.Join(dir, filepath.FromSlash(doc))) {
			t.Errorf("%s was not written", doc)
		}
	}
	if len(created) != 0 {
		t.Fatalf("the plan created %d issues; it only proposes", len(created))
	}

	// A dry run of the approval creates nothing either.
	if code := cmdPlan([]string{"approve", id, "--dry-run", "--state-root", dir}); code != 0 || len(created) != 0 {
		t.Fatalf("approve --dry-run = %d, %d issues created", code, len(created))
	}

	if code := cmdPlan([]string{"approve", id, "--state-root", dir}); code != 0 {
		t.Fatalf("approve = %d", code)
	}
	if len(created) != 2 || !strings.HasPrefix(created[0], "[feat] serve /healthz\n") || !strings.HasPrefix(created[1], "[docs] describe /healthz\n") {
		t.Fatalf("created %d issues: %q", len(created), created)
	}
	if !strings.Contains(created[1], "repo: root\ndepends_on: [101]\n") {
		t.Errorf("the second issue does not wait for the first:\n%s", created[1])
	}
	list, _ := os.ReadFile(filepath.Join(plans[0], "tickets.yaml"))
	if !strings.Contains(string(list), "issue: 101") || !strings.Contains(string(list), "issue: 102") {
		t.Errorf("the issues are not on record in the work list:\n%s", list)
	}

	// Approving again creates nothing; going on with the finished plan asks nothing.
	if code := cmdPlan([]string{"approve", id, "--state-root", dir}); code != 0 || len(created) != 2 {
		t.Errorf("a second approval = %d, %d issues in all", code, len(created))
	}
	before := model.calls
	if code := cmdPlan([]string{"--resume", id, "--state-root", dir}); code != 0 || model.calls != before {
		t.Errorf("going on with a finished plan = %d, %d more calls", code, model.calls-before)
	}

	// A plan that is not there.
	if code := cmdPlan([]string{"approve", "20260101-nothing", "--state-root", dir}); code != 1 {
		t.Errorf("approve of a plan that is not there = %d, want 1", code)
	}
	if code := cmdPlan([]string{"--resume", "20260101-nothing", "--state-root", dir}); code != 1 {
		t.Errorf("going on with a plan that is not there = %d, want 1", code)
	}
}

// What does not rest on what the owner said or on what was decided is said
// at the end of a plan, and once more before its issues are created; it is
// said, and the approval goes on. A plan whose table names no source says
// nothing of it.
func TestCmdPlan_SaysWhatDoesNotRestOnWhatTheOwnerSaid(t *testing.T) {
	origModel, origCreate := planModel, planCreate
	t.Cleanup(func() { planModel, planCreate = origModel, origCreate })
	created := 0
	planCreate = func(ctx context.Context, stateRoot, title, bodyFile string) (int, error) {
		created++
		return 400 + created, nil
	}
	run := func(dir string, args ...string) (code int, out, errs string) {
		errs = captureStderr(func() {
			out = captureStdout(t, func() { code = cmdPlan(append(args, "--state-root", dir)) })
		})
		return code, out, errs
	}
	planOf := func(dir string) string {
		plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
		if len(plans) != 1 {
			t.Fatalf("%d plans, want one", len(plans))
		}
		return filepath.Base(plans[0])
	}

	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	planModel = &scriptedCouncil{sourced: true}
	code, out, errs := run(dir, "Add a health endpoint.")
	if code != 0 {
		t.Fatalf("cmdPlan = %d: %s", code, errs)
	}
	id := planOf(dir)
	said := "1 decision(s) and 2 ticket(s) do not rest on what you said or on what was decided (docs/plans/" + id + "/minutes.md, \"Where it comes from\"):\n"
	listed := "  D2   alerts\n       names no source: it is the table's own\n" +
		"  t1   [feat] serve /healthz\n       is not carried by what it names (D1): D1 asks for no handler\n" +
		"  t2   [docs] describe /healthz\n       names no source: it is the table's own\n" +
		"They may be what you want all the same: look at them before you approve the work list.\n\n"
	if !strings.Contains(errs, said) || !strings.Contains(out, listed) || strings.Contains(errs, "was not read") {
		t.Errorf("the end of the plan does not say what to look at:\n%s\n%s", errs, out)
	}
	// It is said before the plan says how to approve it.
	if strings.Index(out, "They may be what you want") > strings.Index(out, "Nothing is on GitHub yet.") {
		t.Errorf("what to look at is said after how to approve:\n%s", out)
	}

	// Once more before anything is created, in a dry run too; and the
	// approval goes on.
	code, out, errs = run(dir, "approve", id, "--dry-run")
	if code != 0 || created != 0 || !strings.Contains(errs, said) || !strings.Contains(out, listed) || !strings.Contains(out, "DRY_RUN: 2 issue(s) would be created") {
		t.Errorf("approve --dry-run = %d, %d created:\n%s\n%s", code, created, errs, out)
	}
	code, out, errs = run(dir, "approve", id)
	if code != 0 || created != 2 || !strings.Contains(errs, said) || !strings.Contains(out, listed) {
		t.Errorf("approve = %d, %d created:\n%s\n%s", code, created, errs, out)
	}
	if strings.Index(out, "They may be what you want") > strings.Index(out, "issue(s) created") {
		t.Errorf("what to look at is said after the issues were created:\n%s", out)
	}

	// A reader that could not be asked: what is there is said, and that
	// nobody read whether it carries.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	planModel = &scriptedCouncil{sourced: true, noReader: true}
	code, out, errs = run(dir, "Add a health endpoint.")
	if code != 0 || !strings.Contains(errs, "1 decision(s) and 1 ticket(s) do not rest on what you said") || strings.Contains(out, "is not carried by") ||
		!strings.Contains(errs, "Whether the sources carry what rests on them was not read: claude failed: exit status 1. What is said above is only whether each source is there.\n") {
		t.Errorf("a plan whose reader failed = %d:\n%s\n%s", code, errs, out)
	}

	// A table whose every decision and ticket is carried by a source that is
	// there: read, with nothing to look at, and nothing is said.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	planModel = &scriptedCouncil{allCarried: true}
	code, out, errs = run(dir, "Add a health endpoint.")
	if code != 0 || strings.Contains(errs+out, "do not rest on") || strings.Contains(errs+out, "was not read") || strings.Contains(errs+out, "look at them before you approve") {
		t.Errorf("a plan with nothing to look at = %d:\n%s\n%s", code, errs, out)
	}
	if minutes, _ := os.ReadFile(filepath.Join(dir, "docs", "plans", planOf(dir), "minutes.md")); !strings.Contains(string(minutes), "| D1 scope | B1 |  |\n| t1 [feat] serve /healthz | D1 |  |\n") {
		t.Errorf("its sources were not read:\n%s", minutes)
	}
	if code, out, errs = run(dir, "approve", planOf(dir), "--dry-run"); code != 0 || strings.Contains(errs+out, "Not read: ") || strings.Contains(errs+out, "Changed since") {
		t.Errorf("the approval of a plan with nothing to look at = %d:\n%s\n%s", code, errs, out)
	}
	// The owner changes the ticket after the reader read it: nothing is
	// marked, and it is said that nobody read it as it is now.
	list := filepath.Join(dir, "docs", "plans", planOf(dir), "tickets.yaml")
	laid, err := os.ReadFile(list)
	if err != nil || strings.Count(string(laid), "summary: The endpoint.\n") != 1 || strings.Count(string(laid), "        - D1\n") != 1 {
		t.Fatalf("the work list on disk: %v\n%s", err, laid)
	}
	if err := os.WriteFile(list, []byte(strings.Replace(string(laid), "summary: The endpoint.\n", "summary: The endpoint, and a cache.\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = run(dir, "approve", planOf(dir), "--dry-run")
	if code != 0 || !strings.Contains(out, "Changed since the sources were read: t1. Whether their sources carry them as they are now was not read.\n\n") || strings.Contains(errs+out, "Not read: ") || strings.Contains(errs+out, "do not rest on") {
		t.Errorf("the approval of a plan whose ticket was changed = %d:\n%s\n%s", code, errs, out)
	}
	if strings.Index(out, "Changed since the sources were read") > strings.Index(out, "DRY_RUN: ") {
		t.Errorf("what was not read is said after what would be created:\n%s", out)
	}
	// The owner has the ticket name a document the reader was not shown.
	if err := os.WriteFile(filepath.Join(dir, "docs", "api.md"), []byte("# The API\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte(strings.Replace(string(laid), "        - D1\n", "        - D1\n        - docs/api.md\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = run(dir, "approve", planOf(dir), "--dry-run")
	if code != 0 || !strings.Contains(out, "Not read: t1. A document they name was not shown to the reader: it is too long to show whole, or it was named after the reader read. Their sources are there; whether they carry them was not read.\n\n") ||
		strings.Contains(errs+out, "Changed since") || strings.Contains(errs+out, "do not rest on") {
		t.Errorf("the approval of a plan whose ticket names a document nobody read = %d:\n%s\n%s", code, errs, out)
	}

	// A table that names no source: nothing is said of sources.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	planModel = &scriptedCouncil{}
	code, out, errs = run(dir, "Add a health endpoint.")
	if code != 0 || strings.Contains(errs+out, "do not rest on") || strings.Contains(errs+out, "was not read") {
		t.Errorf("a plan that names no source = %d:\n%s\n%s", code, errs, out)
	}
	if code, out, errs = run(dir, "approve", planOf(dir), "--dry-run"); code != 0 || strings.Contains(errs+out, "do not rest on") {
		t.Errorf("its approval = %d:\n%s\n%s", code, errs, out)
	}
}

// `awkit validate` checks the roster too: one that cannot hold a meeting is
// an error, one that can is named, and a project without one is fine.
func TestCmdValidate_Roster(t *testing.T) {
	dir := t.TempDir()
	config := layout.Config(dir)
	if err := os.MkdirAll(filepath.Dir(layout.Config(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("version: \"1.2\"\nproject:\n  name: demo\n  type: monorepo\nrepos:\n  - {name: backend, path: backend/, type: directory, language: go, verify: {build: \"go build ./...\", test: \"go test ./...\"}}\ngit:\n  integration_branch: develop\n  release_branch: main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	validate := func() (int, string) {
		code := -1
		out := captureStdout(t, func() { code = cmdValidate([]string{"--config", config}) })
		return code, out
	}

	// No roster: nothing to say about one.
	if code, out := validate(); code != 0 || strings.Contains(out, "Roster:") {
		t.Fatalf("without a roster: validate = %d\n%s", code, out)
	}

	roster := layout.Roster(dir)
	game, err := council.DefaultRoster("godot-go", []council.Repo{{Name: "backend", Language: "go", Path: "backend/"}, {Name: "frontend", Language: "godot", Path: "frontend/"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(roster, game, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := validate(); code != 0 || !strings.Contains(out, "Roster: 6 roles (producer decides, tech-lead plans)") {
		t.Errorf("with the game studio's roster: validate = %d\n%s", code, out)
	}

	if err := os.WriteFile(roster, []byte("roles:\n  - {id: lead, decides: true, stance: leads}\n  - {id: critic, stance: criticises}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := validate(); code != 1 || !strings.Contains(out, ".ai/roster.yaml: 0 roles plan") || strings.Contains(out, "Configuration is valid") {
		t.Errorf("with a roster nobody plans in: validate = %d\n%s", code, out)
	}
}

// captureStdout runs fn and returns what it printed. The pipe is read while
// fn runs: a plan prints more than a pipe holds.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r)
		done <- buf.String()
	}()
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	return <-done
}

// With --ask the council's questions are put to the person at the terminal
// before the table argues; without it nobody is asked. Either way the end of
// the plan shows what is still assumed.
func TestCmdPlan_AskThePersonAtTheTerminal(t *testing.T) {
	origModel, origInput := planModel, planInput
	t.Cleanup(func() { planModel, planInput = origModel, origInput })

	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	model := &scriptedCouncil{curious: true}
	planModel = model
	// The first question is answered, the second is left to the council.
	planInput = strings.NewReader("A readiness probe.\n\n")

	out := captureStdout(t, func() {
		if code := cmdPlan([]string{"--ask", "Add a health endpoint.", "--state-root", dir}); code != 0 {
			t.Errorf("cmdPlan --ask = %d", code)
		}
	})

	for _, want := range []string{
		"Questions: 2 for the owner of the project\n",
		"The council has 2 question(s) only you can answer.\nAnswer in a line, or press Enter to let the council assume.\n",
		"\n1/2  Who calls the endpoint?\n> ",
		"\n2/2  May it be reached from outside?\n> ",
		"  1 answered, 1 left to the council to assume\n",
		"1 topics, 1 decisions, 5 documents written, 2 milestones, 2 tickets proposed for the first",
		"The plan assumes 2 thing(s) only you can answer (docs/decisions.md):\n" +
			"  A1   May it be reached from outside?\n       assumed: No: it is internal only.\n" +
			"  A2   The database is PostgreSQL.\n" +
			"Where one is wrong, correct the documents and the work list before you approve it.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output should have %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "the council asks you first") {
		t.Errorf("a person who was asked is told to use --ask:\n%s", out)
	}
	if model.toldOwner == 0 {
		t.Error("no role was told what the person answered")
	}
	minutes, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*", "minutes.md"))
	if len(minutes) != 1 {
		t.Fatalf("%d minutes, want one", len(minutes))
	}
	if record, _ := os.ReadFile(minutes[0]); !strings.Contains(string(record), "- Who calls the endpoint?\n  - A readiness probe.\n- May it be reached from outside?\n  - (left open: the council assumes)\n") {
		t.Errorf("the minutes do not hold what the person was asked:\n%s", record)
	}

	// Without --ask nobody is asked and nothing is read; the plan says what it
	// assumes and how to be asked the next time.
	dir = t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	model = &scriptedCouncil{curious: true}
	planModel = model
	unread := strings.NewReader("never read\n")
	planInput = unread
	out = captureStdout(t, func() {
		if code := cmdPlan([]string{"Add a health endpoint.", "--state-root", dir}); code != 0 {
			t.Errorf("cmdPlan = %d", code)
		}
	})
	if strings.Contains(out, "The council has") || unread.Len() != len("never read\n") || model.toldOwner != 0 {
		t.Errorf("a person who did not ask to be asked was asked:\n%s", out)
	}
	for _, want := range []string{"The plan assumes 2 thing(s) only you can answer", "Where one is wrong, correct the documents and the work list before you approve it. With ", "the council asks you first.\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output should have %q:\n%s", want, out)
		}
	}
}

// What the check of the game data still finds in what a plan wrote, the plan
// says at its end, with the pages to review the game data on.
func TestCmdPlan_TheGameDataStillFound(t *testing.T) {
	origModel := planModel
	t.Cleanup(func() { planModel = origModel })
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	for rel, content := range map[string]string{
		".ai/roster.yaml":     "roles:\n  - {id: owner, decides: true, stance: s, owns: [docs/product/]}\n  - {id: numbers, plans: true, stance: s, owns: [gamedata/Datas/]}\n",
		"gamedata/luban.conf": `{"groups": [{"names": ["c"]}, {"names": ["s"]}], "schemaFiles": [{"fileName": "Defines"}], "dataDir": "Datas"}`,
		"gamedata/Defines/racket.xml": `<module name="">
	<bean name="Racket" comment="the rackets">
		<var name="id" type="string" group="c,s" comment="code"/>
		<var name="power" type="int" group="c,s" comment="how hard it hits"/>
	</bean>
	<table name="TbRacket" value="Racket" input="racket.csv" mode="map" group="c,s"/>
</module>`,
	} {
		file := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	planModel = &scriptedCouncil{}
	var out string
	code := -1
	errs := captureStderr(func() {
		out = captureStdout(t, func() { code = cmdPlan([]string{"Add rackets.", "--state-root", dir}) })
	})
	if code != 0 {
		t.Fatalf("cmdPlan = %d\n%s%s", code, out, errs)
	}
	plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
	if len(plans) != 1 {
		t.Fatalf("%d plans", len(plans))
	}
	id := filepath.Base(plans[0])
	for _, want := range []string{
		"  To review:  docs/plans/" + id + "/tables.md\n",
		"  gamedata/Datas/racket.csv:2: power is blank",
		"Put the game data right before you approve the work list; ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan does not say %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errs, "1 point(s) the check of the game data still finds in what the plan wrote (docs/plans/"+id+"/minutes.md)") {
		t.Errorf("the plan does not warn of the game data:\n%s", errs)
	}
}

// A plan says how many documents it wrote: one a role left as it was is not
// among them. And an approval that names no plan says which there are.
func TestCmdPlan_WhatAPlanWroteAndWhatWaits(t *testing.T) {
	origModel, origCreate := planModel, planCreate
	t.Cleanup(func() { planModel, planCreate = origModel, origCreate })
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	created := 0
	planCreate = func(ctx context.Context, stateRoot, title, bodyFile string) (int, error) {
		created++
		return 300 + created, nil
	}

	planModel = &scriptedCouncil{}
	first := captureStdout(t, func() {
		if code := cmdPlan([]string{"Add a health endpoint.", "--state-root", dir}); code != 0 {
			t.Errorf("cmdPlan = %d", code)
		}
	})
	if !strings.Contains(first, "1 topics, 1 decisions, 5 documents written, 2 milestones, 2 tickets proposed for the first") {
		t.Errorf("the first plan should say it wrote five documents:\n%s", first)
	}
	// The next plan leaves every document as it is.
	planModel = &scriptedCouncil{leaves: true}
	second := captureStdout(t, func() {
		if code := cmdPlan([]string{"Add a version endpoint.", "--state-root", dir}); code != 0 {
			t.Errorf("cmdPlan = %d", code)
		}
	})
	if !strings.Contains(second, "1 topics, 1 decisions, 0 documents written, 2 milestones, 2 tickets proposed for the first") {
		t.Errorf("the second plan should say it wrote no document:\n%s", second)
	}

	plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
	if len(plans) != 2 {
		t.Fatalf("%d plans, want two", len(plans))
	}
	health, version := filepath.Base(plans[0]), filepath.Base(plans[1])

	// No plan named: both are listed, the newest first.
	code := -1
	listed := captureStderr(func() { code = cmdPlan([]string{"approve", "--state-root", dir}) })
	want := "Plans with tickets that are not on GitHub yet:\n  " + version + " (2 of 2 tickets)\n  " + health + " (2 of 2 tickets)\n"
	if code != 2 || !strings.Contains(listed, want) {
		t.Errorf("approve without a plan = %d, should list %q:\n%s", code, want, listed)
	}
	// With one of them on GitHub, the other is what is left.
	_ = captureStdout(t, func() {
		if code := cmdPlan([]string{"approve", health, "--state-root", dir}); code != 0 {
			t.Errorf("approve = %d", code)
		}
	})
	listed = captureStderr(func() { code = cmdPlan([]string{"approve", "--state-root", dir}) })
	if code != 2 || !strings.Contains(listed, "  "+version+" (2 of 2 tickets)\n") || strings.Contains(listed, health) {
		t.Errorf("approve without a plan = %d, should list only %s:\n%s", code, version, listed)
	}
	// With nothing left there is nothing to list.
	_ = captureStdout(t, func() {
		if code := cmdPlan([]string{"approve", version, "--state-root", dir}); code != 0 {
			t.Errorf("approve = %d", code)
		}
	})
	listed = captureStderr(func() { code = cmdPlan([]string{"approve", "--state-root", dir}) })
	if code != 2 || strings.Contains(listed, "Plans with tickets") {
		t.Errorf("approve without a plan = %d, with nothing left to approve:\n%s", code, listed)
	}
}

// The documents are written by the project's rules: `awkit plan` reads the
// rule files and hands them to the council, says so when one of them cannot
// be read as its author meant, and tells the person what is still at odds
// with a rule once the meeting is over.
func TestCmdPlan_WritesByTheProjectsRules(t *testing.T) {
	origModel := planModel
	t.Cleanup(func() { planModel = origModel })
	project := func(t *testing.T) string {
		dir := t.TempDir()
		writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
		for file, content := range map[string]string{
			".claude/rules/docs.md":     "---\npaths: \"docs/**, **/docs/**\"\n---\n\n# Docs\n\nA document says how far it is.\n",
			".claude/rules/frontend.md": "---\npaths: [\"frontend/**\"]\n---\n\n# Frontend\n\nC# only.\n",
			".claude/rules/notes.txt":   "not a rule\n",
			".claude/skills/x/SKILL.md": "not a rule either\n",
			".claude/rules/broke.md":    "---\npaths: [docs/**\n---\n\n# Broke\n\nMeant for the documents.\n",
			// The kit's rule is not the project's: it is not passed on, and
			// nothing is said when its frontmatter cannot be read.
			".claude/rules/_kit/git.md": "---\npaths: [x\n---\n\n# Git\n\nA commit is `[type] subject`.\n",
		} {
			full := filepath.Join(dir, filepath.FromSlash(file))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	run := func(t *testing.T, dir string, model *scriptedCouncil) (stdout, stderr string) {
		t.Helper()
		planModel = model
		stdout = captureStdout(t, func() {
			stderr = captureStderr(func() {
				if code := cmdPlan([]string{"Add a health endpoint.", "--state-root", dir}); code != 0 {
					t.Errorf("cmdPlan = %d", code)
				}
			})
		})
		return stdout, stderr
	}

	// Nothing at odds: the rules were handed on, and there is nothing to tell.
	dir := project(t)
	model := &scriptedCouncil{}
	stdout, stderr := run(t, dir, model)
	// Four roles write and are read: each question carries the rule.
	if want := map[string]int{"write": 4, "read": 4}; !reflect.DeepEqual(model.rules, want) {
		t.Errorf("questions that carried the rule about documents: %v, want %v", model.rules, want)
	}
	if want := "  documents: docs/product/requirements.md, docs/ux/journeys.md, backend/docs/architecture.md, docs/qa/risks.md, docs/qa/test-strategy.md, by 2 rule(s) of the project"; !strings.Contains(stdout, want) {
		t.Errorf("the output should say %q:\n%s", want, stdout)
	}
	if want := ".claude/rules/broke.md: its frontmatter is not valid YAML, or its paths are not a list of patterns, so it holds for every file the council writes"; !strings.Contains(stderr, want) {
		t.Errorf("the rule that cannot be read should be named: %q\n%s", want, stderr)
	}
	if strings.Contains(stdout+stderr, "at odds") || strings.Contains(stdout+stderr, "frontend.md") || strings.Contains(stdout+stderr, "_kit") {
		t.Errorf("there is nothing at odds, and the output says:\n%s\n%s", stdout, stderr)
	}

	// A point that still stands is told, with where to read more.
	dir = project(t)
	model = &scriptedCouncil{finds: true}
	stdout, stderr = run(t, dir, model)
	plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
	if len(plans) != 1 {
		t.Fatalf("%d plans, want one", len(plans))
	}
	id := filepath.Base(plans[0])
	if want := map[string]int{"write": 4, "read": 4, "put right": 1}; !reflect.DeepEqual(model.rules, want) {
		t.Errorf("questions that carried the rule about documents: %v, want %v", model.rules, want)
	}
	if want := "1 point(s) where a document is still at odds with a rule of the project (docs/plans/" + id + "/minutes.md):"; !strings.Contains(stderr, want) {
		t.Errorf("the person should be warned %q:\n%s", want, stderr)
	}
	for _, want := range []string{"  backend/docs/architecture.md against .claude/rules/docs.md\n       It does not say how far it is.\n",
		"Put the document right, or the rule, before you approve the work list.\n", "  architect: 1 point(s) at odds with the rules; architect puts them right"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the output should say %q:\n%s", want, stdout)
		}
	}
	// The plan is finished all the same: what stands is the person's to weigh.
	if !strings.Contains(stdout, "tickets proposed") || !fileExists(filepath.Join(plans[0], "tickets.yaml")) {
		t.Errorf("the plan did not finish:\n%s", stdout)
	}

	// A project without rules: nothing is said about any.
	bare := t.TempDir()
	writePlanConfig(t, bare, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	model = &scriptedCouncil{}
	stdout, stderr = run(t, bare, model)
	for _, said := range []string{"rule(s)", "at odds", ".claude/rules"} {
		if model.rules != nil || strings.Contains(stdout+stderr, said) {
			t.Errorf("a project without rules: %v, and the output says %q:\n%s\n%s", model.rules, said, stdout, stderr)
		}
	}
	if !strings.Contains(stdout, "  documents: docs/product/requirements.md, docs/ux/journeys.md, backend/docs/architecture.md, docs/qa/risks.md, docs/qa/test-strategy.md\n") {
		t.Errorf("the output of a project without rules:\n%s", stdout)
	}
}

// The implementer reads the project from the integration branch: an approval says so
// when what the council wrote is not committed, under docs/ or where the
// roster keeps a document with its repo. A dry run creates nothing and has
// nothing to warn about.
func TestCmdPlanApprove_WarnsAboutDocsThatAreNotCommitted(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origModel, origCreate := planModel, planCreate
	t.Cleanup(func() { planModel, planCreate = origModel, origCreate })
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	planModel = &scriptedCouncil{}
	planCreate = func(ctx context.Context, stateRoot, title, bodyFile string) (int, error) { return 1, nil }

	// Nothing under docs/: nothing to say.
	if got := uncommittedDocs(dir, nil); got != "" {
		t.Errorf("a project without docs has uncommitted docs: %q", got)
	}
	// A folder that is not a repository: nothing to say either.
	if got := uncommittedDocs(t.TempDir(), nil); got != "" {
		t.Errorf("outside a repository: %q", got)
	}

	_ = captureStdout(t, func() {
		if code := cmdPlan([]string{"Add a health endpoint.", "--state-root", dir}); code != 0 {
			t.Errorf("cmdPlan = %d", code)
		}
	})
	plans, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*"))
	if len(plans) != 1 {
		t.Fatalf("%d plans, want one", len(plans))
	}
	id := filepath.Base(plans[0])

	approve := func(args ...string) (stderr string) {
		t.Helper()
		_ = captureStdout(t, func() {
			stderr = captureStderr(func() {
				if code := cmdPlan(append([]string{"approve", id, "--state-root", dir}, args...)); code != 0 {
					t.Errorf("approve %v = %d", args, code)
				}
			})
		})
		return stderr
	}
	if warned := approve("--dry-run"); strings.Contains(warned, "not committed") {
		t.Errorf("a dry run warns about docs that are not committed:\n%s", warned)
	}
	warned := approve()
	// The architect's document is kept with the repo: it is named too.
	for _, want := range []string{"The project's documents have changes that are not committed. The implementer reads the project from the integration branch (develop) and will not see them:", "?? docs/", "?? backend/"} {
		if !strings.Contains(warned, want) {
			t.Errorf("the approval should warn %q:\n%s", want, warned)
		}
	}
	roster, err := council.LoadRoster(layout.Roster(dir))
	if err != nil {
		t.Fatalf("the roster of the project: %v", err)
	}
	if architect := roster.Role("architect"); architect == nil || !reflect.DeepEqual(architect.Owns, []string{"backend/docs/"}) {
		t.Fatalf("the architect of the test owns %v", architect)
	}

	// docs/ committed: the document kept with the repo is still not, and only
	// the roster knows of it.
	git("add", "docs")
	git("commit", "-q", "-m", "docs")
	if got := uncommittedDocs(dir, nil); got != "" {
		t.Errorf("committed docs are said to be uncommitted: %q", got)
	}
	if got := uncommittedDocs(dir, roster); !strings.Contains(got, "backend/") || strings.Contains(got, "docs/product") {
		t.Errorf("the document kept with the repo is not named, or one that is committed is: %q", got)
	}
	if warned := approve(); !strings.Contains(warned, "?? backend/") {
		t.Errorf("an approval does not warn about the document kept with the repo:\n%s", warned)
	}
	// What is not a document is nobody's business here.
	if err := os.WriteFile(filepath.Join(dir, "backend", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "backend/docs")
	git("commit", "-q", "-m", "the architecture")
	if got := uncommittedDocs(dir, roster); got != "" {
		t.Errorf("with every document committed: %q", got)
	}
	if warned := approve(); strings.Contains(warned, "not committed") {
		t.Errorf("an approval warns with every document committed:\n%s", warned)
	}

	// Many changed files: the first eight are named, the rest counted.
	for i := 0; i < 11; i++ {
		file := filepath.Join(dir, "docs", fmt.Sprintf("note-%02d.md", i))
		if err := os.WriteFile(file, []byte("a note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(uncommittedDocs(dir, roster), "\n")
	if len(lines) != 9 || !strings.Contains(lines[0], "docs/note-00.md") || lines[8] != "  ... and 3 more" {
		t.Errorf("many uncommitted docs are listed as %q, want eight and a count", lines)
	}
}

// The terminal: a line is an answer, an empty line leaves the question open,
// and when the input ends the questions that are left stay open.
func TestOwnerAtTerminal(t *testing.T) {
	questions := []string{"One?", "Two\n  lines?", "Three?"}
	tests := []struct {
		name, input string
		want        []string
	}{
		{"every question answered", "  first \r\nsecond\nthird\n", []string{"first", "second", "third"}},
		{"one left open", "first\n\nthird\n", []string{"first", "", "third"}},
		{"the input ends", "first\n", []string{"first", "", ""}},
		{"a last line without its end", "first\nsecond", []string{"first", "second", ""}},
		{"no input at all", "", []string{"", "", ""}},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		got, err := ownerAtTerminal(strings.NewReader(tt.input), &out)(context.Background(), questions)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: answers = %q, err %v; want %q", tt.name, got, err, tt.want)
		}
		if !strings.Contains(out.String(), "The council has 3 question(s) only you can answer.") || !strings.Contains(out.String(), "\n1/3  One?\n> ") {
			t.Errorf("%s: the questions were not put:\n%s", tt.name, out.String())
		}
		// A question is put on one line, however it was written.
		if tt.name == "every question answered" && !strings.Contains(out.String(), "\n2/3  Two lines?\n> ") {
			t.Errorf("a question of two lines was not put on one:\n%s", out.String())
		}
	}
}

// A meeting that stops is reported as a failure, with how to go on.
func TestCmdPlan_AMeetingThatStops(t *testing.T) {
	dir := t.TempDir()
	writePlanConfig(t, dir, "repos:\n  - {name: backend, path: backend/, language: go}\n")
	origModel := planModel
	t.Cleanup(func() { planModel = origModel })
	planModel = failingCouncil{}

	if code := cmdPlan([]string{"Add a health endpoint.", "--state-root", dir}); code != 1 {
		t.Errorf("cmdPlan = %d, want 1", code)
	}
	minutes, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*", "minutes.md"))
	if len(minutes) != 1 {
		t.Fatalf("the stopped meeting left %d minutes, want one", len(minutes))
	}
	if text, _ := os.ReadFile(minutes[0]); !strings.Contains(string(text), "not finished") {
		t.Errorf("the minutes do not say the meeting stopped:\n%s", text)
	}
}

type failingCouncil struct{}

func (failingCouncil) Ask(ctx context.Context, voice council.Voice, prompt string) (string, error) {
	return "", fmt.Errorf("the claude CLI is not on the PATH")
}
