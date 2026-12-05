package container

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// thereDocker is a docker that has the volumes it was asked to make, and
// those it is given.
type thereDocker struct {
	calls [][]string
	there map[string]bool
	fail  map[string]error // by the volume's name
}

func (d *thereDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }

func (d *thereDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	name := args[len(args)-1]
	switch args[1] {
	case "inspect":
		if !d.there[name] {
			return "", errors.New("Error response from daemon: get " + name + ": no such volume")
		}
		return name + "\n", nil
	case "create":
		if err := d.fail[name]; err != nil {
			return "", err
		}
		d.there[name] = true
	case "rm":
		if err := d.fail[name]; err != nil {
			return "", err
		}
		delete(d.there, name)
	}
	return "", nil
}

// A lane's worktree has two volumes of its own, named and labeled for its
// project and issue as its cache is: the one its containers work in, and the
// one of the sync's git folder. Making them says whether either was made
// now, and they go together.
func TestWorkVolumes(t *testing.T) {
	ctx := context.Background()
	d := &thereDocker{there: map[string]bool{}}
	work, sync, made, err := EnsureWork(ctx, d, "p1", 42)
	if err != nil || work != "awkit-work-p1-42" || sync != "awkit-sync-p1-42" || !made {
		t.Fatalf("made %q and %q (made now: %v), %v", work, sync, made, err)
	}
	if work != WorkVolume("p1", 42) || sync != SyncVolume("p1", 42) || work == CacheVolume("p1", 42) || sync == CacheVolume("p1", 42) {
		t.Fatalf("the names: %q, %q", work, sync)
	}
	var created [][]string
	for _, c := range d.calls {
		if c[1] == "create" {
			created = append(created, c)
		}
	}
	if len(created) != 2 ||
		!slices.Equal(created[0], []string{"volume", "create", "--label", "awkit.project=p1", "--label", "awkit.issue=42", "awkit-work-p1-42"}) ||
		!slices.Equal(created[1], []string{"volume", "create", "--label", "awkit.project=p1", "--label", "awkit.issue=42", "awkit-sync-p1-42"}) {
		t.Fatalf("the volumes made: %v", created)
	}

	// Both there: nothing is made, and it says so.
	d.calls = nil
	if _, _, made, err := EnsureWork(ctx, d, "p1", 42); err != nil || made {
		t.Fatalf("volumes that are there: made now %v, %v", made, err)
	}
	if slices.ContainsFunc(d.calls, func(c []string) bool { return c[1] == "create" }) {
		t.Fatalf("volumes that are there were made again: %v", d.calls)
	}
	// One of them gone (a prune): it is made, and it says so, whichever.
	for _, gone := range []string{work, sync} {
		delete(d.there, gone)
		if _, _, made, err := EnsureWork(ctx, d, "p1", 42); err != nil || !made || !d.there[gone] {
			t.Fatalf("with %s gone: made now %v, %v", gone, made, err)
		}
	}
	// Another lane's are another's.
	if other, _, made, _ := EnsureWork(ctx, d, "p1", 43); other != "awkit-work-p1-43" || !made {
		t.Fatalf("another lane's: %q, made now %v", other, made)
	}
	// A volume that cannot be made says which.
	bad := &thereDocker{there: map[string]bool{}, fail: map[string]error{"awkit-sync-p1-42": errors.New("no space left")}}
	if _, _, _, err := EnsureWork(ctx, bad, "p1", 42); err == nil || !strings.Contains(err.Error(), "awkit-sync-p1-42") || !strings.Contains(err.Error(), "no space left") {
		t.Fatalf("a volume that cannot be made: %v", err)
	}

	// They are removed together; one that is gone is removed already, and
	// one that cannot be removed says which while the other still goes.
	if err := RemoveWork(ctx, d, "p1", 42); err != nil || d.there[work] || d.there[sync] || !d.there["awkit-work-p1-43"] {
		t.Fatalf("removed: %v, left %v", err, d.there)
	}
	gone := &thereDocker{there: map[string]bool{}, fail: map[string]error{"awkit-work-p1-42": errors.New("Error: No such volume: awkit-work-p1-42")}}
	if err := RemoveWork(ctx, gone, "p1", 42); err != nil {
		t.Fatalf("volumes that are gone: %v", err)
	}
	held := &thereDocker{there: map[string]bool{work: true, sync: true}, fail: map[string]error{work: errors.New("volume is in use")}}
	if err := RemoveWork(ctx, held, "p1", 42); err == nil || !strings.Contains(err.Error(), work) || held.there[sync] {
		t.Fatalf("a volume in use: %v, left %v", err, held.there)
	}
	for _, c := range held.calls {
		if !slices.Equal(c[:3], []string{"volume", "rm", "--force"}) {
			t.Fatalf("a volume removed by %v", c)
		}
	}
}
