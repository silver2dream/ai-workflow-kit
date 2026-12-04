// Package yamldoc writes a YAML file a person keeps back as they wrote it.
//
// A file changed by its nodes keeps its comments, and the encoder then
// drops what the nodes do not hold: the blank lines between sections, the
// two spaces to a level, the line ends. The settings page and the
// configuration's migrations write with Encode, so that a change of one key
// is a diff of that key.
package yamldoc

import (
	"bytes"
	"strings"

	"gopkg.in/yaml.v3"
)

// Encode writes a document as the file it came from was written: two spaces
// to a level, its blank lines where they were, and its line ends.
func Encode(doc *yaml.Node, original []byte, spaced ...func(line string) bool) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	data := KeepBlankLines(original, out.Bytes(), spaced...)
	if bytes.Contains(original, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	return data, nil
}

// KeepBlankLines puts back the blank lines the YAML encoder drops: before a
// line that had one in the original, and, for each kind of line given (a
// top-level key, an item of a list), before every line of that kind but the
// first when the original set them apart so. A comment right above such a
// line goes with it.
func KeepBlankLines(original, encoded []byte, spaced ...func(line string) bool) []byte {
	lines := func(data []byte) []string {
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	blank := func(line string) bool { return strings.TrimSpace(line) == "" }
	before, after := lines(original), lines(encoded)

	// The lines that came after a blank one, in order.
	var anchors []string
	for i := 1; i < len(before); i++ {
		if !blank(before[i]) && blank(before[i-1]) {
			anchors = append(anchors, before[i])
		}
	}
	gap := make([]bool, len(after))
	next := 0
	for i, line := range after {
		for k := next; k < len(anchors); k++ {
			if anchors[k] == line {
				gap[i], next = true, k+1
				break
			}
		}
	}

	// blockStart is where a line's block begins: at the comment right above
	// it, when it has one.
	blockStart := func(all []string, i int) int {
		for i > 0 && strings.HasPrefix(strings.TrimSpace(all[i-1]), "#") {
			i--
		}
		return i
	}
	for _, kind := range spaced {
		apart, first := false, true
		for i, line := range before {
			if !kind(line) {
				continue
			}
			if !first {
				if start := blockStart(before, i); start > 0 && blank(before[start-1]) {
					apart = true
					break
				}
			}
			first = false
		}
		if !apart {
			continue
		}
		first = true
		for i, line := range after {
			if !kind(line) {
				continue
			}
			if !first {
				gap[blockStart(after, i)] = true
			}
			first = false
		}
	}

	var out strings.Builder
	for i, line := range after {
		if gap[i] && i > 0 && !blank(after[i-1]) {
			out.WriteString("\n")
		}
		out.WriteString(line)
		out.WriteString("\n")
	}
	return []byte(out.String())
}

// TopLevelKey is a line that starts a key of the document.
func TopLevelKey(line string) bool {
	return line != "" && line[0] != ' ' && line[0] != '#' && line[0] != '-' && strings.Contains(line, ":")
}
