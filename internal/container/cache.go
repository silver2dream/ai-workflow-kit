package container

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// LabelIssue is the label of a lane's volumes (its cache, and its worktree's
// where that is in a volume) that says its issue.
const LabelIssue = "awkit.issue"

// CacheVolume is the name of a lane's cache volume (design.md §5.8, 3.3b):
// what its verify container and its agents with a shell keep of the
// toolchains (modules, packages, builds), for as long as the lane lives.
func CacheVolume(project string, issue int) string {
	return fmt.Sprintf("awkit-cache-%s-%d", project, issue)
}

// EnsureCache makes a lane's cache volume, or finds it made. Docker fills a
// new volume with what the image has at its mount point, owner and all, the
// first time a container mounts it: the agent user writes in it.
func EnsureCache(ctx context.Context, d Docker, project string, issue int) (string, error) {
	name := CacheVolume(project, issue)
	if err := ensureVolume(ctx, d, name, project, issue); err != nil {
		return "", fmt.Errorf("the cache volume %s could not be made: %w", name, err)
	}
	return name, nil
}

// RemoveCache removes a lane's cache volume; one that is not there is
// removed already.
func RemoveCache(ctx context.Context, d Docker, project string, issue int) error {
	name := CacheVolume(project, issue)
	if _, err := d.Output(ctx, "volume", "rm", "--force", name); err != nil && !notFound(err) {
		return fmt.Errorf("the cache volume %s could not be removed: %w", name, err)
	}
	return nil
}

// SweepCaches removes the project's volumes of the lanes keep does not keep
// (ended, or not in the engine's hands), their caches and their worktrees'
// volumes alike, and says which it removed. One whose issue cannot be read is
// removed: no lane is its.
func SweepCaches(ctx context.Context, d Docker, project string, keep func(issue int) bool) ([]string, error) {
	out, err := d.Output(ctx, "volume", "ls", "--filter", "label="+LabelProject+"="+project, "--format", "{{.Name}}\t{{.Label \""+LabelIssue+"\"}}")
	if err != nil {
		return nil, fmt.Errorf("the cache volumes could not be listed: %w", err)
	}
	var removed []string
	var failed []error
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, label, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if name == "" {
			continue
		}
		if issue, err := strconv.Atoi(strings.TrimSpace(label)); err == nil && keep(issue) {
			continue
		}
		if _, err := d.Output(ctx, "volume", "rm", "--force", name); err != nil && !notFound(err) {
			failed = append(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		removed = append(removed, name)
	}
	return removed, errors.Join(failed...)
}
