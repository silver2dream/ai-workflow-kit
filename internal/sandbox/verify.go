package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
)

// cache is the lane's cache volume, made the first time it is needed.
func (s *Sandbox) cache(ctx context.Context, issue int) (string, error) {
	return container.EnsureCache(ctx, s.docker, s.project, issue)
}

// DropCache removes a lane's volumes, its cache and what its worktree had
// in one (work.go), with what this computer kept of that: the lane ended. A
// volume a container still mounts is not removed; the next engine's sweep
// is.
func (s *Sandbox) DropCache(ctx context.Context, issue int) error {
	return errors.Join(container.RemoveCache(ctx, s.docker, s.project, issue), s.dropWork(ctx, issue))
}

// SweepCaches removes the volumes of the lanes keep does not keep, and what
// this computer kept of their worktrees' volumes: those that ended while no
// engine was there to remove theirs. It says the volumes it removed.
func (s *Sandbox) SweepCaches(ctx context.Context, keep func(issue int) bool) ([]string, error) {
	removed, err := container.SweepCaches(ctx, s.docker, s.project, keep)
	return removed, errors.Join(err, s.sweepWork(keep))
}

// Verify runs a command of a lane's worktree in its verify container
// (design.md §5.8, 3.3b): the code an agent wrote, run where it reaches the
// package sources through the proxy and nothing else, with no login, the
// worktree writable at /work, the lane's cache at /cache. It says what the
// command printed, standard output and error together, and how it ended:
// as running it in sh on this computer would. At ctx's end the container is
// removed, which stopping docker's CLI does not do. Where the worktree is in
// a volume (work.go), what the command wrote is brought to the worktree
// before Verify returns, and a command whose writes cannot be did not pass.
func (s *Sandbox) Verify(ctx context.Context, issue int, dir, command string) (output string, err error) {
	b := &box{}
	defer b.close()
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("the verify container could not be made: %w", err)
	}
	view, err := s.gitOf(ctx, dir, b.shieldDir)
	if err != nil {
		return fail(err)
	}
	// A worktree the container has in a volume is not mounted from here,
	// however deep it is.
	if s.goos == "windows" && (view == nil || !view.volume) {
		if err := container.CheckMountDepth("the worktree", dir); err != nil {
			return fail(err)
		}
	}
	volume, err := s.cache(ctx, issue)
	if err != nil {
		return fail(err)
	}
	dispatch, err := s.network(ctx, b, egress.Spec{Role: egress.RoleVerify}, issue, nil)
	if err != nil {
		return fail(err)
	}
	tree := container.Mount{Source: dir, Target: container.Work}
	if in, err := b.volumeOf(ctx, s, issue, dir, view, true); err != nil {
		return fail(err)
	} else if in != "" {
		tree.Source, tree.Volume = in, true
	}
	mounts := []container.Mount{
		tree,
		{Source: s.certPath, Target: container.CAPath, ReadOnly: true},
		{Source: volume, Target: container.Cache, Volume: true},
	}
	env := container.AgentEnv()
	if view != nil {
		mounts = append(mounts, view.mounts...)
		env = append(env, view.env...)
	}
	if s.goos == "windows" {
		for _, m := range mounts {
			if m.Volume {
				continue
			}
			if err := container.CheckMountDepth("the folder for "+m.Target, m.Source); err != nil {
				return fail(err)
			}
		}
	}
	name := "awkit-verify-" + dispatch
	// Made, checked with docker, and only then started: a container that
	// is not the one asked for runs no command of the project's.
	if err := container.Make(ctx, s.docker, container.RunSpec{
		Name: name, Image: s.image, Labels: s.labels(), Network: b.egress.Network,
		Mounts: mounts, Env: env, Limits: s.limits,
	}, "sh", "-c", command); err != nil {
		return fail(err)
	}
	var out bytes.Buffer
	err = s.docker.Run(ctx, nil, &out, container.StartArgs(name)...)
	removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	s.docker.Output(removeCtx, "rm", "--force", name)
	if err != nil && ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	}
	// What the command wrote in the lane's volume is the worktree's now, or
	// the command did not pass.
	if taken := b.take(ctx); taken != nil {
		s.log("#%d: %v", issue, taken)
		return out.String(), taken
	}
	// The worktree's git pointers are as they were, or the command did not
	// pass, whatever it said.
	if changed := view.check(); changed != nil {
		s.changedPointer(issue, changed)
		return out.String(), changed
	}
	return out.String(), err
}
