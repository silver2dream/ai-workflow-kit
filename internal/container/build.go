package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Docker runs the docker CLI. Run gives it in (nil for nothing) and
// streams what it says to out; Output returns what it printed.
type Docker interface {
	Run(ctx context.Context, in io.Reader, out io.Writer, args ...string) error
	Output(ctx context.Context, args ...string) (string, error)
}

// CLI is the docker on PATH.
type CLI struct{}

func (CLI) Run(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
	return cmd.Run()
}

func (CLI) Output(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			return stdout.String(), fmt.Errorf("%w: %s", err, said)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// StateFile keeps what the last build of a project's image found in it.
const StateFile = layout.StateDir + "/agent-image.json"

// Built is what a build of an image found in it: its tag, the version of
// each CLI and toolchain it holds, when.
type Built struct {
	Image    string            `json:"image"`
	Versions map[string]string `json:"versions"`
	At       time.Time         `json:"at"`
}

// ReadBuilt is what the last build of the project's image found; nil when
// none was kept.
func ReadBuilt(root string) (*Built, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(StateFile)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b Built
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", StateFile, err)
	}
	return &b, nil
}

// Exists says whether docker has an image.
func Exists(ctx context.Context, d Docker, image string) (bool, error) {
	out, err := d.Output(ctx, "image", "ls", "--quiet", image)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// BuildOptions are how a build goes: Pull pulls the images it is made of
// again (their tags move on with security fixes) and builds anew; Force
// builds what is there already.
type BuildOptions struct {
	Pull, Force bool
	Out         io.Writer
	Now         func() time.Time
}

// Build builds a project's image, unless it is there already, and runs
// each CLI and toolchain in it without a network: one that does not run is
// a build that failed. What they said is kept in StateFile. It says whether
// it built.
func Build(ctx context.Context, d Docker, root string, p *Plan, o BuildOptions) (bool, *Built, error) {
	out := o.Out
	if out == nil {
		out = io.Discard
	}
	if !o.Pull && !o.Force {
		there, err := Exists(ctx, d, p.Image)
		if err != nil {
			return false, nil, fmt.Errorf("docker cannot be asked for its images: %w", err)
		}
		if there {
			b, err := ReadBuilt(root)
			if err == nil && b != nil && b.Image == p.Image {
				return false, b, nil
			}
			// There, and nothing kept of it: it is tried.
			b, err = smoke(ctx, d, root, p, o)
			return false, b, err
		}
	}
	dir, err := os.MkdirTemp("", "awkit-image-")
	if err != nil {
		return false, nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(p.Dockerfile), 0o644); err != nil {
		return false, nil, err
	}
	args := []string{"build", "--tag", p.Base, "--label", "org.awkit.image=agent"}
	if o.Pull {
		args = append(args, "--pull")
	}
	if err := d.Run(ctx, nil, out, append(args, dir)...); err != nil {
		return false, nil, fmt.Errorf("the image could not be built: %w", err)
	}
	if p.Extension != nil {
		// Its Dockerfile is given on stdin, after a line that has docker
		// not warn of its ARG without a default: awkit always gives it.
		ext := filepath.Join(root, filepath.FromSlash(ExtensionDir))
		dockerfile := io.MultiReader(strings.NewReader(skipArgCheck+"\n"), bytes.NewReader(p.Extension["Dockerfile"]))
		args := []string{"build", "--tag", p.Image, "--label", "org.awkit.image=agent", "--build-arg", BaseArg + "=" + p.Base, "--file", "-", ext}
		if err := d.Run(ctx, dockerfile, out, args...); err != nil {
			return false, nil, fmt.Errorf("the project's extension (%s/Dockerfile) could not be built: %w", ExtensionDir, err)
		}
	}
	b, err := smoke(ctx, d, root, p, o)
	return true, b, err
}

// skipArgCheck is the parser directive that has docker not warn of an ARG
// without a default in FROM (docker that has no build checks takes it for
// a comment).
const skipArgCheck = "# check=skip=InvalidDefaultArgInFrom"

// smoke runs each CLI and toolchain of an image without a network, as the
// agent user, and keeps what they said.
func smoke(ctx context.Context, d Docker, root string, p *Plan, o BuildOptions) (*Built, error) {
	checks := [][2]string{{"claude", "claude --version"}, {"codex", "codex --version"}, {"node", "node --version"}, {"git", "git --version"}, {"socat", "socat -V | grep -m1 'socat version'"}}
	if p.Toolchains.Agy {
		checks = append(checks, [2]string{"agy", "agy --version"})
	}
	if p.Toolchains.Go != "" {
		checks = append(checks, [2]string{"go", "go version"})
	}
	if p.Toolchains.Dotnet != "" {
		checks = append(checks, [2]string{"dotnet", "dotnet --version"})
	}
	if p.Toolchains.Python {
		checks = append(checks, [2]string{"python", "python3 --version"}, [2]string{"uv", "uv --version"})
	}
	var script strings.Builder
	script.WriteString("set -e\n")
	for _, c := range checks {
		fmt.Fprintf(&script, "printf '%%s=' %s; %s 2>&1 | head -n 1\n", c[0], c[1])
	}
	said, err := d.Output(ctx, "run", "--rm", "--network", "none", "--user", "1000:1000", "--entrypoint", "bash", p.Image, "-c", script.String())
	if err != nil {
		return nil, fmt.Errorf("the image was built, and does not run what its agents need: %w", err)
	}
	b := &Built{Image: p.Image, Versions: map[string]string{}, At: time.Now().UTC()}
	if o.Now != nil {
		b.At = o.Now().UTC()
	}
	for _, line := range strings.Split(strings.TrimSpace(said), "\n") {
		name, version, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			b.Versions[name] = strings.TrimSpace(version)
		}
	}
	for _, c := range checks {
		if b.Versions[c[0]] == "" {
			return nil, fmt.Errorf("the image was built, and %s does not run in it (it said: %s)", c[0], strings.TrimSpace(said))
		}
	}
	data, _ := json.MarshalIndent(b, "", "  ")
	path := filepath.Join(root, filepath.FromSlash(StateFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return b, err
	}
	return b, os.WriteFile(path, append(data, '\n'), 0o644)
}

// Status is where a project's image is: whether docker answers, whether the
// image is built, and what its last build found.
type Status struct {
	Plan *Plan
	// Docker is what keeps docker from being asked; "" when it answers.
	Docker string
	Built  bool
	Last   *Built
}

// StatusOf asks docker about a project's image. It starts no container: the
// workbench's health check asks it every time.
func StatusOf(ctx context.Context, d Docker, root string, p *Plan) Status {
	s := Status{Plan: p}
	if _, err := exec.LookPath("docker"); err != nil && isCLI(d) {
		s.Docker = "docker is not installed"
		return s
	}
	if _, err := d.Output(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		s.Docker = "docker does not answer (is Docker Desktop running?): " + err.Error()
		return s
	}
	there, err := Exists(ctx, d, p.Image)
	if err != nil {
		s.Docker = "docker cannot be asked for its images: " + err.Error()
		return s
	}
	s.Built = there
	if last, err := ReadBuilt(root); err == nil && last != nil && last.Image == p.Image {
		s.Last = last
	}
	return s
}

func isCLI(d Docker) bool {
	_, ok := d.(CLI)
	return ok
}
