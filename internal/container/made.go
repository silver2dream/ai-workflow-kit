package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A container of a dispatch is made, checked and only then started
// (design.md §5.8, 3.3e): `docker run` starts what it makes at once, and
// what was made is docker's to say. A docker that is not Docker, a daemon's
// defaults or a plugin of it can leave a flag out or add to what was asked;
// then nothing of the dispatch runs in it.

// CreateArgs are docker's arguments that make the container of a run
// without starting it: RunArgs', to create.
func CreateArgs(s RunSpec, command ...string) []string {
	args := RunArgs(s, command...)
	args[0] = "create"
	return args
}

// StartArgs are docker's arguments that start a container Make made, with
// what it prints and what it is given on standard input: what `docker run
// --interactive` did in one step.
func StartArgs(name string) []string {
	return []string{"start", "--attach", "--interactive", name}
}

// ErrNotAsAsked is the error of a container docker made that is not the one
// that was asked for: making it again would make the same, so it is a
// person's to look at, not a failure to try again.
var ErrNotAsAsked = errors.New("the container is not the one that was asked for")

// Make makes the container of a run and asks docker what it made: a
// container that is not the one asked for is removed, and the error (an
// ErrNotAsAsked) says in what. The container is started with StartArgs.
func Make(ctx context.Context, d Docker, s RunSpec, command ...string) error {
	if _, err := d.Output(ctx, CreateArgs(s, command...)...); err != nil {
		return fmt.Errorf("docker did not make the container %s: %w", s.Name, err)
	}
	remove := func() {
		removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		d.Output(removeCtx, "rm", "--force", s.Name)
	}
	out, err := d.Output(ctx, "inspect", "--type", "container", s.Name)
	if err != nil {
		remove()
		return fmt.Errorf("docker does not say what the container %s is, and nothing was started in it: %w", s.Name, err)
	}
	if err := s.Check([]byte(out)); err != nil {
		remove()
		return fmt.Errorf("%w (%s), and nothing was started in it: %w", ErrNotAsAsked, s.Name, err)
	}
	return nil
}

// inspected is what `docker inspect` says of a container, the part that is
// checked.
type inspected struct {
	Config struct {
		User string
	}
	HostConfig struct {
		CapAdd, CapDrop, SecurityOpt, Binds, VolumesFrom []string
		ReadonlyRootfs, Privileged, AutoRemove           bool
		NetworkMode, PidMode, IpcMode, UTSMode           string
		UsernsMode                                       string
		Memory, PidsLimit, NanoCpus                      int64
		Devices, DeviceRequests                          []json.RawMessage
		Tmpfs                                            map[string]string
	}
	Mounts []struct {
		Type, Source, Destination, Name string
		RW                              bool
	}
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
}

// Check says in what the container docker inspected (its answer, a list of
// one) is not the one the spec asks for: nil when it is that container.
func (s RunSpec) Check(inspect []byte) error {
	var list []inspected
	if err := json.Unmarshal(inspect, &list); err != nil {
		return fmt.Errorf("what docker says of it cannot be read: %w", err)
	}
	if len(list) != 1 {
		return fmt.Errorf("docker says of %d containers, not of one", len(list))
	}
	c, h := list[0], list[0].HostConfig
	var wrong []string
	say := func(format string, args ...any) { wrong = append(wrong, fmt.Sprintf(format, args...)) }

	if c.Config.User != AgentUser {
		say("its user is %q, not the agent's (%s)", c.Config.User, AgentUser)
	}
	if h.Privileged {
		say("it is privileged")
	}
	if !slices.ContainsFunc(h.CapDrop, func(c string) bool { return strings.EqualFold(c, "ALL") }) {
		say("it keeps Linux capabilities (dropped: %s)", listed(h.CapDrop))
	}
	if len(h.CapAdd) > 0 {
		say("it has the capability %s, which was not asked for", strings.Join(h.CapAdd, ", "))
	}
	noNew := false
	for _, opt := range h.SecurityOpt {
		switch {
		case opt == "no-new-privileges" || opt == "no-new-privileges:true" || opt == "no-new-privileges=true":
			noNew = true
		case strings.Contains(opt, "unconfined") || strings.Contains(opt, "disable"):
			say("its security option %q takes a confinement away", opt)
		}
	}
	if !noNew {
		say("its processes can gain privileges (no-new-privileges is not set)")
	}
	if !h.ReadonlyRootfs {
		say("its root is not read only")
	}
	if !h.AutoRemove {
		say("it is not removed when it ends")
	}
	if h.NetworkMode != s.Network {
		say("its network is %q, not the dispatch's (%s)", h.NetworkMode, s.Network)
	}
	for name := range c.NetworkSettings.Networks {
		if name != s.Network {
			say("it is on the network %s too", name)
		}
	}
	for what, mode := range map[string]string{"processes": h.PidMode, "IPC": h.IpcMode, "host name": h.UTSMode, "users": h.UsernsMode} {
		if mode == "host" || strings.HasPrefix(mode, "container:") {
			say("it shares its %s (%s)", what, mode)
		}
	}
	if len(h.Devices) > 0 || len(h.DeviceRequests) > 0 {
		say("it has devices of this computer")
	}
	if len(h.VolumesFrom) > 0 {
		say("it takes the volumes of %s", strings.Join(h.VolumesFrom, ", "))
	}
	if len(h.Binds) > 0 {
		say("it binds %s, which was not asked for", strings.Join(h.Binds, ", "))
	}

	// The mounts are the ones asked for, each as it was asked, and no other.
	asked := map[string]Mount{}
	for _, m := range s.Mounts {
		asked[m.Target] = m
	}
	seen := map[string]bool{}
	for _, m := range c.Mounts {
		want, ok := asked[m.Destination]
		if !ok {
			say("it mounts %s at %s, which was not asked for", firstOf(m.Name, m.Source), m.Destination)
			continue
		}
		seen[m.Destination] = true
		kind, source := "bind", m.Source
		if want.Volume {
			kind, source = "volume", m.Name
		}
		if m.Type != kind || !samePath(source, want.Source) {
			say("at %s it mounts %s (%s), not %s", m.Destination, firstOf(source, m.Source), m.Type, want.Source)
		}
		if m.RW == want.ReadOnly {
			say("its mount at %s is %s", m.Destination, map[bool]string{true: "writable, and was asked for read only", false: "read only, and was asked for writable"}[m.RW])
		}
	}
	for target := range asked {
		if !seen[target] {
			say("it does not mount %s", target)
		}
	}
	for at := range h.Tmpfs {
		if at != "/tmp" && at != Home {
			say("it has a tmpfs at %s, which was not asked for", at)
		}
	}
	for _, at := range []string{"/tmp", Home} {
		if _, ok := h.Tmpfs[at]; !ok {
			say("it has no tmpfs at %s", at)
		}
	}

	// What it may use is what was asked.
	limits := limitsOf(s.Limits)
	for _, l := range []struct {
		what      string
		got, want int64
	}{{"memory", h.Memory, limits.memory}, {"processes", h.PidsLimit, limits.pids}, {"CPUs (in billionths)", h.NanoCpus, limits.nanoCPUs}} {
		if l.want > 0 && l.got != l.want {
			say("its limit of %s is %d, not %d", l.what, l.got, l.want)
		}
	}
	if len(wrong) == 0 {
		return nil
	}
	sort.Strings(wrong)
	return errors.New(strings.Join(wrong, "; "))
}

