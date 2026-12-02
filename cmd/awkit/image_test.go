package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cliDocker answers as docker would, building and running what it is asked.
type cliDocker struct {
	down   bool
	images map[string]bool
	asked  []string
}

func (d *cliDocker) Run(_ context.Context, _ io.Reader, out io.Writer, args ...string) error {
	d.asked = append(d.asked, strings.Join(args, " "))
	for i, a := range args {
		if a == "--tag" {
			d.images[args[i+1]] = true
		}
	}
	io.WriteString(out, "#1 DONE\n")
	return nil
}

func (d *cliDocker) Output(_ context.Context, args ...string) (string, error) {
	d.asked = append(d.asked, strings.Join(args, " "))
	switch args[0] {
	case "version":
		if d.down {
			return "", io.ErrUnexpectedEOF
		}
		return "29.4.2", nil
	case "image":
		if d.images[args[len(args)-1]] {
			return "sha256:abc", nil
		}
		return "", nil
	case "run":
		return "claude=2.1.332 (Claude Code)\ncodex=codex-cli 0.171.0\nnode=v22.23.5\ngit=git version 2.47.3\nsocat=socat version 1.8.0.3 on 2025\ngo=go version go1.27.4 linux/amd64\n", nil
	}
	return "", nil
}

func imageProject(t *testing.T) *cliDocker {
	t.Helper()
	dir := inNewDir(t)
	if err := os.MkdirAll(filepath.Join(dir, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := "version: \"1.0\"\nproject: {name: x, type: single-repo}\nrepos:\n  - {name: root, path: ./, type: root, language: go}\ngit: {integration_branch: develop}\n"
	if err := os.WriteFile(filepath.Join(dir, ".ai", "config.yaml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	d := &cliDocker{images: map[string]bool{}}
	was := imageDocker
	imageDocker = d
	t.Cleanup(func() { imageDocker = was })
	return d
}

func image(args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	code := runImage(args, &out, &errs)
	return code, out.String(), errs.String()
}

// awkit image: the Dockerfile, the image's status, and its build.
func TestCmdImage(t *testing.T) {
	d := imageProject(t)
	code, out, _ := image("dockerfile")
	if code != 0 || !strings.Contains(out, "FROM golang:1.27 AS go\n") || !strings.Contains(out, "USER agent\n") {
		t.Fatalf("dockerfile %d:\n%s", code, out)
	}

	code, out, _ = image()
	if code != 0 || !strings.Contains(out, "Holds     Node 22, Go 1.27; Claude Code ") || !strings.Contains(out, "Built     no: awkit image build builds it") {
		t.Errorf("status %d:\n%s", code, out)
	}

	code, out, errs := image("build")
	if code != 0 || !strings.Contains(out, "\nBuilt awkit-agent:") || !strings.Contains(out, "          go      go version go1.27.4 linux/amd64\n") {
		t.Fatalf("build %d:\n%s%s", code, out, errs)
	}
	code, out, _ = image("build")
	if code != 0 || !strings.Contains(out, "It is built already (awkit image build --pull builds it anew)") {
		t.Errorf("again %d:\n%s", code, out)
	}
	d.asked = nil
	if code, _, _ := image("build", "--pull"); code != 0 || !strings.Contains(strings.Join(d.asked, "\n"), "build --tag awkit-agent:") || !strings.Contains(strings.Join(d.asked, "\n"), " --pull ") {
		t.Errorf("pull %d: %v", code, d.asked)
	}
	code, out, _ = image()
	if code != 0 || !strings.Contains(out, "Built     yes, tried ") || !strings.Contains(out, "          claude  2.1.332 (Claude Code)\n") {
		t.Errorf("built %d:\n%s", code, out)
	}

	d.down = true
	if code, out, _ := image(); code != 1 || !strings.Contains(out, "Docker    docker does not answer") {
		t.Errorf("no docker %d:\n%s", code, out)
	}
	if code, _, errs := image("pull"); code != 2 || !strings.Contains(errs, `there is no "pull"`) {
		t.Errorf("unknown %d: %s", code, errs)
	}
	if code, _, errs := image("dockerfile", "--pull"); code != 2 || !strings.Contains(errs, "--pull goes with build") {
		t.Errorf("pull alone %d: %s", code, errs)
	}
}

// An extension that does not start from awkit's image is said, and nothing
// is built.
func TestCmdImage_ABadExtension(t *testing.T) {
	d := imageProject(t)
	if err := os.MkdirAll(filepath.Join(".ai", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(".ai", "agent", "Dockerfile"), []byte("FROM node:22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs := image("build")
	if code != 1 || !strings.Contains(errs, ".ai/agent/Dockerfile: it starts from awkit's image") || len(d.asked) != 0 {
		t.Errorf("%d: %s; asked %v", code, errs, d.asked)
	}
}
