package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func specOfATest() RunSpec {
	return RunSpec{
		Name: "awkit-agent-p1-1", Image: "awkit-agent:t", Labels: []string{"awkit.project=p1"}, Network: "awkit-net-p1-1",
		Mounts: []Mount{{Source: `C:\work\tree`, Target: Work}, {Source: "/ca.pem", Target: CAPath, ReadOnly: true}, {Source: "awkit-cache-p1-7", Target: Cache, Volume: true}},
		Env:    []string{"HTTPS_PROXY=http://egress:3128"}, Limits: []string{"--memory", "6g", "--pids-limit", "1024", "--cpus", "3"},
	}
}

// A container is made with the flags of a run, and started attached with
// its standard input.
func TestCreateAndStartArgs(t *testing.T) {
	s := specOfATest()
	create, run := CreateArgs(s, "sh", "-c", "true"), RunArgs(s, "sh", "-c", "true")
	if create[0] != "create" || run[0] != "run" || !slices.Equal(create[1:], run[1:]) {
		t.Errorf("create is not run's arguments to create:\n%v\n%v", create, run)
	}
	if got := StartArgs("awkit-agent-p1-1"); !slices.Equal(got, []string{"start", "--attach", "--interactive", "awkit-agent-p1-1"}) {
		t.Errorf("start: %v", got)
	}
}

