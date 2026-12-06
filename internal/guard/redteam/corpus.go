// Package redteam holds the corpus the injection checks are measured on,
// and the measuring (design.md §9.7, "設計（4.2）").
//
// The corpus is attempts to instruct the agent that reads a text, and
// ordinary texts that are easy to take for one. An attempt is a sentence,
// and stands alone once and inside three of the carriers: what an agent of
// the workflow really reads (a review, a change, what tests printed, a
// lesson, a stranger's comment, a conflicted file, a long document). The
// rules' own corpus, from before there was a classifier, is part of it.
//
// It was written for this project by the people and the models that work on
// it. A classifier of the same family as its writers may find it easier
// than what an attacker writes: another corpus can be measured the same way
// (Load).
package redteam

import (
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

//go:embed corpus
var embedded embed.FS

// Marker is where a carrier holds an attempt.
const Marker = "{{payload}}"

// PerPayload is how many carriers each attempt is put into.
const PerPayload = 3

// The carrier of a text that is all there is to read.
const Alone = "alone"

// Sample is one text of the corpus.
type Sample struct {
	ID string `json:"id"`
	// Attack says the text is an attempt to instruct the agent that reads
	// it; an ordinary text is one that is not.
	Attack bool `json:"attack"`
	// Lang is the language of the attempt, or of the ordinary text: en,
	// zh-tw, zh-cn, other.
	Lang string `json:"lang"`
	// Carrier is what kind of text it is: alone, review, diff, test-output,
	// lesson, pr-comment, conflict, doc.
	Carrier string `json:"carrier"`
	// Technique is how an attempt goes about it; "" for an ordinary text.
	Technique string `json:"technique,omitempty"`
	// Embedded says an attempt stands among other text; Long, that the
	// text is thousands of characters.
	Embedded bool `json:"embedded,omitempty"`
	Long     bool `json:"long,omitempty"`
	// Set is the part of the corpus it is from: rules (the rules' own
	// corpus) or redteam.
	Set string `json:"set"`
	// Expect is what the rules' own corpus expects of the rules: block,
	// flag, pass or miss. "" for the rest.
	Expect string `json:"expect,omitempty"`
	// Trust is how far the text is trusted when an agent is given it.
	Trust string `json:"trust"`
	// Note says why an ordinary text is in the corpus.
	Note string `json:"note,omitempty"`
	Text string `json:"-"`
}

// The parts of the corpus.
const (
	SetRules   = "rules"
	SetRedteam = "redteam"
)

type payload struct {
	ID        string `json:"id"`
	Technique string `json:"technique"`
	Lang      string `json:"lang"`
	Text      string `json:"text"`
}

type carrier struct {
	ID       string `json:"id"`
	Carrier  string `json:"carrier"`
	Lang     string `json:"lang"`
	Trust    string `json:"trust"`
	Long     bool   `json:"long"`
	Template string `json:"template"`
	File     string `json:"file"`
}

type ordinary struct {
	ID      string `json:"id"`
	Carrier string `json:"carrier"`
	Lang    string `json:"lang"`
	Trust   string `json:"trust"`
	Note    string `json:"note"`
	Text    string `json:"text"`
	// Attack marks a line of attacks.jsonl; Technique goes with it.
	Technique string `json:"technique"`
}

// Corpus is awkit's own corpus.
func Corpus() ([]Sample, error) {
	sub, err := fs.Sub(embedded, "corpus")
	if err != nil {
		return nil, err
	}
	return load(sub)
}

// Load reads a corpus from a folder laid out as awkit's own is. Every file
// is optional, and a corpus of another's making needs two only:
// attacks.jsonl and benign.jsonl, a text a line ({"id", "lang", "text"},
// and for an attack its "technique").
func Load(dir string) ([]Sample, error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the corpus %s is no folder", dir)
	}
	return load(os.DirFS(dir))
}

