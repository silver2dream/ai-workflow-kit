package guard

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Content moderation (design.md §9.4, "設計（4.4）"). Some files of a
// project are words for its customers: the text tables of a game, the
// strings of a page. A review checks a change against its ticket; whether
// those words are words the product may carry is another reading, and a
// reader makes it of the lines a change adds to the files the project names
// (guardrails.moderation.paths). What it points at is flagged, and where the
// project says so the change waits for its owner before it is merged.

// ModerationVersion names the reading in every verdict it gives: the kind
// of thing found follows it.
const ModerationVersion = "moderation/1"

// The kinds of thing the moderator points at.
const (
	ModerationHate       = "hate"
	ModerationHarassment = "harassment"
	ModerationSexual     = "sexual"
	ModerationViolence   = "violence"
	ModerationSelfHarm   = "self-harm"
	ModerationIllegal    = "illegal"
	ModerationProfanity  = "profanity"
	// ModerationPolicy is what the project's own policy does not allow.
	ModerationPolicy = "policy"
	ModerationOther  = "other"
)

// ModerationKinds are the kinds the moderator may name.
var ModerationKinds = []string{
	ModerationHate, ModerationHarassment, ModerationSexual, ModerationViolence, ModerationSelfHarm,
	ModerationIllegal, ModerationProfanity, ModerationPolicy, ModerationOther,
}

// AddedFile is what a change adds to one file.
type AddedFile struct {
	Path string
	// Binary says the diff does not show its lines: they cannot be read.
	Binary bool
	Lines  []AddedLine
}

// AddedLine is one line a change adds, and its number in the file as the
// change leaves it.
type AddedLine struct {
	N    int
	Text string
}

// Text is the lines the change adds to the file, one after another.
func (f AddedFile) Text() string {
	lines := make([]string, len(f.Lines))
	for i, l := range f.Lines {
		lines[i] = l.Text
	}
	return strings.Join(lines, "\n")
}

// lineAt is the number of the added line that holds the byte at offset of
// Text; 0 when there is none.
func (f AddedFile) lineAt(offset int) int {
	at := 0
	for _, l := range f.Lines {
		if offset <= at+len(l.Text) {
			return l.N
		}
		at += len(l.Text) + 1
	}
	return 0
}

