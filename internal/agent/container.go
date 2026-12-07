package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
	"github.com/silver2dream/ai-workflow-kit/internal/confined"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// Container runs an agent in its dispatch's container instead of on this
// computer (design.md §5.8, "設計（3.3）"): the worktree at /work (the
// folder of this computer, or the volume the sandbox keeps in step with it),
// the run's files at /awkit/run, on a network that reaches nothing but the
// egress proxy, as the agent user with no Linux capability and a read-only
// root. What else it mounts and is told (the repository's .git read only,
// the proxy's authority, the placeholders of a login, git's settings) is the
// sandbox's to say, in Mounts and Env.
type Container struct {
	// Image is the agent image; Network the dispatch's network.
	Image, Network string
	// Name names the run's containers: one per try, Name-<try>.
	Name string
	// Labels are put on each container ("key=value").
	Labels []string
	// ReadOnly mounts the worktree read only (a role that only reads).
	ReadOnly bool
	// Work is the docker volume the container has at /work in place of the
	// envelope's folder, where the sandbox keeps the worktree in a volume
	// (design.md §5.8, "設計（3.5）"); empty binds the folder.
	Work string
	// Mounts are the other mounts.
	Mounts []Mount
	// Env is everything the agent is told: the proxy, the authority, the
	// placeholders, git.
	Env []string
	// Limits are docker's flags of what a container may use.
	Limits []string
	// Facts are what the image's CLIs say of themselves: a container runs
	// the image's CLI, whose version is the image's, not this computer's.
	Facts Facts
	// Checked takes the tool calls this computer's policy was asked about by
	// the container's hook since it was last taken (agy's: a run is held to
	// them when it ends, design.md §5.5, 5.2b); nil where no record is kept.
	Checked func() []agycli.Checked
}

// Mount is what a container mounts: a folder or file of this computer,
// or a volume of docker's (the lane's cache).
type Mount = container.Mount

// Facts are what the CLIs of an image say of themselves.
type Facts struct {
	ClaudeHelp, ClaudeVersion, CodexHelp string
}

// Where a container finds the worktree and the run's files.
const (
	ContainerWork = container.Work
	ContainerRun  = "/awkit/run"
)

// dockerProgram runs the containers; a variable for tests.
var dockerProgram = "docker"

func (env Envelope) claudeSupports(option string) bool {
	if env.Container != nil {
		return claudecli.HasOption(env.Container.Facts.ClaudeHelp, option)
	}
	return claudeSupports(option)
}

func (env Envelope) claudeMentions(word string) bool {
	if env.Container != nil {
		return strings.Contains(env.Container.Facts.ClaudeHelp, word)
	}
	return claudeMentions(word)
}

func (env Envelope) claudeAtLeast(major, minor, patch int) bool {
	if env.Container != nil {
		return claudecli.VersionAtLeast(env.Container.Facts.ClaudeVersion, major, minor, patch)
	}
	return claudeAtLeast(major, minor, patch)
}

func (env Envelope) codexSupports(option string) bool {
	if env.Container != nil {
		return strings.Contains(env.Container.Facts.CodexHelp, option)
	}
	return codexSupports(option)
}

// inside is a path of the run's files as the container sees it.
func (f runFiles) inside(env Envelope, path string) string {
	if env.Container == nil {
		return path
	}
	return containerPath(f.root, path)
}

// containerPath is a path under the run's folder as the container sees it;
// any other path is what it was.
func containerPath(runDir, path string) string {
	rel, err := filepath.Rel(runDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return path
	}
	if rel == "." {
		return ContainerRun
	}
	return ContainerRun + "/" + filepath.ToSlash(rel)
}

// containerOf is the container inv runs in, the envelope's, and the CLI's
// command in it. The CLI's arguments that name the run's files name them as
// the container sees them.
func containerOf(env Envelope, inv invocation, runDir string, name string) (container.RunSpec, []string) {
	c := env.Container
	work := Mount{Source: env.Dir, Target: ContainerWork, ReadOnly: c.ReadOnly}
	if c.Work != "" {
		work.Source, work.Volume = c.Work, true
	}
	mounts := append([]Mount{work, {Source: runDir, Target: ContainerRun}}, c.Mounts...)
	// The CLI is the image's, by its name there, whatever runs it here.
	program := inv.program
	switch env.Profile.Backend {
	case ClaudeCode:
		program = "claude"
	case Codex:
		program = "codex"
	case Agy:
		program = "agy"
	}
	command := []string{program}
	for _, a := range inv.args {
		command = append(command, containerPath(runDir, a))
	}
	return container.RunSpec{
		Name: name, Image: c.Image, Labels: c.Labels, Network: c.Network,
		Mounts: mounts, Env: c.Env, Limits: c.Limits,
	}, command
}

// containerNotAsAsked is the error of a container docker made that is not
// the one asked for: the run is refused, not failed.
var containerNotAsAsked = container.ErrNotAsAsked

// makeContainer makes a run's container and checks with docker that it is
// the one asked for, before the CLI is started in it (design.md §5.8, 3.3e).
// A variable for tests.
var makeContainer = func(ctx context.Context, spec container.RunSpec, command ...string) error {
	return container.Make(ctx, docker{}, spec, command...)
}

// started is the invocation that starts the container a run of inv was made
// for: docker, with what the CLI is given on standard input.
func started(inv invocation, name string) invocation {
	return invocation{program: dockerProgram, args: container.StartArgs(name), stdin: inv.stdin, env: os.Environ(), settings: inv.settings, unenforced: inv.unenforced}
}

// docker is the docker the runs' containers are made with (dockerProgram).
type docker struct{}

func (docker) Run(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, dockerProgram, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
	return cmd.Run()
}

func (docker) Output(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, dockerProgram, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			return stdout.String(), fmt.Errorf("%w: %s", err, said)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// keptFileBytes is the most of one file of a container's that is kept.
const keptFileBytes = 64 << 20

// keepFiles copies a container's run files into the run's folder, after its
// containers are gone: folders and regular files only, nothing a link names
// (a link the container made would name this computer's files here), and
// at most keptFileBytes of each. It goes on past a file it cannot keep, and
// says which it could not.
func keepFiles(from, to string) error {
	var failed []error
	filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(from, path)
		if err != nil || relErr != nil {
			failed = append(failed, fmt.Errorf("%s: %w", rel, errors.Join(err, relErr)))
			return nil
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			if err := os.MkdirAll(target, 0o755); err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", rel, err))
				return filepath.SkipDir
			}
		case d.Type().IsRegular():
			if err := copyFile(from, path, target); err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", rel, err))
			}
		}
		return nil
	})
	return errors.Join(failed...)
}

// copyFile copies a file of the folder root, at most keptFileBytes of it:
// opened under root, so that a link put where the file was since it was
// listed is not followed out of it. A copy that was not all written, its
// close included, is removed: a part of a file is not kept as the file.
func copyFile(root, from, to string) error {
	in, err := confined.Open(root, from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, keptFileBytes))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(to)
		return err
	}
	return nil
}

// removeContainer removes a run's container, which docker run's --rm does
// not when the run was stopped: the CLI that was killed was docker's, not
// the container.
func removeContainer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exec.CommandContext(ctx, dockerProgram, "rm", "--force", name).Run()
}
