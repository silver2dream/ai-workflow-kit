package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// RenamedKey is a key of a configuration file that has another name now.
// It is still read where the file does not have the new one (see
// Config.Implementer); `awkit upgrade` moves it.
type RenamedKey struct {
	// Old is the way to the key through the file, New the key that took
	// its place.
	Old, New string
	// Line is the line of the file the key is on.
	Line int
}

func (k RenamedKey) String() string {
	return fmt.Sprintf("%s (line %d) is now %s", k.Old, k.Line, k.New)
}

// Renames are the keys that have another name now, and the name: the
// settings of the agent that writes the tickets, which were the Worker's
// before the engine had an implementer of its own (design.md §5.8, 3.3d).
var Renames = []struct{ Old, New string }{
	{"worker.backend", "agents.implementer.backend"},
	{"worker.claude_code.model", "agents.implementer.model"},
	{"worker.claude_code.effort", "agents.implementer.effort"},
	{"timeouts.codex_minutes", "agents.implementer.minutes"},
}

// RenamedKeys names the keys of the configuration at path that have another
// name now, in the order of the file.
func RenamedKeys(path string) ([]RenamedKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, &ParseError{File: filepath.ToSlash(path), Err: err}
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	var found []RenamedKey
	for _, r := range Renames {
		if key := keyAt(doc.Content[0], strings.Split(r.Old, ".")); key != nil {
			found = append(found, RenamedKey{Old: r.Old, New: r.New, Line: key.Line})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Line < found[j].Line })
	return found, nil
}

// keyAt finds the key at the end of a way through mappings: nil when the
// file does not have it.
func keyAt(node *yaml.Node, way []string) *yaml.Node {
	for i, name := range way {
		if node.Kind == yaml.AliasNode && node.Alias != nil {
			node = node.Alias
		}
		if node.Kind != yaml.MappingNode {
			return nil
		}
		var key, value *yaml.Node
		for j := 0; j+1 < len(node.Content); j += 2 {
			if node.Content[j].Value == name {
				key, value = node.Content[j], node.Content[j+1]
				break
			}
		}
		if key == nil {
			return nil
		}
		if i == len(way)-1 {
			return key
		}
		node = value
	}
	return nil
}
