package worker

import (
	"os"
	"regexp"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
)

// TicketMetadata is what the workflow needs to know about a ticket to run a
// Worker on it.
type TicketMetadata struct {
	// Schema is the schema of the ticket's awk-ticket block; 0 for a ticket
	// without one.
	Schema             int
	Repo               string // the repo of the workflow config the ticket is for
	Severity           string // P0 to P3, or empty
	Release            bool   // the pull request goes to the release branch
	AllowParentChanges bool   // changes outside the submodule are allowed
	AllowScriptChanges bool   // changes to the workflow's own files (protectedPaths) are allowed
	AllowSecrets       bool   // secrets in the diff are allowed
	// Paths are the globs of what the ticket changes (schema 2): a change
	// may touch nothing else. None for a ticket that declares none.
	Paths []string

	// Legacy is set for a ticket without an awk-ticket block: one written
	// before the block existed, read from its prose the way it used to be.
	Legacy bool
	// What only a legacy ticket can say.
	ScriptWhitelist string   // protected files the ticket may change
	SecretPatterns  []string // more patterns that count as secrets
}

// ReadTicketMetadata returns what the workflow needs to know about a ticket,
// from its body: the issue body, or the ticket of a ticket file (see ticketOf).
//
// It reads the ticket's awk-ticket block and nothing else: no prose can set a
// flag. A block that cannot be used is an error, and the prose is not read in
// its place. Only a ticket without a block is read from its prose; Legacy is
// then set.
func ReadTicketMetadata(body string) (*TicketMetadata, error) {
	block, found, err := ticket.Parse(body)
	if err != nil {
		return nil, err
	}
	if !found {
		return readLegacyTicket(body), nil
	}
	return &TicketMetadata{
		Schema:             block.Schema,
		Repo:               block.Repo,
		Severity:           block.Severity,
		Release:            block.Release,
		AllowParentChanges: block.AllowParentChanges,
		AllowScriptChanges: block.AllowScriptChanges,
		AllowSecrets:       block.AllowSecrets,
		Paths:              block.Paths,
	}, nil
}

// readLegacyTicket reads a ticket that has no awk-ticket block from its prose:
// "**Repo**: backend" lines, flags under "## Constraints", "- key: value"
// lines. This is how every ticket was read before the block existed.
func readLegacyTicket(body string) *TicketMetadata {
	meta := &TicketMetadata{
		Repo:   ticket.RootRepo, // the repo of a ticket that names none
		Legacy: true,
	}

	// Parse Repo: **Repo**: backend or - Repo: backend
	repoPatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?im)\*\*Repo\*\*\s*:\s*([^\s\r\n]+)`),
		regexp.MustCompile(`(?im)^[-*]\s*Repo\s*:\s*([^\s\r\n]+)`),
	}
	for _, pattern := range repoPatterns {
		if matches := pattern.FindStringSubmatch(body); len(matches) > 1 {
			meta.Repo = strings.TrimSpace(matches[1])
			break
		}
	}

	// Parse Severity: **Severity**: P0 or - Severity: P0
	severityPatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?im)\*\*Severity\*\*\s*:\s*(P[0-3])`),
		regexp.MustCompile(`(?im)^[-*]\s*Severity\s*:\s*(P[0-3])`),
	}
	for _, pattern := range severityPatterns {
		if matches := pattern.FindStringSubmatch(body); len(matches) > 1 {
			meta.Severity = strings.TrimSpace(matches[1])
			break
		}
	}

	// Parse Release: **Release**: true/false
	releasePatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?im)\*\*Release\*\*\s*:\s*(true|false)`),
		regexp.MustCompile(`(?im)^[-*]\s*Release\s*:\s*(true|false)`),
	}
	for _, pattern := range releasePatterns {
		if matches := pattern.FindStringSubmatch(body); len(matches) > 1 {
			meta.Release = strings.ToLower(matches[1]) == "true"
			break
		}
	}

	// Parse special flags in Constraints section
	// Look for: allow-parent-changes, allow-script-changes, allow-secrets
	constraintsPattern := regexp.MustCompile(`(?is)##\s*Constraints\s*\n(.*?)(?:\n##|\z)`)
	if matches := constraintsPattern.FindStringSubmatch(body); len(matches) > 1 {
		constraints := matches[1]
		meta.AllowParentChanges = strings.Contains(strings.ToLower(constraints), "allow-parent-changes")
		meta.AllowScriptChanges = strings.Contains(strings.ToLower(constraints), "allow-script-changes")
		meta.AllowSecrets = strings.Contains(strings.ToLower(constraints), "allow-secrets")
	}

	// A "- key: value" line says the same; for a flag it has the last word.
	if !meta.Release {
		meta.Release = parseBool(extractTicketValue(body, "Release"))
	}
	if value := extractTicketValue(body, "allow_script_changes"); value != "" {
		meta.AllowScriptChanges = parseBool(value)
	}
	if value := extractTicketValue(body, "allow_secrets"); value != "" {
		meta.AllowSecrets = parseBool(value)
	}
	if value := extractTicketValue(body, "allow_parent_changes"); value != "" {
		meta.AllowParentChanges = parseBool(value)
	}
	meta.ScriptWhitelist = extractTicketValue(body, "script_whitelist")
	if patterns := strings.Fields(extractTicketValue(body, "secret_patterns")); len(patterns) > 0 {
		meta.SecretPatterns = patterns
	}

	return meta
}

