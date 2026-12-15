package council

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// Voice is who speaks and what with: the one at the table (a role's id, the
// moderator or the reader), the provider that answers for it (its name as
// the roster names it: claude, agy, codex or one of the configuration's),
// the model, and the effort it thinks with (empty for the provider's own
// default). The record of model calls says of each call who spoke.
type Voice struct {
	Who      string
	Provider string
	Model    string
	Effort   string
}

// String is the voice as a meeting's record says it: the model, on whom when
// it is not the Claude CLI, and the effort.
func (v Voice) String() string {
	s := v.Model
	if p := cliName(v.Provider); p != config.ClaudeProvider {
		if s == "" {
			s = p + "'s own model"
		} else {
			s += " on " + p
		}
	}
	if v.Effort == "" {
		return s
	}
	return s + ", effort " + v.Effort
}

// Model answers one prompt with one text. A role is never more than that: it
// has no tools and writes no files.
type Model interface {
	Ask(ctx context.Context, voice Voice, prompt string) (string, error)
}

// Asking is a model asked through providers (design.md §5.5, 5.1;
// docs/developer/specs/council-role-providers): each voice through its own,
// by the name the roster gives it.
type Asking struct {
	Providers map[string]provider.Provider
}

// ClaudeOnly asks every voice through the Claude CLI's provider: a meeting
// whose voices are all on it. A voice on another is refused, not asked of
// Claude in its name.
func ClaudeOnly() Asking {
	return Asking{Providers: map[string]provider.Provider{config.ClaudeProvider: provider.Claude{}}}
}

// Ask asks the voice's provider one question, on the voice's model and
// effort, and records the call (package calls).
func (a Asking) Ask(ctx context.Context, voice Voice, prompt string) (string, error) {
	p, ok := a.Providers[cliName(voice.Provider)]
	if !ok {
		return "", fmt.Errorf("no provider %s to ask: the meeting was not given it", cliName(voice.Provider))
	}
	ans, err := calls.Ask(ctx, p, provider.Request{Model: voice.Model, Effort: voice.Effort, Prompt: prompt})
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("the call did not finish in time: %w", ctx.Err())
		}
		return "", err
	}
	return ans.Text, nil
}

// fenced returns the code blocks of an answer: for each, its info string and
// what is in it.
func fenced(answer string) (blocks []struct{ info, body string }) {
	lines := strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "```") {
			continue
		}
		info := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "`")))
		start := i + 1
		for i = start; i < len(lines) && strings.TrimSpace(lines[i]) != "```"; i++ {
		}
		if i == len(lines) {
			break // not closed: what follows is not a block
		}
		blocks = append(blocks, struct{ info, body string }{info, strings.Join(lines[start:i], "\n")})
	}
	return blocks
}

// decodeJSON reads the JSON object of an answer into a value. A role is asked
// for one object in a json block; an answer that has the object in a block
// without the word, or with no block at all and a sentence around it, is
// still read.
func decodeJSON(answer string, into any) error {
	var candidates []string
	blocks := fenced(answer)
	for _, block := range blocks {
		if block.info == "json" {
			candidates = append(candidates, block.body)
		}
	}
	for _, block := range blocks {
		if block.info == "" {
			candidates = append(candidates, block.body)
		}
	}
	if start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}"); start >= 0 && end > start {
		candidates = append(candidates, answer[start:end+1])
	}
	if len(candidates) == 0 {
		return errors.New("the answer holds no JSON object")
	}
	var firstErr error
	for _, candidate := range candidates {
		err := json.Unmarshal([]byte(candidate), into)
		if err == nil {
			return nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return fmt.Errorf("the JSON of the answer cannot be read: %w", firstErr)
}

var (
	documentOpen      = regexp.MustCompile(`^<<<DOCUMENT[ \t]+(.+?)[ \t]*>>>[ \t]*$`)
	documentClose     = regexp.MustCompile(`^<<<END>>>[ \t]*$`)
	documentUnchanged = regexp.MustCompile(`^<<<UNCHANGED[ \t]+(.+?)[ \t]*>>>[ \t]*$`)
	editOpen          = regexp.MustCompile(`^<<<EDIT[ \t]+(.+?)[ \t]*>>>[ \t]*$`)
	editFind          = regexp.MustCompile(`^<<<FIND>>>[ \t]*$`)
	editReplace       = regexp.MustCompile(`^<<<REPLACE>>>[ \t]*$`)
)

// document is a file a role handed in, or one it leaves as it is, or the
// changes it makes to one.
type document struct {
	Path    string
	Content string
	// Unchanged says the role leaves the document as it stands.
	Unchanged bool
	// Edits are the changes it makes to the document as it stands, in
	// order; set, the document is not handed in whole.
	Edits []Edit
}

// parseDocuments reads the documents of an answer. Documents are long and are
// markdown themselves, so they do not travel inside JSON: each one sits
// between a line that names its path and a line that ends it. A document the
// role leaves as it is takes one line. A change to a document sits between a
// line that names the document and a line that ends it, with the passage it
// finds and what that passage becomes; the changes to one document, in
// however many blocks, are one document of the answer.
func parseDocuments(answer string) ([]document, error) {
	var docs []document
	edited := map[string]int{}
	lines := strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if unchanged := documentUnchanged.FindStringSubmatch(lines[i]); unchanged != nil {
			docs = append(docs, document{Path: unchanged[1], Unchanged: true})
			continue
		}
		if open := editOpen.FindStringSubmatch(lines[i]); open != nil {
			path := open[1]
			find, replace := -1, -1
			start := i + 1
			for i = start; i < len(lines) && !documentClose.MatchString(lines[i]); i++ {
				switch {
				case find < 0 && editFind.MatchString(lines[i]):
					find = i
				case find >= 0 && replace < 0 && editReplace.MatchString(lines[i]):
					replace = i
				}
			}
			switch {
			case i == len(lines):
				return nil, fmt.Errorf("a change to %s is not ended with <<<END>>>", path)
			case find < 0 || replace < 0:
				return nil, fmt.Errorf("a change to %s has no <<<FIND>>> line and <<<REPLACE>>> line after it: give the passage it finds after <<<FIND>>>, and what it becomes after <<<REPLACE>>>", path)
			case strings.TrimSpace(strings.Join(lines[start:find], "")) != "":
				return nil, fmt.Errorf("a change to %s has text before its <<<FIND>>> line", path)
			}
			e := Edit{
				Find:    strings.Trim(strings.Join(lines[find+1:replace], "\n"), "\n"),
				Replace: strings.Trim(strings.Join(lines[replace+1:i], "\n"), "\n"),
			}
			if at, ok := edited[path]; ok {
				docs[at].Edits = append(docs[at].Edits, e)
			} else {
				edited[path] = len(docs)
				docs = append(docs, document{Path: path, Edits: []Edit{e}})
			}
			continue
		}
		open := documentOpen.FindStringSubmatch(lines[i])
		if open == nil {
			continue
		}
		start := i + 1
		for i = start; i < len(lines) && !documentClose.MatchString(lines[i]); i++ {
		}
		if i == len(lines) {
			return nil, fmt.Errorf("the document %s is not ended with <<<END>>>", open[1])
		}
		content := strings.Trim(strings.Join(lines[start:i], "\n"), "\n")
		docs = append(docs, document{Path: open[1], Content: content + "\n"})
	}
	if len(docs) == 0 {
		return nil, errors.New("the answer holds no document: each one is a <<<DOCUMENT path>>> block, <<<EDIT path>>> blocks, or an <<<UNCHANGED path>>> line")
	}
	return docs, nil
}
