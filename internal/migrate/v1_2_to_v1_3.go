package migrate

import (
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// migrationV1_2ToV1_3 migrates config from v1.2 to v1.3.
//
// Version 1.3 has the settings of the agent that writes the tickets under
// agents.implementer, beside the reviewer's and the resolver's: they were
// the Worker's (worker.backend, worker.claude_code.model and effort) and a
// timeout (timeouts.codex_minutes) before the engine had an implementer of
// its own (design.md §5.8, 3.3d). The migration moves them, with their
// comments:
//
//   - a setting agents.implementer has already keeps the new value, and the
//     old key goes;
//   - Claude Code's model and effort are not moved when Codex writes: nothing
//     read them, and under the new key Codex would be started with them;
//   - a value that stood for the default (an empty name, minutes that are not
//     a positive number) is not moved either;
//   - a section the move leaves empty goes.
//
// What stays under worker is what only the Principal's Worker read
// (codex.full_auto, claude_code.max_turns and
// dangerously_skip_permissions; version 1.4 takes them out), and
// knowledge_graph.
var migrationV1_2ToV1_3 = Migration{
	FromVersion: "1.2",
	ToVersion:   "1.3",
	Description: "the settings of who writes the tickets move to agents.implementer (from worker.backend, worker.claude_code.model and effort, timeouts.codex_minutes)",
	Apply:       applyV1_2ToV1_3,
}

// implementerKeys is the order of the keys of agents.implementer.
var implementerKeys = []string{"backend", "model", "effort", "minutes", "usd"}

func applyV1_2ToV1_3(doc *yaml.Node) error {
	root := doc.Content[0]
	setScalarValue(root, "version", "1.3")
	MoveImplementer(root)
	return nil
}

// MoveImplementer moves the settings of who writes the tickets to
// agents.implementer in the mapping a configuration file holds, as the
// migration to version 1.3 does. The settings page moves them the same way
// when it saves, whatever the file's version.
func MoveImplementer(root *yaml.Node) {
	if root == nil || root.Kind != yaml.MappingNode {
		return
	}

	worker := mappingAt(root, "worker")
	claude := mappingAt(worker, "claude_code")
	timeouts := mappingAt(root, "timeouts")
	implementer := mappingAt(mappingAt(root, "agents"), "implementer")

	// Who writes, once the move is made: Claude Code's names go with it only
	// when Claude Code does.
	backend := scalarAt(implementer, "backend")
	if backend == "" {
		backend = scalarAt(worker, "backend")
	}
	claudeWrites := backend == "claude-code"

	var moved []*yaml.Node // key, value, key, value…
	move := func(from *yaml.Node, old, name string, keep func(value string) bool) {
		key, value := takeKey(from, old)
		if key == nil || value.Kind != yaml.ScalarNode || !keep(value.Value) {
			return
		}
		if implementer != nil && findMapKey(implementer, name) != nil {
			return // the new key has it: the new value counts
		}
		key.Value = name
		moved = append(moved, key, value)
	}
	named := func(value string) bool { return strings.TrimSpace(value) != "" }
	move(worker, "backend", "backend", named)
	move(claude, "model", "model", func(v string) bool { return claudeWrites && named(v) })
	move(claude, "effort", "effort", func(v string) bool { return claudeWrites && named(v) })
	move(timeouts, "codex_minutes", "minutes", func(v string) bool {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return err == nil && n > 0
	})

	// Where the worker section was is where agents goes, when the file has
	// none: the file keeps its order.
	at := indexOfKey(root, "worker")
	dropIfEmpty(worker, "claude_code")
	comment := dropIfEmpty(root, "worker")
	dropIfEmpty(root, "timeouts")
	if len(moved) == 0 {
		return
	}

	if implementer == nil {
		agents := mappingAt(root, "agents")
		if agents == nil {
			agents = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			insertAt(root, at, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "agents"}, agents)
		}
		implementer = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		insertAt(agents, 0, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "implementer", HeadComment: comment}, implementer)
	}
	implementer.Content = append(implementer.Content, moved...)
	arrange(implementer, implementerKeys)
}

// mappingAt is the mapping under a key of a mapping: nil when there is none.
func mappingAt(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil {
		return nil
	}
	if v := findMapKey(mapping, key); v != nil && v.Kind == yaml.MappingNode {
		return v
	}
	return nil
}

// scalarAt is the scalar under a key of a mapping: "" when there is none.
func scalarAt(mapping *yaml.Node, key string) string {
	if mapping == nil {
		return ""
	}
	if v := findMapKey(mapping, key); v != nil && v.Kind == yaml.ScalarNode {
		return strings.TrimSpace(v.Value)
	}
	return ""
}

// indexOfKey is where a key is among the keys of a mapping, or how many it
// has when it is not one of them.
func indexOfKey(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i / 2
		}
	}
	return len(mapping.Content) / 2
}

// takeKey takes a key and its value out of a mapping: nil when it has none.
func takeKey(mapping *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			k, v := mapping.Content[i], mapping.Content[i+1]
			mapping.Content = append(mapping.Content[:i:i], mapping.Content[i+2:]...)
			return k, v
		}
	}
	return nil, nil
}

// dropIfEmpty takes a key out of a mapping when what is under it is a
// mapping with nothing left in it, or nothing at all. It gives the comment
// that stood above the key it took out.
func dropIfEmpty(mapping *yaml.Node, key string) string {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value != key {
			continue
		}
		v := mapping.Content[i+1]
		empty := (v.Kind == yaml.MappingNode && len(v.Content) == 0) || (v.Kind == yaml.ScalarNode && v.Tag == "!!null")
		if !empty {
			return ""
		}
		comment := mapping.Content[i].HeadComment
		mapping.Content = append(mapping.Content[:i:i], mapping.Content[i+2:]...)
		return comment
	}
	return ""
}

// insertAt puts a key and its value among the keys of a mapping, as its
// at-th.
func insertAt(mapping *yaml.Node, at int, key, value *yaml.Node) {
	i := min(at*2, len(mapping.Content))
	content := make([]*yaml.Node, 0, len(mapping.Content)+2)
	content = append(content, mapping.Content[:i]...)
	content = append(content, key, value)
	mapping.Content = append(content, mapping.Content[i:]...)
}

// arrange puts the keys of a mapping that order names in its order, ahead
// of the others, which keep theirs.
func arrange(mapping *yaml.Node, order []string) {
	var first, rest []*yaml.Node
	for _, name := range order {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == name {
				first = append(first, mapping.Content[i], mapping.Content[i+1])
			}
		}
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		named := false
		for _, name := range order {
			named = named || mapping.Content[i].Value == name
		}
		if !named {
			rest = append(rest, mapping.Content[i], mapping.Content[i+1])
		}
	}
	mapping.Content = append(first, rest...)
}