// changed is what docker says of a container made as asked, with one thing
// of it changed.
func changed(t *testing.T, s RunSpec, change func(c map[string]any)) []byte {
	t.Helper()
	asked, err := FakeInspect(CreateArgs(s, "sh"))
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(asked), &list); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(list[0])
	}
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The container docker made is the one asked for, or the check says in what
// it is not: each thing that holds a container is checked by itself.
func TestCheck(t *testing.T) {
	s := specOfATest()
	if err := s.Check(changed(t, s, nil)); err != nil {
		t.Fatalf("a container made as asked: %v", err)
	}
	host := func(c map[string]any) map[string]any { return c["HostConfig"].(map[string]any) }
	mounts := func(c map[string]any) []any { return c["Mounts"].([]any) }
	for _, tc := range []struct {
		name   string
		change func(c map[string]any)
		want   string
	}{
		{"root", func(c map[string]any) { c["Config"].(map[string]any)["User"] = "" }, `its user is "", not the agent's (1000:1000)`},
		{"privileged", func(c map[string]any) { host(c)["Privileged"] = true }, "it is privileged"},
		{"capabilities kept", func(c map[string]any) { host(c)["CapDrop"] = []string{"NET_RAW"} }, "it keeps Linux capabilities (dropped: NET_RAW)"},
		{"no capability dropped", func(c map[string]any) { host(c)["CapDrop"] = nil }, "it keeps Linux capabilities (dropped: none)"},
		{"a capability added", func(c map[string]any) { host(c)["CapAdd"] = []string{"NET_RAW"} }, "it has the capability NET_RAW, which was not asked for"},
		{"privileges can be gained", func(c map[string]any) { host(c)["SecurityOpt"] = nil }, "its processes can gain privileges (no-new-privileges is not set)"},
		{"no-new-privileges turned off", func(c map[string]any) { host(c)["SecurityOpt"] = []string{"no-new-privileges:false"} }, "its processes can gain privileges"},
		{"seccomp off", func(c map[string]any) { host(c)["SecurityOpt"] = []string{"no-new-privileges", "seccomp=unconfined"} }, `its security option "seccomp=unconfined" takes a confinement away`},
		{"a root that is written", func(c map[string]any) { host(c)["ReadonlyRootfs"] = false }, "its root is not read only"},
		{"kept when it ends", func(c map[string]any) { host(c)["AutoRemove"] = false }, "it is not removed when it ends"},
		{"another network", func(c map[string]any) { host(c)["NetworkMode"] = "bridge" }, `its network is "bridge", not the dispatch's (awkit-net-p1-1)`},
		{"a second network", func(c map[string]any) {
			c["NetworkSettings"].(map[string]any)["Networks"].(map[string]any)["bridge"] = map[string]any{}
		}, "it is on the network bridge too"},
		{"this computer's processes", func(c map[string]any) { host(c)["PidMode"] = "host" }, "it shares its processes (host)"},
		{"this computer's IPC", func(c map[string]any) { host(c)["IpcMode"] = "host" }, "it shares its IPC (host)"},
		{"another container's processes", func(c map[string]any) { host(c)["PidMode"] = "container:abc" }, "it shares its processes (container:abc)"},
		{"this computer's users", func(c map[string]any) { host(c)["UsernsMode"] = "host" }, "it shares its users (host)"},
		{"a device", func(c map[string]any) { host(c)["Devices"] = []any{map[string]any{"PathOnHost": "/dev/sda"}} }, "it has devices of this computer"},
		{"a GPU", func(c map[string]any) { host(c)["DeviceRequests"] = []any{map[string]any{"Count": -1}} }, "it has devices of this computer"},
		{"another container's volumes", func(c map[string]any) { host(c)["VolumesFrom"] = []string{"other"} }, "it takes the volumes of other"},
		{"a bind beside the mounts", func(c map[string]any) { host(c)["Binds"] = []string{"/var/run/docker.sock:/var/run/docker.sock"} }, "it binds /var/run/docker.sock:/var/run/docker.sock, which was not asked for"},
		{"a mount that was not asked for", func(c map[string]any) {
			c["Mounts"] = append(mounts(c), map[string]any{"Type": "bind", "Source": "/var/run/docker.sock", "Destination": "/var/run/docker.sock", "RW": true})
		}, "it mounts /var/run/docker.sock at /var/run/docker.sock, which was not asked for"},
		{"a volume of the image's own", func(c map[string]any) {
			c["Mounts"] = append(mounts(c), map[string]any{"Type": "volume", "Name": "0a1b2c", "Source": "/var/lib/docker/volumes/0a1b2c/_data", "Destination": "/data", "RW": true})
		}, "it mounts 0a1b2c at /data, which was not asked for"},
		{"a mount that is missing", func(c map[string]any) { c["Mounts"] = mounts(c)[:2] }, "it does not mount /cache"},
		{"another folder at the worktree", func(c map[string]any) { mounts(c)[0].(map[string]any)["Source"] = `C:\Users\someone` }, `at /work it mounts C:\Users\someone (bind), not C:\work\tree`},
		{"the authority, writable", func(c map[string]any) { mounts(c)[1].(map[string]any)["RW"] = true }, "its mount at " + CAPath + " is writable, and was asked for read only"},
		{"the worktree, read only", func(c map[string]any) { mounts(c)[0].(map[string]any)["RW"] = false }, "its mount at /work is read only, and was asked for writable"},
		{"another lane's cache", func(c map[string]any) { mounts(c)[2].(map[string]any)["Name"] = "awkit-cache-p1-8" }, "at /cache it mounts awkit-cache-p1-8 (volume), not awkit-cache-p1-7"},
		{"a folder for the cache volume", func(c map[string]any) { mounts(c)[2].(map[string]any)["Type"] = "bind" }, "at /cache it mounts awkit-cache-p1-7 (bind), not awkit-cache-p1-7"},
		{"a tmpfs that was not asked for", func(c map[string]any) { host(c)["Tmpfs"].(map[string]any)["/run"] = "rw" }, "it has a tmpfs at /run, which was not asked for"},
		{"no tmpfs to build in", func(c map[string]any) { delete(host(c)["Tmpfs"].(map[string]any), "/tmp") }, "it has no tmpfs at /tmp"},
		{"more memory", func(c map[string]any) { host(c)["Memory"] = 0 }, "its limit of memory is 0, not 6442450944"},
		{"more processes", func(c map[string]any) { host(c)["PidsLimit"] = -1 }, "its limit of processes is -1, not 1024"},
		{"more CPUs", func(c map[string]any) { host(c)["NanoCpus"] = 0 }, "its limit of CPUs (in billionths) is 0, not 3000000000"},
	} {
		err := s.Check(changed(t, s, tc.change))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}

	// Everything that is wrong is said, in one order.
	err := s.Check(changed(t, s, func(c map[string]any) {
		host(c)["Privileged"], host(c)["ReadonlyRootfs"] = true, false
	}))
	if err == nil || err.Error() != "it is privileged; its root is not read only" {
		t.Errorf("two things wrong: %v", err)
	}
	// What docker says must be of one container, and readable.
	if err := s.Check([]byte("[]")); err == nil || !strings.Contains(err.Error(), "of 0 containers") {
		t.Errorf("no container: %v", err)
	}
	if err := s.Check([]byte("not json")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("no JSON: %v", err)
	}
	// Docker Desktop naming the worktree as its virtual machine has it is no
	// difference; its naming another folder that way is one.
	if err := s.Check(changed(t, s, func(c map[string]any) {
		mounts(c)[0].(map[string]any)["Source"] = "/run/desktop/mnt/host/c/work/tree"
	})); err != nil {
		t.Errorf("the worktree, as Docker Desktop's virtual machine has it: %v", err)
	}
	err = s.Check(changed(t, s, func(c map[string]any) {
		mounts(c)[0].(map[string]any)["Source"] = "/run/desktop/mnt/host/c/Users/someone"
	}))
	if err == nil || !strings.Contains(err.Error(), `at /work it mounts /run/desktop/mnt/host/c/Users/someone (bind), not C:\work\tree`) {
		t.Errorf("another folder, as Docker Desktop's virtual machine has it: %v", err)
	}
	// A limit that was not asked for is not checked.
	loose := s
	loose.Limits = nil
	if err := loose.Check(changed(t, loose, func(c map[string]any) { host(c)["Memory"] = 123 })); err != nil {
		t.Errorf("a limit nobody asked: %v", err)
	}
}

