package agent

import (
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

	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
)

// Container runs an agent in its dispatch's container instead of on this
// computer (design.md §5.8, "設計（3.3）"): the worktree mounted at /work,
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
}

// Mount is a folder or file of this computer mounted into the container.
type Mount struct {
	Source, Target string
	ReadOnly       bool
}

// Facts are what the CLIs of an image say of themselves.
type Facts struct {
	ClaudeHelp, ClaudeVersion, CodexHelp string
}

// Where a container finds the worktree and the run's files.
const (
	ContainerWork = "/work"
	ContainerRun  = "/awkit/run"
	// containerHome is the agent user's home, a tmpfs of the container.
	containerHome = "/home/agent"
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

// containerized is the invocation that runs inv in the envelope's container.
// The CLI's arguments that name the run's files name them as the container
// sees them.
func containerized(env Envelope, inv invocation, runDir string, name string) invocation {
	c := env.Container
	args := []string{"run", "--rm", "--interactive", "--name", name}
	for _, label := range c.Labels {
		args = append(args, "--label", label)
	}
	args = append(args,
		"--network", c.Network,
		"--user", "1000:1000",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--read-only",
		// Tests build and run binaries in /tmp; the home holds the CLIs'
		// state of the run, and goes with the container.
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=2g",
		"--tmpfs", containerHome+":rw,nosuid,nodev,uid=1000,gid=1000,mode=0700,size=512m",
		"--workdir", ContainerWork,
	)
	args = append(args, c.Limits...)
	mounts := append([]Mount{
		{Source: env.Dir, Target: ContainerWork, ReadOnly: c.ReadOnly},
		{Source: runDir, Target: ContainerRun},
	}, c.Mounts...)
	for _, m := range mounts {
		spec := "type=bind,source=" + m.Source + ",target=" + m.Target
		if m.ReadOnly {
			spec += ",readonly"
		}
		args = append(args, "--mount", spec)
	}
	for _, kv := range append([]string{"HOME=" + containerHome}, c.Env...) {
		args = append(args, "--env", kv)
	}
	// The CLI is the image's, by its name there, whatever runs it here.
	program := inv.program
	switch env.Profile.Backend {
	case ClaudeCode:
		program = "claude"
	case Codex:
		program = "codex"
	}
	args = append(args, c.Image, program)
	for _, a := range inv.args {
		args = append(args, containerPath(runDir, a))
	}
	return invocation{program: dockerProgram, args: args, stdin: inv.stdin, env: os.Environ(), settings: inv.settings, unenforced: inv.unenforced}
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
			if err := copyFile(path, target); err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", rel, err))
			}
		}
		return nil
	})
	return errors.Join(failed...)
}

// copyFile copies a file, at most keptFileBytes of it. A copy that was not
// all written, its close included, is removed: a part of a file is not kept
// as the file.
func copyFile(from, to string) error {
	in, err := os.Open(from)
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