func listed(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

var drive = regexp.MustCompile(`^[A-Za-z]:(/|$)`)

// desktopHost is where the virtual machine of Docker Desktop has this
// computer's files: /run/desktop/mnt/host/c/Users/me is C:\Users\me, and
// /host_mnt/Users/me is /Users/me. Docker Desktop names a bind's source
// there in some of its answers and as it was asked in the others (on
// Windows, the binds listed after a volume: seen with Docker Desktop
// 29.4.2, 2026-12-04).
var desktopHost = []string{"/run/desktop/mnt/host/", "/host_mnt/"}

// samePath says whether docker's name of a mount's source is the one asked
// for: a path of Windows is written with either slash and in either case,
// and Docker Desktop may name a folder of this computer as its virtual
// machine has it.
func samePath(got, want string) bool {
	slashed := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/") }
	got, want = slashed(got), slashed(want)
	windows := drive.MatchString(want)
	same := func(a string) bool {
		if windows {
			return strings.EqualFold(a, want)
		}
		return a == want
	}
	if same(got) {
		return true
	}
	for _, host := range desktopHost {
		rest, ok := strings.CutPrefix(got, host)
		if !ok {
			continue
		}
		if !windows {
			if same("/" + rest) {
				return true
			}
			continue
		}
		// The drive is the first name: c/Users/me is C:\Users\me.
		letter, path, _ := strings.Cut(rest, "/")
		if len(letter) == 1 && same(strings.TrimRight(letter+":/"+path, "/")) {
			return true
		}
	}
	return false
}

// runLimits are what docker's flags of a run's limits ask, as docker says
// them of a container: bytes, a count, billionths of a CPU. 0 is not asked.
type runLimits struct{ memory, pids, nanoCPUs int64 }

func limitsOf(flags []string) runLimits {
	var l runLimits
	for i := 0; i+1 < len(flags); i += 2 {
		value := flags[i+1]
		switch flags[i] {
		case "--memory":
			l.memory = bytesOf(value)
		case "--pids-limit":
			l.pids, _ = strconv.ParseInt(value, 10, 64)
		case "--cpus":
			if n, err := strconv.ParseFloat(value, 64); err == nil {
				l.nanoCPUs = int64(n * 1e9)
			}
		}
	}
	return l
}

// bytesOf reads a size as docker's flags take it: a number with b, k, m or
// g after it. 0 for what is none.
func bytesOf(size string) int64 {
	size = strings.ToLower(strings.TrimSpace(size))
	unit := int64(1)
	switch {
	case strings.HasSuffix(size, "g"):
		unit = 1 << 30
	case strings.HasSuffix(size, "m"):
		unit = 1 << 20
	case strings.HasSuffix(size, "k"):
		unit = 1 << 10
	}
	n, err := strconv.ParseFloat(strings.TrimRight(size, "bkmg"), 64)
	if err != nil {
		return 0
	}
	return int64(n * float64(unit))
}
