package container

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A lane's worktree in a volume (design.md §5.8, "設計（3.5）"): where a
// folder of this computer bound into a container is slow (Docker Desktop on
// Windows: 10 to 700 times a volume, measured), the lane's containers work
// in a volume instead, which awkit keeps in step with the worktree.

// WorkVolume is the name of the volume a lane's containers have at Work.
func WorkVolume(project string, issue int) string {
	return fmt.Sprintf("awkit-work-%s-%d", project, issue)
}

// SyncVolume is the name of the volume that holds the git folder a lane's
// work volume is kept in step by. No container of an agent's or of the
// project's commands mounts it.
func SyncVolume(project string, issue int) string {
	return fmt.Sprintf("awkit-sync-%s-%d", project, issue)
}

// EnsureWork makes a lane's work volume and the volume of its sync, or finds
// them made. It says their names, and whether either was made now: a volume
// made now holds nothing of what the other, or this computer, says it does.
func EnsureWork(ctx context.Context, d Docker, project string, issue int) (work, sync string, made bool, err error) {
	work, sync = WorkVolume(project, issue), SyncVolume(project, issue)
	for _, name := range []string{work, sync} {
		there, _ := d.Output(ctx, "volume", "inspect", "--format", "{{.Name}}", name)
		if strings.TrimSpace(there) == name {
			continue
		}
		made = true
		if err := ensureVolume(ctx, d, name, project, issue); err != nil {
			return "", "", false, fmt.Errorf("the volume %s could not be made: %w", name, err)
		}
	}
	return work, sync, made, nil
}

// RemoveWork removes a lane's work volume and the volume of its sync; one
// that is not there is removed already.
func RemoveWork(ctx context.Context, d Docker, project string, issue int) error {
	var failed []error
	for _, name := range []string{WorkVolume(project, issue), SyncVolume(project, issue)} {
		if _, err := d.Output(ctx, "volume", "rm", "--force", name); err != nil && !notFound(err) {
			failed = append(failed, fmt.Errorf("the volume %s could not be removed: %w", name, err))
		}
	}
	return errors.Join(failed...)
}

// ensureVolume makes a volume of a lane's, or finds it made, with the labels
// a sweep finds it by.
func ensureVolume(ctx context.Context, d Docker, name, project string, issue int) error {
	_, err := d.Output(ctx, "volume", "create",
		"--label", LabelProject+"="+project,
		"--label", LabelIssue+"="+strconv.Itoa(issue),
		name)
	return err
}
