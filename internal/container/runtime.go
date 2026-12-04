package container

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A container holds an agent only as well as what runs it. The escapes that
// were found are mostly runc's, and its version is not the Engine's: Docker
// Desktop and the distributions ship their own. `awkit doctor` says when
// the runc docker runs is older than the releases that fixed the escapes
// awkit knows of (design.md §5.8, 3.3e).

// EscapesReviewed is when KnownEscapes was last checked against runc's
// security advisories and Docker Engine's release notes. A list like this
// goes out of date: it says so with every answer.
const EscapesReviewed = "2026-12-04"

// Escape is a way out of a container that a release of runc closed.
type Escape struct {
	// CVE names it; What says what it lets a container or an image do.
	CVE, What string
	// Fixed is, for each release line of runc ("1.3"), its first release
	// that has the fix.
	Fixed map[string]string
	// Since is the release line from which every release has the fix.
	Since string
}

// KnownEscapes are the advisories of runc, rated high, that let a container
// or an image write to the computer it runs on. Not listed: the flaws of
// `docker cp` in the Engine itself, which awkit does not use.
var KnownEscapes = []Escape{
	{CVE: "CVE-2024-21626", What: "a leaked file descriptor lets a container's process reach this computer's files",
		Fixed: map[string]string{"1.1": "1.1.12"}, Since: "1.2"},
	{CVE: "CVE-2025-31133, CVE-2025-52565, CVE-2025-52881", What: "races in how a container's mounts are made let it write this computer's files",
		Fixed: map[string]string{"1.2": "1.2.8", "1.3": "1.3.3"}, Since: "1.4"},
	{CVE: "CVE-2026-119101", What: "restoring a checkpoint of a crafted image mounts a folder of this computer writable; awkit restores none, so it is not reached here",
		Fixed: map[string]string{"1.3": "1.3.7", "1.4": "1.4.4", "1.5": "1.5.3"}, Since: "1.6"},
}

// Runtime is what docker says it runs containers with.
type Runtime struct {
	// Engine is the server's version; Runc the version of its runc, "" when
	// docker names none.
	Engine, Runc string
}

// RuntimeOf asks docker what it runs containers with.
func RuntimeOf(ctx context.Context, d Docker) (Runtime, error) {
	out, err := d.Output(ctx, "version", "--format", "{{json .Server}}")
	if err != nil {
		return Runtime{}, err
	}
	var server struct {
		Version    string
		Components []struct{ Name, Version string }
	}
	if err := json.Unmarshal([]byte(out), &server); err != nil {
		return Runtime{}, fmt.Errorf("what docker says of its server cannot be read: %w", err)
	}
	r := Runtime{Engine: server.Version}
	for _, c := range server.Components {
		if strings.EqualFold(c.Name, "runc") {
			r.Runc = c.Version
		}
	}
	return r, nil
}

var runcVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(.*)$`)

// release is a version of runc: its line, its patch, and whether it is a
// release candidate of that patch.
type release struct {
	major, minor, patch int
	pre                 bool
}

func parseRelease(version string) (release, bool) {
	m := runcVersion.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return release{}, false
	}
	var r release
	r.major, _ = strconv.Atoi(m[1])
	r.minor, _ = strconv.Atoi(m[2])
	r.patch, _ = strconv.Atoi(m[3])
	// A release candidate comes before its release; what a distribution
	// adds after the version (1.2.8-0ubuntu1, 1.3.3+ds1) does not.
	r.pre = strings.HasPrefix(m[4], "-rc") || strings.HasPrefix(m[4], "~rc")
	return r, true
}

func (r release) line() string { return fmt.Sprintf("%d.%d", r.major, r.minor) }

// before says whether r is an earlier release than other.
func (r release) before(other release) bool {
	for _, pair := range [][2]int{{r.major, other.major}, {r.minor, other.minor}, {r.patch, other.patch}} {
		if pair[0] != pair[1] {
			return pair[0] < pair[1]
		}
	}
	return r.pre && !other.pre
}

// Behind is an escape the runc at hand does not have the fix of, and the
// release of its line that has it ("" when its line has none).
type Behind struct {
	Escape
	Needs string
}

// EscapesBehind says which of the known escapes a runc of this version is
// not fixed against. ok is false when the version cannot be read.
func EscapesBehind(version string) (behind []Behind, ok bool) {
	have, ok := parseRelease(version)
	if !ok {
		return nil, false
	}
	for _, e := range KnownEscapes {
		since, _ := parseRelease(e.Since + ".0")
		if !have.before(since) {
			continue
		}
		fixed, known := e.Fixed[have.line()]
		if !known && have.line() == e.Since {
			// A release candidate of the first release that has it.
			fixed, known = e.Since+".0", true
		}
		if !known {
			behind = append(behind, Behind{Escape: e})
			continue
		}
		if first, _ := parseRelease(fixed); have.before(first) {
			behind = append(behind, Behind{Escape: e, Needs: fixed})
		}
	}
	return behind, true
}
