package settings

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/yamldoc"
	"gopkg.in/yaml.v3"
)

// The settings are files a person keeps, with comments that say what each
// key is for. They are changed by their YAML nodes, not written anew: a value
// that changed is set where it is, a key that is missing is added, and the
// rest of the file, comments with it, stays as it was.

// document returns the mapping a file holds, making one for an empty file.
func document(node *yaml.Node) *yaml.Node {
	if node.Kind == 0 {
		node.Kind = yaml.DocumentNode
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
		}
		return node.Content[0]
	}
	return node
}

// get returns the value of a key of a mapping, or nil.
func get(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// child returns the mapping under a key, adding an empty one when the key
// is missing or holds nothing.
func child(mapping *yaml.Node, key string) *yaml.Node {
	if value := get(mapping, key); value != nil {
		if value.Kind != yaml.MappingNode {
			*value = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		return value
	}
	value := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	return value
}

// set puts a value under a key: in place of the one there, keeping the
// comments around it, or at the end of the mapping. A value that is the one
// there is left as it is written, quotes and all.
func set(mapping *yaml.Node, key string, value *yaml.Node) {
	if old := get(mapping, key); old != nil {
		if same(old, value) {
			return
		}
		// A text written in quotes stays in quotes. An empty one was quoted
		// only because it was empty.
		if old.Kind == yaml.ScalarNode && value.Kind == yaml.ScalarNode && value.Style == 0 && old.Value != "" && old.ShortTag() == value.ShortTag() {
			value.Style = old.Style
		}
		value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
		*old = *value
		return
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// same says two values read the same: scalars of one kind and text, or lists
// of such scalars.
func same(a, b *yaml.Node) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		return a.ShortTag() == b.ShortTag() && a.Value == b.Value
	case yaml.SequenceNode:
		if len(a.Content) != len(b.Content) {
			return false
		}
		for i := range a.Content {
			if !same(a.Content[i], b.Content[i]) {
				return false
			}
		}
		return true
	}
	return false
}

// setString sets a text, leaving the key out when it is empty and was not
// there: an empty value and a missing one mean the same.
func setString(mapping *yaml.Node, key, value string) {
	if value == "" && get(mapping, key) == nil {
		return
	}
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	if value == "" {
		node.Style = yaml.DoubleQuotedStyle
	}
	set(mapping, key, node)
}

// setOptional sets a text whose absence means its default: an empty one is
// taken out.
func setOptional(mapping *yaml.Node, key, value string) {
	if value == "" {
		remove(mapping, key)
		return
	}
	set(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
}

// setWord is setOptional for a choice of words, one of which may be off: a
// word an older reader of YAML takes for true or false is quoted, so that
// every reader of the file reads it as the word it is.
func setWord(mapping *yaml.Node, key, value string) {
	if value == "" {
		remove(mapping, key)
		return
	}
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	switch strings.ToLower(value) {
	case "y", "yes", "n", "no", "on", "off", "true", "false":
		node.Style = yaml.DoubleQuotedStyle
	}
	set(mapping, key, node)
}

// rename gives a key of a mapping another name, where it is: its value and
// its comments stay.
func rename(mapping *yaml.Node, from, to string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == from {
			mapping.Content[i].Value = to
			return
		}
	}
}

// keysInOrder are a mapping's keys, in the order the file has them.
func keysInOrder(mapping *yaml.Node) []string {
	var keys []string
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keys = append(keys, mapping.Content[i].Value)
	}
	return keys
}

// setOptionalInt sets a number whose absence means its default: nil takes
// it out.
func setOptionalInt(mapping *yaml.Node, key string, value *int) {
	if value == nil {
		remove(mapping, key)
		return
	}
	set(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*value)})
}

// setOptionalFloat sets a number that may have a fraction, and whose absence
// means its default: nil takes it out. A whole number is written as one.
func setOptionalFloat(mapping *yaml.Node, key string, value *float64) {
	if value == nil {
		remove(mapping, key)
		return
	}
	text := strconv.FormatFloat(*value, 'f', -1, 64)
	tag := "!!float"
	if !strings.ContainsAny(text, ".eE") {
		tag = "!!int"
	}
	set(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: text})
}

// setText sets a text that may run over several lines, as a block when it
// does.
func setText(mapping *yaml.Node, key, value string) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	if strings.Contains(value, "\n") {
		node.Style = yaml.LiteralStyle
	}
	set(mapping, key, node)
}

// setFlag sets a flag that is false when it is not there: a false one is
// taken out.
func setFlag(mapping *yaml.Node, key string, value bool) {
	if !value {
		remove(mapping, key)
		return
	}
	set(mapping, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
}

// setList sets a list of texts; an empty one is taken out.
func setList(mapping *yaml.Node, key string, values []string) {
	if len(values) == 0 {
		remove(mapping, key)
		return
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, value := range values {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	set(mapping, key, list)
}

// parse reads a file's YAML. Line ends are made plain first: YAML reads a
// comment above a key as the document's when its lines end in CRLF.
func parse(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// keysOf lists the keys a mapping has.
func keysOf(mapping *yaml.Node) map[string]bool {
	keys := map[string]bool{}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keys[mapping.Content[i].Value] = true
	}
	return keys
}

// arrange moves the keys added to a mapping, the ones it did not have, to
// where order puts them: before the first key order puts after them. The
// keys it had stay where they are.
func arrange(mapping *yaml.Node, order []string, had map[string]bool) {
	rank := map[string]int{}
	for i, key := range order {
		rank[key] = i
	}
	for _, key := range order {
		if had[key] {
			continue
		}
		at := -1
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				at = i
				break
			}
		}
		if at < 0 {
			continue
		}
		pair := []*yaml.Node{mapping.Content[at], mapping.Content[at+1]}
		rest := append(append([]*yaml.Node{}, mapping.Content[:at]...), mapping.Content[at+2:]...)
		to := len(rest)
		for i := 0; i+1 < len(rest); i += 2 {
			if r, ok := rank[rest[i].Value]; ok && r > rank[key] {
				to = i
				break
			}
		}
		mapping.Content = append(append(append([]*yaml.Node{}, rest[:to]...), pair...), rest[to:]...)
	}
}

// text returns the text under a key, "" when there is none.
func text(mapping *yaml.Node, key string) string {
	if value := get(mapping, key); value != nil && value.Kind == yaml.ScalarNode {
		return value.Value
	}
	return ""
}

// remove takes a key out of a mapping. The comment above it stays: above the
// first key, it is the file's own, and stays above the mapping, wherever its
// keys are put after; above another, it goes above the key that follows.
func remove(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			if head := mapping.Content[i].HeadComment; head != "" {
				switch {
				case i == 0:
					mapping.HeadComment = joinComments(mapping.HeadComment, head)
				case i+2 < len(mapping.Content):
					next := mapping.Content[i+2]
					next.HeadComment = joinComments(head, next.HeadComment)
				}
			}
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}

// joinComments is two comments, one after the other, apart by a blank line.
func joinComments(first, second string) string {
	switch {
	case first == "":
		return second
	case second == "":
		return first
	}
	return first + "\n\n" + second
}

// The file is written back as it was written (yamldoc): two spaces to a
// level, its blank lines where they were, and its line ends.
var (
	encode      = yamldoc.Encode
	topLevelKey = yamldoc.TopLevelKey
)
