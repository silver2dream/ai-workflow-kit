package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Allowing a piece (design.md §9.8, "設計（4.5）"): an owner who reads a
// piece of what an agent was to read, which the injection rules or the
// classifier stopped, and finds it fine, allows that piece. The same content
// is then let through wherever it comes again: the rules still say what they
// found, as a flag; the classifier is not asked; and the piece is given to
// the agent as data all the same, under the trust its source has. A piece
// is known by its content alone (Digest): one character changed is another
// piece, and is checked as any is.

// AllowedRule is the rule of the verdict that says a piece was given to an
// agent because its owner allowed it.
const AllowedRule = "allowed/1"

// AllowedDir is where the pieces a project's owner allowed are kept: a file
// each, named by the piece's digest. A file of its own each is what lets
// the workbench, the terminal and a run allow, take back and read them at
// once without one undoing another.
const AllowedDir = layout.StateDir + "/guard/allowed"

// Where an allowance was given.
const (
	AllowedByWorkbench = "workbench"
	AllowedByTerminal  = "terminal"
)

// Digest names a text by its content: its sha256, in hex.
func Digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// digestPattern is a digest as Digest writes it.
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Allowable says whether its owner may allow the piece of a verdict: what
// the injection rules or the classifier stopped of what an agent was to
// read, named by its digest. A credential, a change's policy and what is
// written to GitHub are no one's to allow.
func Allowable(v Verdict) bool {
	return v.Result == Block && v.Stage == StageInput && digestPattern.MatchString(v.Digest) &&
		(strings.HasPrefix(v.Rule, RulesVersion+"#") || strings.HasPrefix(v.Rule, ClassifierRule))
}

// Allowance is an owner's leave to give agents a piece the guard stopped.
type Allowance struct {
	Digest string `json:"digest"`
	// Rule, Source, Issue and Evidence are of the verdict it was allowed
	// from: what had stopped it, where it came from, what matched.
	Rule     string    `json:"rule"`
	Source   string    `json:"source,omitempty"`
	Issue    int       `json:"issue,omitempty"`
	Evidence string    `json:"evidence,omitempty"`
	At       time.Time `json:"at"`
	// By is where it was given: AllowedByWorkbench or AllowedByTerminal.
	By string `json:"by"`
}

// Allowed are the pieces a project's owner allowed.
type Allowed struct{ dir string }

// OpenAllowed is the pieces the owner of the project at root allowed.
func OpenAllowed(root string) Allowed {
	return Allowed{dir: filepath.Join(root, filepath.FromSlash(AllowedDir))}
}

func (a Allowed) path(digest string) string { return filepath.Join(a.dir, digest+".json") }

// Of says whether the piece of a digest was allowed, and how. What cannot
// be read is no leave: the piece is checked as any is.
func (a Allowed) Of(digest string) (Allowance, bool) {
	if !digestPattern.MatchString(digest) {
		return Allowance{}, false
	}
	data, err := os.ReadFile(a.path(digest))
	if err != nil {
		return Allowance{}, false
	}
	var al Allowance
	if json.Unmarshal(data, &al) != nil || al.Digest != digest {
		return Allowance{}, false
	}
	return al, true
}

// Allow keeps the owner's leave for the piece of a verdict, which must be
// Allowable; issue is the ticket it was stopped for. A piece allowed already
// keeps its first leave.
func (a Allowed) Allow(v Verdict, issue int, by string, at time.Time) (Allowance, error) {
	if !Allowable(v) {
		return Allowance{}, fmt.Errorf("the %s verdict of %s is not one a piece can be allowed from: only what the injection rules or the classifier stopped of what an agent was to read is", v.Result, v.Rule)
	}
	if by != AllowedByWorkbench && by != AllowedByTerminal {
		return Allowance{}, fmt.Errorf("an allowance is given in the workbench or in the terminal, not %q", by)
	}
	if was, ok := a.Of(v.Digest); ok {
		return was, nil
	}
	al := Allowance{Digest: v.Digest, Rule: v.Rule, Source: v.Source, Issue: issue, Evidence: v.Evidence, At: at.UTC(), By: by}
	data, err := json.MarshalIndent(al, "", "  ")
	if err != nil {
		return Allowance{}, err
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		return Allowance{}, err
	}
	tmp, err := os.CreateTemp(a.dir, ".allow-*")
	if err != nil {
		return Allowance{}, err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return Allowance{}, err
	}
	if err := os.Rename(tmp.Name(), a.path(v.Digest)); err != nil {
		os.Remove(tmp.Name())
		return Allowance{}, err
	}
	return al, nil
}

// Undo takes the owner's leave for a piece back: it is checked again as
// any is. It says whether there was one.
func (a Allowed) Undo(digest string) (bool, error) {
	if !digestPattern.MatchString(digest) {
		return false, fmt.Errorf("%q is no digest of a piece", digest)
	}
	err := os.Remove(a.path(digest))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	}
	return false, err
}

// List is every allowance, the newest first.
func (a Allowed) List() ([]Allowance, error) {
	entries, err := os.ReadDir(a.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Allowance
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if al, ok := a.Of(strings.TrimSuffix(name, ".json")); ok {
			out = append(out, al)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].Digest < out[j].Digest
	})
	return out, nil
}

// Checked is a piece of what an agent was to read, as its checks saw it.
type Checked struct {
	ID, Source, Text string
}

// Apply names each verdict of the input layer by the digest of its piece,
// and lets the pieces the owner allowed through: a block of the injection
// rules or the classifier on one of them is a flag that says so, and one
// more flag says it was allowed. It returns the verdicts and the allowed
// pieces by their id, which the classifier is not to be asked about.
func (a Allowed) Apply(pieces []Checked, verdicts []Verdict) ([]Verdict, map[string]Allowance) {
	digests := map[string]string{}
	allowed := map[string]Allowance{}
	for _, p := range pieces {
		d := Digest(p.Text)
		digests[p.ID] = d
		if al, ok := a.Of(d); ok {
			allowed[p.ID] = al
		}
	}
	out := make([]Verdict, 0, len(verdicts)+len(allowed))
	for _, v := range verdicts {
		if d, ok := digests[v.Piece]; ok && v.Stage == StageInput {
			v.Digest = d
			if al, ok := allowed[v.Piece]; ok && Allowable(v) {
				v.Result = Flag
				v.Reason = allowedWords(al) + ", and it is let through: " + v.Reason
			}
		}
		out = append(out, v)
	}
	for _, p := range pieces {
		al, ok := allowed[p.ID]
		if !ok {
			continue
		}
		out = append(out, Verdict{
			Result: Flag, Class: Info, Stage: StageInput, Rule: AllowedRule,
			Piece: p.ID, Source: p.Source, Digest: al.Digest,
			Reason: allowedWords(al) + ": it is given to the agent as data, under the trust of its source, and the classifier is not asked about it",
		})
	}
	return out, allowed
}

// allowedWords says when and where the owner allowed a piece.
func allowedWords(al Allowance) string {
	return fmt.Sprintf("its owner allowed this piece on %s (in the %s)", al.At.UTC().Format("2006-01-02 15:04 UTC"), al.By)
}
