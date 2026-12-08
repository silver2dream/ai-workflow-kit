package jittest

import (
	"path/filepath"
	"regexp"
	"strings"
)

// inAnyDir reports whether a file name lies inside one of the directories.
// Both use forward slashes and are relative to the worktree.
func inAnyDir(filename string, dirs []string) bool {
	name := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(filename))))
	for _, dir := range dirs {
		if dir == "." || strings.HasPrefix(name, strings.TrimSuffix(dir, "/")+"/") {
			return true
		}
	}
	return false
}

// csharpCompileError is a C# compiler diagnostic, as in "error CS0103: ...".
var csharpCompileError = regexp.MustCompile(`\berror CS\d{4}\b`)

// isCompileError checks if the output indicates a compilation failure.
func isCompileError(output string) bool {
	if csharpCompileError.MatchString(output) {
		return true
	}
	indicators := []string{
		"build failed",
		"compilation failed",
		"cannot find package",
		"could not import",
		"syntax error",
		"does not compile",
		"TS2", // TypeScript error codes
		"SyntaxError:",
		"ModuleNotFoundError:",
	}
	lower := strings.ToLower(output)
	for _, ind := range indicators {
		if strings.Contains(lower, strings.ToLower(ind)) {
			return true
		}
	}
	return false
}
