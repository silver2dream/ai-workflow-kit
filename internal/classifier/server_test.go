package classifier

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// python3 is a Python 3 of this computer, or "".
func python3() string {
	for _, name := range []string{"python3", "python"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		// A name that is on the PATH and runs nothing (the stand-in Windows
		// puts there) is no Python.
		out, err := exec.Command(path, "-c", "import sys; print(sys.version_info >= (3, 9))").Output()
		if err == nil && strings.TrimSpace(string(out)) == "True" {
			return path
		}
	}
	return ""
}

// TestServerScript runs the tests of the sidecar's server (server_test.py)
// against the server this package builds into its images: how a long text
// is cut into windows, what is made of what a model says, and the lines it
// reads and writes. They need a Python 3 and no model. Without a Python the
// test is skipped on a person's computer, and fails where CI runs: there it
// must not pass unrun.
func TestServerScript(t *testing.T) {
	python := python3()
	if python == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Python 3 on the PATH: the tests of the sidecar's server (server_test.py) cannot run")
		}
		t.Skip("no Python 3 on the PATH: the tests of the sidecar's server (server_test.py) are not run")
	}
	tests, err := os.ReadFile("server_test.py")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"server.py": serverScript, "server_test.py": tests} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(python, "-B", "-m", "unittest", "server_test")
	cmd.Dir = dir
	// The variables the server reads are the test's to set, not this
	// computer's.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AWKIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the server's tests failed (%v):\n%s", err, out)
	}
	ran := regexp.MustCompile(`Ran (\d+) tests?`).FindSubmatch(out)
	if ran == nil || string(ran[1]) == "0" || !strings.Contains(string(out), "\nOK") {
		t.Fatalf("the server's tests did not run:\n%s", out)
	}
	t.Logf("%s (%s)", strings.TrimSpace(string(ran[0])), python)
}