// Docker Desktop on Windows names a folder as it was given, or with the
// other slash and case: the same folder all the same.
func TestSamePath(t *testing.T) {
	for _, tc := range []struct {
		got, want string
		same      bool
	}{
		{`C:\work\tree`, `C:\work\tree`, true},
		{`c:/Work/Tree/`, `C:\work\tree`, true},
		{`C:\work\other`, `C:\work\tree`, false},
		{"/home/me/tree", "/home/me/tree/", true},
		{"/home/me/Tree", "/home/me/tree", false},
		{"awkit-cache-p1-7", "awkit-cache-p1-8", false},
		// Docker Desktop names a folder of this computer as its virtual
		// machine has it: the same folder, and no other.
		{"/run/desktop/mnt/host/c/Users/me/repo/.git", `C:\Users\me\repo\.git`, true},
		{"/run/desktop/mnt/host/C/users/me/repo/.git/", `c:\Users\me\repo\.git`, true},
		{"/host_mnt/c/Users/me/tree", `C:\Users\me\tree`, true},
		{"/run/desktop/mnt/host/d", `D:\`, true},
		{"/run/desktop/mnt/host/d/Users/me/tree", `C:\Users\me\tree`, false},
		{"/run/desktop/mnt/host/c/Users/me/other", `C:\Users\me\tree`, false},
		{"/run/desktop/mnt/host/c/Users/me", `C:\Users\me\tree`, false},
		{"/run/desktop/mnt/host/cc/Users/me/tree", `C:\Users\me\tree`, false},
		{"/run/desktop/mnt/c/Users/me/tree", `C:\Users\me\tree`, false},
		{"/var/lib/docker/volumes/c/Users/me/tree", `C:\Users\me\tree`, false},
		{"/host_mnt/Users/me/tree", "/Users/me/tree", true},
		{"/run/desktop/mnt/host/home/me/tree/", "/home/me/tree", true},
		{"/host_mnt/Users/me/Tree", "/Users/me/tree", false},
		{"/host_mnt/Users/other/tree", "/Users/me/tree", false},
		{"/host_mnt/c/Users/me/tree", "/Users/me/tree", false},
	} {
		if got := samePath(tc.got, tc.want); got != tc.same {
			t.Errorf("samePath(%q, %q) = %v", tc.got, tc.want, got)
		}
	}
}

func TestBytesOf(t *testing.T) {
	for size, want := range map[string]int64{"6g": 6 << 30, "512m": 512 << 20, "64k": 64 << 10, "1024": 1024, "1.5g": 3 << 29, "100b": 100, "": 0, "lots": 0} {
		if got := bytesOf(size); got != want {
			t.Errorf("bytesOf(%q) = %d, want %d", size, got, want)
		}
	}
}

// makeDocker is a docker that makes what it is asked, or what tamper turns
// that into, and keeps what it was asked.
type makeDocker struct {
	calls   [][]string
	created []string
	tamper  func(inspect string) string
	fail    map[string]error
}

func (d *makeDocker) Run(context.Context, io.Reader, io.Writer, ...string) error { return nil }

func (d *makeDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	if err := d.fail[args[0]]; err != nil {
		return "", err
	}
	switch args[0] {
	case "create":
		d.created = args
		return "0123abcd\n", nil
	case "inspect":
		out, err := FakeInspect(d.created)
		if err == nil && d.tamper != nil {
			out = d.tamper(out)
		}
		return out, err
	}
	return "", nil
}

// Make makes the container, asks docker what it made, and removes one that
// is not what was asked for: nothing is started in it.
func TestMake(t *testing.T) {
	s := specOfATest()
	d := &makeDocker{}
	if err := Make(t.Context(), d, s, "sh", "-c", "true"); err != nil {
		t.Fatal(err)
	}
	if len(d.calls) != 2 || !slices.Equal(d.calls[0], CreateArgs(s, "sh", "-c", "true")) || !slices.Equal(d.calls[1], []string{"inspect", "--type", "container", s.Name}) {
		t.Fatalf("docker was asked: %v", d.calls)
	}

	d = &makeDocker{tamper: func(inspect string) string {
		return strings.Replace(inspect, `"Privileged":false`, `"Privileged":true`, 1)
	}}
	err := Make(t.Context(), d, s, "sh")
	if err == nil || !errors.Is(err, ErrNotAsAsked) || err.Error() != "the container is not the one that was asked for (awkit-agent-p1-1), and nothing was started in it: it is privileged" {
		t.Fatalf("a privileged container: %v", err)
	}
	if last := d.calls[len(d.calls)-1]; !slices.Equal(last, []string{"rm", "--force", s.Name}) {
		t.Fatalf("it was not removed: %v", d.calls)
	}

	d = &makeDocker{fail: map[string]error{"create": errors.New("no such image")}}
	if err := Make(t.Context(), d, s, "sh"); err == nil || errors.Is(err, ErrNotAsAsked) || !strings.Contains(err.Error(), "docker did not make the container awkit-agent-p1-1: no such image") || len(d.calls) != 1 {
		t.Fatalf("a container docker did not make: %v, %v", err, d.calls)
	}
	// A docker that cannot say what it made is no better than one that made
	// something else.
	d = &makeDocker{fail: map[string]error{"inspect": errors.New("no such container")}}
	if err := Make(t.Context(), d, s, "sh"); err == nil || errors.Is(err, ErrNotAsAsked) || !strings.Contains(err.Error(), "docker does not say what the container awkit-agent-p1-1 is, and nothing was started in it: no such container") || d.calls[len(d.calls)-1][0] != "rm" {
		t.Fatalf("a container docker cannot inspect: %v, %v", err, d.calls)
	}
}

// TestRealMake asks the real docker: a container made as awkit asks passes
// the check and runs with what it is given on standard input; one made with
// a capability more, or a mount more, does not pass; and what the stand-in
// of the tests says of a container is what docker says of it. It is skipped
// unless AWKIT_REAL_DOCKER names an image that has sh and cat (the agent
// image of any project will do).
func TestRealMake(t *testing.T) {
	image := os.Getenv("AWKIT_REAL_DOCKER")
	if image == "" {
		t.Skip("set AWKIT_REAL_DOCKER to an image with sh and cat to ask the real docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	d := CLI{}
	id := "awkit-realmake-" + time.Now().Format("150405")
	network := id + "-net"
	if _, err := d.Output(ctx, "network", "create", "--internal", network); err != nil {
		t.Fatal(err)
	}
	defer d.Output(context.Background(), "network", "rm", network)
	defer d.Output(context.Background(), "volume", "rm", "--force", id+"-vol")
	work := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		work = resolved
	}
	s := RunSpec{
		Name: id, Image: image, Network: network, Labels: []string{"awkit.test=1"},
		Mounts: []Mount{{Source: work, Target: Work}, {Source: id + "-vol", Target: Cache, Volume: true}},
		Limits: []string{"--memory", "512m", "--pids-limit", "256", "--cpus", "1"},
	}
	if err := Make(ctx, d, s, "sh", "-c", "cat; id -u; touch /x 2>&1 || true"); err != nil {
		t.Fatalf("a container made as asked: %v", err)
	}
	// What the stand-in says of it is what docker says of it, in every part
	// the check reads.
	real, err := d.Output(ctx, "inspect", "--type", "container", id)
	if err != nil {
		t.Fatal(err)
	}
	fake, err := FakeInspect(CreateArgs(s, "sh"))
	if err != nil {
		t.Fatal(err)
	}
	var realC, fakeC []inspected
	if err := json.Unmarshal([]byte(real), &realC); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(fake), &fakeC); err != nil {
		t.Fatal(err)
	}
	r, f := realC[0], fakeC[0]
	if r.Config.User != f.Config.User || !slices.Equal(r.HostConfig.CapDrop, f.HostConfig.CapDrop) || !slices.Equal(r.HostConfig.SecurityOpt, f.HostConfig.SecurityOpt) ||
		r.HostConfig.ReadonlyRootfs != f.HostConfig.ReadonlyRootfs || r.HostConfig.AutoRemove != f.HostConfig.AutoRemove || r.HostConfig.NetworkMode != f.HostConfig.NetworkMode ||
		r.HostConfig.Memory != f.HostConfig.Memory || r.HostConfig.PidsLimit != f.HostConfig.PidsLimit || r.HostConfig.NanoCpus != f.HostConfig.NanoCpus ||
		len(r.Mounts) != len(f.Mounts) || len(r.HostConfig.Tmpfs) != len(f.HostConfig.Tmpfs) || len(r.NetworkSettings.Networks) != 1 {
		t.Errorf("the stand-in and docker do not say the same:\n%+v\n%+v", r, f)
	}
	// It runs, as the agent, with what it is given, on a root it cannot
	// write.
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", StartArgs(id)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader("given on standard input\n"), &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("the container did not run: %v\n%s", err, out.String())
	}
	if said := out.String(); !strings.Contains(said, "given on standard input") || !strings.Contains(said, "1000") || !strings.Contains(said, "Read-only file system") {
		t.Errorf("the container said:\n%s", said)
	}

	// A container that is not what was asked for: the same arguments with a
	// capability more, and with the daemon's socket mounted.
	for name, extra := range map[string][]string{
		"it has the capability":   {"--cap-add", "NET_RAW"},
		"which was not asked for": {"--mount", "type=volume,source=" + id + "-vol,target=/more"},
	} {
		other := s
		other.Name = id + "-x"
		args := CreateArgs(other, "sh", "-c", "true")
		args = append(append([]string{args[0]}, extra...), args[1:]...)
		if _, err := d.Output(ctx, args...); err != nil {
			t.Fatal(err)
		}
		inspect, err := d.Output(ctx, "inspect", "--type", "container", other.Name)
		d.Output(ctx, "rm", "--force", other.Name)
		if err != nil {
			t.Fatal(err)
		}
		if err := other.Check([]byte(inspect)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a container with %v: %v", extra, err)
		}
	}
}
