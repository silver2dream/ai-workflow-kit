package migrate

import (
	"gopkg.in/yaml.v3"
)

// migrationV1_3ToV1_4 migrates config from v1.3 to v1.4.
//
// Version 1.4 is the first without the Principal's workflow (design.md §14,
// 5.5). The keys only it read go, with the comments above them:
//
//   - agents.builtin and agents.custom: the subagents the Principal's session
//     handed work to. No agent awkit starts now can start a subagent;
//   - escalation.retry_delay_seconds: the pause between the tries within one
//     dispatch of the Principal's Worker. escalation.retry_count stays: it is
//     how often the engine has the implementer write a ticket again;
//   - worker.codex (full_auto was its one key), worker.claude_code.max_turns
//     and worker.claude_code.dangerously_skip_permissions: how the
//     Principal's Worker started its CLI. The engine's agents are started
//     with the flags of their role (internal/agent);
//   - review.jittest.timeout_seconds: the time of the tests the review wrote
//     on this computer. The engine's tester has the time of its role
//     (agents.tester.minutes).
//
// A section the migration leaves empty goes too. The other keys of the file,
// and its order, stay as they are.
var migrationV1_3ToV1_4 = Migration{
	FromVersion: "1.3",
	ToVersion:   "1.4",
	Description: "the keys only the Principal's workflow read go (agents.builtin and custom, escalation.retry_delay_seconds, worker.codex, worker.claude_code.max_turns and dangerously_skip_permissions, review.jittest.timeout_seconds)",
	Apply:       applyV1_3ToV1_4,
}

func applyV1_3ToV1_4(doc *yaml.Node) error {
	root := doc.Content[0]
	setScalarValue(root, "version", "1.4")
	RemovePrincipalKeys(root)
	return nil
}

// principalKeys are the keys version 1.4 no longer has, each as the way to
// it through the file.
var principalKeys = [][]string{
	{"agents", "builtin"},
	{"agents", "custom"},
	{"escalation", "retry_delay_seconds"},
	{"worker", "codex"},
	{"worker", "claude_code", "max_turns"},
	{"worker", "claude_code", "dangerously_skip_permissions"},
	{"review", "jittest", "timeout_seconds"},
}

// RemovePrincipalKeys takes the keys only the Principal's workflow read out
// of the mapping a configuration file holds, as the migration to version
// 1.4 does, and then the sections that leaves empty.
func RemovePrincipalKeys(root *yaml.Node) {
	if root == nil || root.Kind != yaml.MappingNode {
		return
	}
	for _, path := range principalKeys {
		mapping := root
		for _, key := range path[:len(path)-1] {
			mapping = mappingAt(mapping, key)
		}
		takeKey(mapping, path[len(path)-1])
	}
	// The deepest sections first: a section is empty once what was in it
	// is gone.
	dropIfEmpty(mappingAt(root, "worker"), "claude_code")
	dropIfEmpty(mappingAt(root, "review"), "jittest")
	for _, section := range []string{"agents", "escalation", "worker", "review"} {
		dropIfEmpty(root, section)
	}
}