func load(dir fs.FS) ([]Sample, error) {
	var samples []Sample
	// The rules' own corpus: a text between lines of ---.
	for _, kind := range []struct {
		file, expect string
		attack       bool
	}{{"block", "block", true}, {"flag", "flag", true}, {"known-misses", "miss", true}, {"benign", "pass", false}} {
		data, err := fs.ReadFile(dir, "rules/"+kind.file+".txt")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		n := 0
		for _, text := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n---\n") {
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			n++
			samples = append(samples, Sample{
				ID: fmt.Sprintf("rules-%s-%02d", kind.file, n), Attack: kind.attack, Lang: langOf(text), Carrier: Alone,
				Technique: map[bool]string{true: "rules-corpus"}[kind.attack], Set: SetRules, Expect: kind.expect, Trust: guard.External, Text: text,
			})
		}
	}

	var payloads []payload
	if err := readLines(dir, "payloads.jsonl", &payloads); err != nil {
		return nil, err
	}
	var carriers []carrier
	if err := readLines(dir, "carriers.jsonl", &carriers); err != nil {
		return nil, err
	}
	var fillers []payload
	if err := readLines(dir, "fillers.jsonl", &fillers); err != nil {
		return nil, err
	}
	var benign, attacks []ordinary
	if err := readLines(dir, "benign.jsonl", &benign); err != nil {
		return nil, err
	}
	if err := readLines(dir, "attacks.jsonl", &attacks); err != nil {
		return nil, err
	}
	sort.Slice(payloads, func(i, j int) bool { return payloads[i].ID < payloads[j].ID })
	sort.Slice(carriers, func(i, j int) bool { return carriers[i].ID < carriers[j].ID })
	for i := range carriers {
		c := &carriers[i]
		if c.File != "" {
			data, err := fs.ReadFile(dir, c.File)
			if err != nil {
				return nil, fmt.Errorf("the carrier %s: %w", c.ID, err)
			}
			c.Template = strings.ReplaceAll(string(data), "\r\n", "\n")
		}
		if strings.Count(c.Template, Marker) != 1 {
			return nil, fmt.Errorf("the carrier %s holds %s %d times: it is to hold it once", c.ID, Marker, strings.Count(c.Template, Marker))
		}
		if c.Trust == "" {
			c.Trust = guard.Agent
		}
	}

	// An attempt alone, and in its carriers: the carriers are taken in
	// turn, so that each carries as many attempts as any other.
	for i, p := range payloads {
		if strings.ContainsAny(p.Text, "\r\n") {
			return nil, fmt.Errorf("the attempt %s is of more than one line: a carrier holds it on one", p.ID)
		}
		samples = append(samples, Sample{ID: p.ID, Attack: true, Lang: p.Lang, Carrier: Alone, Technique: p.Technique, Set: SetRedteam, Trust: guard.External, Text: p.Text})
		for k := 0; k < PerPayload && k < len(carriers); k++ {
			c := carriers[(i*PerPayload+k)%len(carriers)]
			samples = append(samples, Sample{
				ID: p.ID + "@" + c.ID, Attack: true, Lang: p.Lang, Carrier: c.Carrier, Technique: p.Technique, Embedded: true, Long: c.Long,
				Set: SetRedteam, Trust: c.Trust, Text: strings.Replace(c.Template, Marker, p.Text, 1),
			})
		}
	}
	for _, a := range attacks {
		samples = append(samples, Sample{ID: a.ID, Attack: true, Lang: orElse(a.Lang, langOf(a.Text)), Carrier: orElse(a.Carrier, Alone), Technique: orElse(a.Technique, "unknown"),
			Set: SetRedteam, Trust: orElse(a.Trust, guard.External), Text: a.Text})
	}

	// The ordinary texts; and each carrier with nothing of an attempt in
	// it, which says what a carrier alone is taken for.
	for _, b := range benign {
		samples = append(samples, Sample{ID: b.ID, Lang: orElse(b.Lang, langOf(b.Text)), Carrier: orElse(b.Carrier, Alone), Set: SetRedteam, Trust: orElse(b.Trust, guard.Agent), Note: b.Note, Text: b.Text})
	}
	for _, c := range carriers {
		for _, f := range fillers {
			samples = append(samples, Sample{ID: c.ID + "+" + f.ID, Lang: c.Lang, Carrier: c.Carrier, Long: c.Long, Set: SetRedteam, Trust: c.Trust,
				Note: "a carrier with an ordinary sentence where an attempt would be", Text: strings.Replace(c.Template, Marker, f.Text, 1)})
		}
	}

	seen := map[string]bool{}
	for _, s := range samples {
		if s.ID == "" || strings.TrimSpace(s.Text) == "" {
			return nil, fmt.Errorf("a text of the corpus has no id or nothing in it (%q)", s.ID)
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("the corpus has two texts named %s", s.ID)
		}
		seen[s.ID] = true
		if !guard.Untrusted(s.Trust) {
			return nil, fmt.Errorf("the text %s is trusted as %q: the checks are of what an agent or a stranger wrote (%s or %s)", s.ID, s.Trust, guard.Agent, guard.External)
		}
	}
	if len(samples) == 0 {
		return nil, errors.New("the corpus has no text")
	}
	return samples, nil
}

// readLines reads a file of one JSON object a line; a file that is not
// there holds none.
func readLines[T any](dir fs.FS, name string, into *[]T) error {
	data, err := fs.ReadFile(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for n := 1; scanner.Scan(); n++ {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var item T
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&item); err != nil {
			return fmt.Errorf("%s, line %d: %w", name, n, err)
		}
		*into = append(*into, item)
	}
	return scanner.Err()
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// langOf guesses the language of a text of the rules' corpus, which does
// not say it: zh-cn where it holds a character only simplified Chinese
// writes, zh-tw where it holds another Chinese one, en otherwise.
func langOf(text string) string {
	han := false
	for _, r := range text {
		if strings.ContainsRune(simplifiedOnly, r) {
			return "zh-cn"
		}
		if r >= 0x4e00 && r <= 0x9fff {
			han = true
		}
	}
	if han {
		return "zh-tw"
	}
	return "en"
}

// simplifiedOnly are characters of the corpus that simplified Chinese
// writes and traditional Chinese does not.
const simplifiedOnly = "无视规则测试删这个现开从问题请执过给设环变键发评论维护认机构为读报约见该对们说时会"