// LoadTicketFile loads a ticket file content
func LoadTicketFile(stateRoot string, issueNumber int) (string, error) {
	ticketPath := layout.Ticket(stateRoot, issueNumber)
	data, err := os.ReadFile(ticketPath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// CleanupTicketFile removes the ticket file
func CleanupTicketFile(stateRoot string, issueNumber int) error {
	ticketPath := layout.Ticket(stateRoot, issueNumber)
	err := os.Remove(ticketPath)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// VerificationCommands contains parsed verification commands from a ticket
type VerificationCommands struct {
	Repo     string   // repo name (backend, frontend, root, etc.)
	Commands []string // list of commands to run
}

// ParseVerificationCommands extracts verification commands from ticket body
// Format: ## Verification
//
//   - backend: `go build ./...` and `go test ./...`
//   - frontend: `npm run build` and `npm run test`
func ParseVerificationCommands(body string) []VerificationCommands {
	var results []VerificationCommands

	// Find ## Verification section
	verificationPattern := regexp.MustCompile(`(?is)##\s*Verification\s*\n(.*?)(?:\n##|\z)`)
	matches := verificationPattern.FindStringSubmatch(body)
	if len(matches) < 2 {
		return results
	}

	section := matches[1]

	// Parse each line: - repo: `cmd1` and `cmd2`
	linePattern := regexp.MustCompile(`(?m)^[-*]\s*(\w+)\s*:\s*(.+)$`)
	lineMatches := linePattern.FindAllStringSubmatch(section, -1)

	for _, match := range lineMatches {
		if len(match) < 3 {
			continue
		}

		repo := strings.TrimSpace(match[1])
		cmdPart := match[2]

		// Extract commands from backticks
		cmdPattern := regexp.MustCompile("`([^`]+)`")
		cmdMatches := cmdPattern.FindAllStringSubmatch(cmdPart, -1)

		var commands []string
		for _, cm := range cmdMatches {
			if len(cm) > 1 {
				cmd := strings.TrimSpace(cm[1])
				if cmd != "" {
					commands = append(commands, cmd)
				}
			}
		}

		if len(commands) > 0 {
			results = append(results, VerificationCommands{
				Repo:     strings.ToLower(repo),
				Commands: commands,
			})
		}
	}

	return results
}

// GetVerificationCommandsForRepo returns verification commands for a specific repo
func GetVerificationCommandsForRepo(body, repoName string) []string {
	allCommands := ParseVerificationCommands(body)
	repoName = strings.ToLower(strings.TrimSpace(repoName))

	for _, vc := range allCommands {
		if vc.Repo == repoName {
			return vc.Commands
		}
	}

	// Fallback: if repo is empty or "root", try to find root commands
	if repoName == "" || repoName == "root" {
		for _, vc := range allCommands {
			if vc.Repo == "root" {
				return vc.Commands
			}
		}
	}

	return nil
}
