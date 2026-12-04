package container

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// A runc older than the release of its line that closed an escape is behind
// it; one of a line that has no such release is said so; a later line has
// every fix.
func TestEscapesBehind(t *testing.T) {
	cves := func(behind []Behind) string {
		var names []string
		for _, b := range behind {
			names = append(names, b.CVE+" needs "+b.Needs)
		}
		return strings.Join(names, " | ")
	}
	const leak, races, restore = "CVE-2024-21626", "CVE-2025-31133, CVE-2025-52565, CVE-2025-52881", "CVE-2026-119101"
	for version, want := range map[string]string{
		"1.6.0":          "",
		"1.7.2":          "",
		"2.0.0":          "",
		"1.5.3":          "",
		"1.5.2":          restore + " needs 1.5.3",
		"1.4.4":          "",
		"1.4.3":          restore + " needs 1.4.4",
		"1.3.7":          "",
		"1.3.5":          restore + " needs 1.3.7",
		"1.3.3":          restore + " needs 1.3.7",
		"1.3.2":          races + " needs 1.3.3 | " + restore + " needs 1.3.7",
		"1.2.8":          restore + " needs ",
		"1.2.7":          races + " needs 1.2.8 | " + restore + " needs ",
		"1.1.12":         races + " needs  | " + restore + " needs ",
		"1.1.11":         leak + " needs 1.1.12 | " + races + " needs  | " + restore + " needs ",
		"1.0.3":          leak + " needs  | " + races + " needs  | " + restore + " needs ",
		"v1.3.7":         "",
		"1.3.7-0ubuntu1": "",
		"1.3.7+ds1-2":    "",
		"1.3.7-rc.1":     restore + " needs 1.3.7",
		"1.4.0-rc.2":     races + " needs 1.4.0 | " + restore + " needs 1.4.4",
		"1.6.0-rc.1":     restore + " needs 1.6.0",
		" 1.5.3\n":       "",
	} {
		behind, ok := EscapesBehind(version)
		if !ok || cves(behind) != want {
			t.Errorf("runc %q: %q (read %v), want %q", version, cves(behind), ok, want)
		}
	}
	for _, version := range []string{"", "unknown", "1.3", "dev"} {
		if behind, ok := EscapesBehind(version); ok || behind != nil {
			t.Errorf("a version that cannot be read (%q): %v, %v", version, behind, ok)
		}
	}
	// The list says when it was looked at, and of each escape what it is.
	if EscapesReviewed == "" {
		t.Error("the list does not say when it was reviewed")
	}
	for _, e := range KnownEscapes {
		if e.CVE == "" || e.What == "" || e.Since == "" || len(e.Fixed) == 0 {
			t.Errorf("an escape that is not said whole: %+v", e)
		}
	}
}

// versionDocker answers `docker version` with what it is given.
type versionDocker struct {
	out string
	err error
}

func (d versionDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }
func (d versionDocker) Output(_ context.Context, args ...string) (string, error) {
	if len(args) == 3 && args[0] == "version" && args[2] == "{{json .Server}}" {
		return d.out, d.err
	}
	return "", errors.New("not asked")
}

// What docker runs containers with is what its server says: the Engine's
// version, and runc's among its components.
func TestRuntimeOf(t *testing.T) {
	const desktop = `{"Platform":{"Name":"Docker Desktop"},"Version":"29.4.2","Components":[{"Name":"Engine","Version":"29.4.2"},{"Name":"containerd","Version":"v2.2.3"},{"Name":"runc","Version":"1.3.5"},{"Name":"docker-init","Version":"0.19.0"}]}`
	got, err := RuntimeOf(t.Context(), versionDocker{out: desktop})
	if err != nil || got != (Runtime{Engine: "29.4.2", Runc: "1.3.5"}) {
		t.Fatalf("RuntimeOf = %+v, %v", got, err)
	}
	// A server that names no runc: said as it is, not guessed.
	got, err = RuntimeOf(t.Context(), versionDocker{out: `{"Version":"5.2.0","Components":[{"Name":"Podman Engine","Version":"5.2.0"}]}`})
	if err != nil || got != (Runtime{Engine: "5.2.0"}) {
		t.Fatalf("a server with no runc: %+v, %v", got, err)
	}
	if _, err := RuntimeOf(t.Context(), versionDocker{err: errors.New("cannot connect")}); err == nil {
		t.Error("a docker that does not answer is no error")
	}
	if _, err := RuntimeOf(t.Context(), versionDocker{out: "not json"}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("an answer that is not JSON: %v", err)
	}
}
