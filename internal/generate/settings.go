package generate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The local settings file of Claude Code (.claude/settings.local.json) is the
// person's own: Claude Code adds to it every time they allow a command for
// good. No session awkit starts reads it: the engine's agents are started
// with settings of their own and --setting-sources "" (internal/agent), and
// each is held to its tool policy by the hook those settings give it
// (internal/guard/hook.go).
//
// awkit used to write into it what the Principal's session needed: its
// command-policy hook, which then held every Claude Code session of the
// project to the Principal's role, and the permissions of its skill, its
// subagents and its commands. The Principal's workflow is gone (task 5.5).
// What awkit put there that names what is gone is taken out; everything
// else stays as the person has it.

// removedPermissions are the permissions awkit added for the Principal's
// workflow that name what no longer is: its skill and its two subagents.
var removedPermissions = map[string]bool{
	"Skill(principal-workflow)": true,
	"Task(pr-reviewer)":         true,
	"Task(conflict-resolver)":   true,
}

// generateClaudeSettings takes out of the local settings file what earlier
// awkit put there for the Principal's workflow: its hook, and the
// permissions of what is gone. A file that is not there stays so; a file that
// is not valid JSON is left as it is and reported, since awkit cannot tell
// what the person meant by it.
func generateClaudeSettings(path string) (changed bool, err error) {
	var settings map[string]any
	data, readErr := os.ReadFile(path)
	switch {
	case os.IsNotExist(readErr):
		return false, nil
	case readErr != nil:
		return false, readErr
	default:
		if err := json.Unmarshal(data, &settings); err != nil {
			return false, fmt.Errorf("%s is not valid JSON (%v); it is left as it is", filepath.ToSlash(filepath.Base(filepath.Dir(path)))+"/"+filepath.Base(path), err)
		}
	}
	if settings == nil {
		return false, nil
	}
	if removeGuardHook(settings) {
		changed = true
	}
	if permissions, _ := settings["permissions"].(map[string]any); permissions != nil {
		if allow, ok := permissions["allow"].([]any); ok {
			kept := []any{}
			for _, entry := range allow {
				if s, _ := entry.(string); removedPermissions[s] {
					changed = true
					continue
				}
				kept = append(kept, entry)
			}
			permissions["allow"] = kept
		}
	}
	if !changed {
		return false, nil
	}

	// Written as Claude Code writes it: two spaces, and the characters of a
	// command (&, <, >) as themselves.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, out.Bytes(), 0o644)
}

// guardHookPrefix starts the command of the hook awkit put in the settings
// before: a hook whose command starts so is awkit's.
const guardHookPrefix = "awkit guard tool"

// removeGuardHook takes the hook awkit put among the PreToolUse hooks out of
// the settings, and leaves every other hook as it is. It reports whether the
// settings changed.
func removeGuardHook(settings map[string]any) bool {
	hooks, _ := settings["hooks"].(map[string]any)
	pre, _ := hooks["PreToolUse"].([]any)
	var kept []any
	for _, e := range pre {
		if !isGuardEntry(e) {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(pre) {
		return false
	}
	if len(kept) > 0 {
		hooks["PreToolUse"] = kept
	} else {
		delete(hooks, "PreToolUse")
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	}
	return true
}

func isGuardEntry(e any) bool {
	m, _ := e.(map[string]any)
	list, _ := m["hooks"].([]any)
	for _, h := range list {
		hm, _ := h.(map[string]any)
		if command, _ := hm["command"].(string); strings.HasPrefix(command, guardHookPrefix) {
			return true
		}
	}
	return false
}