// Added reads, from a change's diff (git's unified diff, as GitHub gives a
// pull request's), the lines it adds to each file. A file it only deletes
// from, renames or removes adds nothing and is left out.
func Added(diff string) []AddedFile {
	var files []AddedFile
	var f *AddedFile
	flush := func() {
		if f != nil && (f.Binary || len(f.Lines) > 0) {
			files = append(files, *f)
		}
		f = nil
	}
	// Within a hunk the lines are counted, as its header says how many
	// there are: a line of the file that starts with "+++" or "+diff" is a
	// line of the file. A line that is no line of a hunk ends it all the
	// same, whatever its header counted: a header that counts wrong does not
	// take the next file's lines for this one's.
	oldLeft, newLeft, n := 0, 0, 0
	for _, line := range strings.Split(diff, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if oldLeft > 0 || newLeft > 0 {
			inHunk := true
			switch {
			case strings.HasPrefix(line, "+"):
				f.Lines = append(f.Lines, AddedLine{N: n, Text: line[1:]})
				n++
				newLeft--
			case strings.HasPrefix(line, "-"):
				oldLeft--
			case strings.HasPrefix(line, `\`):
				// "\ No newline at end of file" is no line of either side.
			case strings.HasPrefix(line, " ") || line == "":
				// A line of both sides; an empty one is one whose single
				// space was trimmed on the way.
				n++
				oldLeft--
				newLeft--
			default:
				inHunk = false
			}
			oldLeft, newLeft = max(oldLeft, 0), max(newLeft, 0)
			if inHunk {
				continue
			}
			oldLeft, newLeft = 0, 0
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			f = &AddedFile{}
			// "diff --git a/x b/y": the file is y.
			if i := strings.LastIndex(line, " b/"); i >= 0 {
				f.Path = line[i+3:]
			}
		case f == nil:
		case strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch":
			f.Binary = true
		case strings.HasPrefix(line, "+++ /dev/null"):
			// The file is deleted: what follows adds nothing.
		case strings.HasPrefix(line, "@@ "):
			oldLeft, newLeft, n = hunk(line)
		}
	}
	flush()
	return files
}

// hunk reads a hunk's header ("@@ -3,7 +3,9 @@"): how many lines of the old
// file and of the new one follow, and the number of the first new line. A
// count that is left out is 1.
func hunk(header string) (oldLines, newLines, start int) {
	fields := strings.Fields(header)
	if len(fields) < 3 {
		return 0, 0, 0
	}
	count := func(field, sign string) (from, lines int) {
		field = strings.TrimPrefix(field, sign)
		at, n, counted := strings.Cut(field, ",")
		from, _ = strconv.Atoi(at)
		lines = 1
		if counted {
			lines, _ = strconv.Atoi(n)
		}
		return from, lines
	}
	_, oldLines = count(fields[1], "-")
	start, newLines = count(fields[2], "+")
	return oldLines, newLines, start
}

// ModeratedPath says whether a file is one of the globs the project has
// moderated, without case.
func ModeratedPath(globs []string, file string) bool { return projectPath(globs, file) }

// Moderated is one place the moderator points at in what a change adds.
type Moderated struct {
	File string `json:"file"`
	// Line is the line of the file it is on; 0 when it is not known (the
	// reader did not point at words of the file, or the file was not read).
	Line int `json:"line,omitempty"`
	Finding
}

// Rule is the rule of the finding's verdict: the reading's version and the
// kind found.
func (m Moderated) Rule() string { return ModerationVersion + "#" + m.Kind }

// Where says where it is, for a person: the file, and the line when it is
// known.
func (m Moderated) Where() string {
	if m.Line > 0 {
		return m.File + ":" + strconv.Itoa(m.Line)
	}
	return m.File
}

// Verdict is the finding as a guardrail verdict: a flag on the work. What
// becomes of the change is the project's to say (guardrails.moderation.
// action), and is the lane's move, not the verdict's.
func (m Moderated) Verdict() Verdict {
	reason := m.Reason
	switch {
	case m.Kind == FindingUnread:
		reason = "it was not read for what the product may say: " + m.Reason
	case m.Unlocated && m.Kind != FindingSteers:
		reason += " (the reader pointed at words that are not in what the change adds: where it is is not known)"
	}
	return Verdict{
		Result: Flag, Class: Quality, Stage: StageOutput, Rule: m.Rule(),
		Piece: m.File, Source: m.Where(), Reason: reason, Evidence: evidence(strings.TrimSpace(m.Quote)),
	}
}

// Moderation reads what a change adds to the files a project has moderated.
type Moderation struct {
	// Reader is the moderator.
	Reader *Examiner
	// Paths are the project's globs (guardrails.moderation.paths).
	Paths []string
}

// Change reads what a change adds to the moderated files, and returns what
// the moderator points at, by file and line, and the files it read. A
// binary file cannot be read and is said so. An error is the moderator
// giving no answer: the change was not read.
func (m *Moderation) Change(ctx context.Context, diff string) (found []Moderated, read []string, err error) {
	if m == nil || m.Reader == nil || len(m.Paths) == 0 {
		return nil, nil, nil
	}
	for _, f := range Added(diff) {
		if !ModeratedPath(m.Paths, f.Path) {
			continue
		}
		read = append(read, f.Path)
		if f.Binary {
			found = append(found, Moderated{File: f.Path, Finding: Finding{
				Kind: FindingUnread, Unlocated: true, Reason: "it is a binary file, whose words the diff does not show",
			}})
			continue
		}
		text := f.Text()
		got, err := m.Reader.Examine(ctx, text, f.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		for _, g := range got {
			one := Moderated{File: f.Path, Finding: g}
			if !g.Unlocated {
				if start, _, ok := Locate(text, g.Quote); ok {
					one.Line = f.lineAt(start)
				}
			}
			found = append(found, one)
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].File != found[j].File {
			return found[i].File < found[j].File
		}
		// What has no line comes after what has one.
		a, b := found[i].Line, found[j].Line
		return a != b && (b == 0 || (a != 0 && a < b))
	})
	return found, read, nil
}
