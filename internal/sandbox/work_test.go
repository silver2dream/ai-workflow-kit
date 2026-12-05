package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// volDocker is a docker whose volumes are folders of the test's: it keeps
// what a real docker would of them, and runs the sync's scripts on this
// computer, with the git of this computer, in those folders. What any other
// container does is ran's, which is given the folder its /work is.
type volDocker struct {
	*fakeDocker
	t    *testing.T
	bash string
	base string
	// volumes are the volumes there are, by name: their folders.
	volumes map[string]string
	// made are the containers made and not removed: their arguments.
	made map[string][]string
	// ran stands in for a container of the project's commands.
	ran func(work string, command []string, out io.Writer) error
	// puts and takes count the sync's containers that were started;
	// resets the puts that brought the volume's files to a tree, and did
	// not only make its index.
	puts, takes, resets int
	// breakTake, when set, is how the next take's container ends, in
	// place of running it; takeSays what it prints, and ends well.
	breakTake error
	takeSays  string
	// silentPut has the next put's container end well, having done and
	// said nothing; breakPut is how it ends, in place of running it.
	silentPut bool
	breakPut  error
}

// executable makes a file of a lane's volume executable, as a container
// does: by the file system where the volume's holds the bit, and by its
// git's index where the test's volume is a folder of Windows.
func (d *volDocker) executable(s *Sandbox, issue int, work, name string) error {
	if runtime.GOOS != "windows" {
		return os.Chmod(filepath.Join(work, filepath.FromSlash(name)), 0o755)
	}
	cmd := exec.Command("git", "update-index", "--add", "--chmod=+x", name)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GIT_DIR="+filepath.Join(d.folder(container.SyncVolume(s.project, issue)), "awkit-sync"), "GIT_WORK_TREE="+work)
	return cmd.Run()
}

// localBash is the bash the sync's scripts run in on this computer. On
// Windows it is Git for Windows' own: the bash on PATH there may be the one
// of WSL, whose git is another computer's.
func localBash(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		path, err := exec.LookPath("bash")
		if err != nil {
			t.Skip("no bash to run the sync's scripts in")
		}
		return path
	}
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git does not say where it is installed")
	}
	root := filepath.Clean(filepath.Join(strings.TrimSpace(string(out)), "..", "..", ".."))
	for _, rel := range []string{`usr\bin\bash.exe`, `bin\bash.exe`} {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			return filepath.Join(root, rel)
		}
	}
	t.Skip("this git came with no bash to run the sync's scripts in")
	return ""
}

func newVolDocker(t *testing.T) *volDocker {
	return &volDocker{fakeDocker: &fakeDocker{built: true}, t: t, bash: localBash(t), base: t.TempDir(), volumes: map[string]string{}, made: map[string][]string{}}
}

// folder is the folder of a volume.
func (d *volDocker) folder(volume string) string {
	d.t.Helper()
	dir, ok := d.volumes[volume]
	if !ok {
		d.t.Fatalf("there is no volume %s", volume)
	}
	return dir
}

// commandOf reads the arguments of `docker create`: what the container
// mounts, by where, and the command it runs.
func commandOf(create []string) (mounts map[string]string, command []string) {
	alone := map[string]bool{"--rm": true, "--interactive": true, "--read-only": true, "--privileged": true}
	mounts = map[string]string{}
	i := 1
	for ; i < len(create) && strings.HasPrefix(create[i], "--"); i++ {
		if alone[create[i]] {
			continue
		}
		i++
		if create[i-1] != "--mount" {
			continue
		}
		var source, target string
		for _, part := range strings.Split(create[i], ",") {
			switch k, v, _ := strings.Cut(part, "="); k {
			case "source":
				source = v
			case "target":
				target = v
			}
		}
		mounts[target] = source
	}
	if i+1 > len(create) {
		return mounts, nil
	}
	return mounts, create[i+1:]
}

// start runs a container that was made: a script of the sync on this
// computer, in the folders of its volumes; any other as ran says.
func (d *volDocker) start(ctx context.Context, name string, in io.Reader, stdout, stderr io.Writer) error {
	create, ok := d.made[name]
	if !ok {
		return fmt.Errorf("Error response from daemon: No such container: %s", name)
	}
	mounts, command := commandOf(create)
	if len(command) < 6 || command[0] != "bash" || command[3] != syncMark {
		if d.ran == nil {
			return nil
		}
		work := mounts[container.Work]
		if dir, ok := d.volumes[work]; ok {
			work = dir
		}
		return d.ran(work, command, stdout)
	}
	take := command[2] == takeScript
	if take {
		d.takes++
		if d.breakTake != nil {
			err := d.breakTake
			d.breakTake = nil
			io.WriteString(stderr, err.Error())
			return errors.New("exit status 1")
		}
		if d.takeSays != "" {
			io.WriteString(stdout, d.takeSays)
			d.takeSays = ""
			return nil
		}
	} else {
		d.puts++
		if len(command) > 8 && command[8] == "1" {
			d.resets++
		}
		if d.silentPut {
			d.silentPut = false
			return nil
		}
		if d.breakPut != nil {
			err := d.breakPut
			d.breakPut = nil
			io.WriteString(stderr, err.Error())
			return errors.New("exit status 1")
		}
	}
	if !slices.Contains(create, "none") || command[4] != container.Work || command[5] != syncStore {
		d.t.Errorf("a container of the sync that is not on no network, or not in its folders: %v", create)
	}
	args := append([]string{"-c", command[2], command[3], d.folder(mounts[container.Work]), filepath.Join(d.folder(mounts[syncAt]), "awkit-sync")}, command[6:]...)
	cmd := exec.CommandContext(ctx, d.bash, args...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if runtime.GOOS == "windows" {
		// The tools of Git for Windows' bash, before whatever else is
		// named the same on PATH.
		bin := filepath.Dir(d.bash)
		cmd.Env = append(cmd.Env, "PATH="+bin+";"+filepath.Join(bin, "..", "..", "mingw64", "bin")+";"+os.Getenv("PATH"))
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, stdout, stderr
	return cmd.Run()
}

func (d *volDocker) Output(ctx context.Context, args ...string) (string, error) {
	last := args[len(args)-1]
	switch {
	case len(args) > 1 && args[0] == "volume" && args[1] == "inspect":
		d.calls = append(d.calls, args)
		if _, ok := d.volumes[last]; !ok {
			return "", fmt.Errorf("exit status 1: Error response from daemon: get %s: no such volume", last)
		}
		return last + "\n", nil
	case len(args) > 1 && args[0] == "volume" && args[1] == "create":
		d.calls = append(d.calls, args)
		if _, ok := d.volumes[last]; !ok {
			dir := filepath.Join(d.base, last)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			d.volumes[last] = dir
		}
		return last + "\n", nil
	case len(args) > 1 && args[0] == "volume" && args[1] == "rm":
		d.calls = append(d.calls, args)
		for _, name := range args[2:] {
			if dir, ok := d.volumes[name]; ok {
				os.RemoveAll(dir)
				delete(d.volumes, name)
			}
		}
		return "", nil
	case args[0] == "create":
		d.calls = append(d.calls, args)
		d.made[args[slices.Index(args, "--name")+1]] = args
		return "0123abcd\n", nil
	case args[0] == "inspect":
		d.calls = append(d.calls, args)
		out, err := container.FakeInspect(d.made[last])
		if err == nil && d.tamper != nil {
			out = d.tamper(out)
		}
		return out, err
	case args[0] == "start":
		d.calls = append(d.calls, args)
		var stdout, stderr bytes.Buffer
		if err := d.start(ctx, last, nil, &stdout, &stderr); err != nil {
			return stdout.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil
	case args[0] == "rm":
		d.calls = append(d.calls, args)
		delete(d.made, last)
		return "", nil
	}
	return d.fakeDocker.Output(ctx, args...)
}

func (d *volDocker) Run(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	if args[0] != "start" {
		return d.fakeDocker.Run(ctx, in, out, args...)
	}
	d.calls = append(d.calls, args)
	return d.start(ctx, args[len(args)-1], in, out, out)
}

// volumeBox is a sandbox whose lanes' containers work in volumes, on every
// system, with a docker of folders; and a repository whose worktree wt is a
// lane's. The repository's lines end as Windows' do in a checkout
// (core.autocrlf), and it ignores node_modules.
func volumeBox(t *testing.T) (s *Sandbox, d *volDocker, root, wt string) {
	t.Helper()
	t.Setenv(MountEnv, mountVolume)
	root, cfg := project(t)
	d = newVolDocker(t)
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true), Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	git(t, root, "init", "-q", "-b", "develop")
	git(t, root, "config", "user.email", "t@example.invalid")
	git(t, root, "config", "user.name", "t")
	git(t, root, "config", "core.autocrlf", "true")
	write(t, root, "a.txt", "a\n")
	write(t, root, "pkg/b.txt", "one\ntwo\n")
	write(t, root, "run.sh", "#!/bin/sh\necho ran\n")
	write(t, root, ".gitignore", "node_modules/\n.ai/state/\n")
	git(t, root, "add", "a.txt", "pkg/b.txt", "run.sh", ".gitignore")
	git(t, root, "update-index", "--chmod=+x", "run.sh")
	// A file the repository itself has with the line endings of Windows.
	write(t, root, "win.bat", "echo one\r\necho two\r\n")
	git(t, root, "-c", "core.autocrlf=false", "add", "win.bat")
	git(t, root, "commit", "-q", "-m", "first")
	_, wt = worktree(t, root)
	return s, d, root, wt
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return string(data)
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
	return err == nil
}

// stateOf is what this computer knows of a lane's volume.
func stateOf(s *Sandbox, issue int) syncState {
	return (&work{state: syncDir(s.root, issue)}).load()
}

// syncGit runs git with the lane's own index and objects, as the sync does.
func syncGit(t *testing.T, s *Sandbox, issue int, wt string, args ...string) string {
	t.Helper()
	common, err := s.repoGit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&work{dir: wt, state: syncDir(s.root, issue), common: common}).git(t.Context(), nil, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// objectFiles counts the files of a repository's own objects.
func objectFiles(t *testing.T, repo string) int {
	t.Helper()
	n := 0
	filepath.WalkDir(filepath.Join(repo, ".git", "objects"), func(_ string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestWorksInVolume(t *testing.T) {
	for _, c := range []struct {
		goos, asked string
		want, bad   bool
	}{
		{"windows", "", true, false},
		{"linux", "", false, false},
		{"darwin", "", false, false},
		{"linux", "volume", true, false},
		{"darwin", " Volume ", true, false},
		{"windows", "bind", false, false},
		{"windows", "copy", false, true},
	} {
		got, err := worksInVolume(c.goos, c.asked)
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("%s, asked %q: %v, %v", c.goos, c.asked, got, err)
		}
	}
	// A word that is neither is not taken for one of them.
	t.Setenv(MountEnv, "copy")
	root, cfg := project(t)
	if _, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, true)}); err == nil || !strings.Contains(err.Error(), MountEnv) {
		t.Fatalf("a sandbox asked for neither: %v", err)
	}
}

// A lane's verify container has the worktree in a volume: with the
// repository's line endings, not this computer's; what the command writes
// is in the worktree when Verify returns, written by this computer's git;
// what git ignores stays in the volume for the next container; and the
// repository's own objects are not added to.
func TestVolume_PutAndTake(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	if got := read(t, wt, "a.txt"); got != "a\r\n" {
		t.Fatalf("the worktree's checkout does not end its lines as Windows does: %q", got)
	}
	write(t, wt, "new-here.txt", "not committed yet\r\n")
	objects := objectFiles(t, root)

	var seen map[string]string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = map[string]string{
			"a.txt": read(t, work, "a.txt"), "new": read(t, work, "new-here.txt"),
			"head": read(t, work, ".git/HEAD"), "common": read(t, work, ".git/commondir"), "index": fmt.Sprint(exists(work, ".git/index")),
			"win.bat": read(t, work, "win.bat"),
		}
		write(t, work, "made.txt", "made in the container\n")
		write(t, work, "pkg/b.txt", "one\nchanged\n")
		os.Remove(filepath.Join(work, "a.txt"))
		write(t, work, "node_modules/m/index.js", "module.exports = 1\n")
		io.WriteString(out, "ok\n")
		return nil
	}
	out, err := s.Verify(t.Context(), 7, wt, "make all")
	if err != nil || out != "ok\n" {
		t.Fatalf("verify: %q, %v", out, err)
	}
	if seen["a.txt"] != "a\n" || seen["new"] != "not committed yet\n" || seen["win.bat"] != "echo one\r\necho two\r\n" {
		t.Errorf("the volume's files do not end their lines as the repository has them: %q", seen)
	}
	if !strings.HasPrefix(seen["head"], "ref: refs/heads/feat/") || seen["common"] != containerGit+"\n" || seen["index"] != "true" {
		t.Errorf("the volume's .git is not the worktree's git folder with an index of its own: %q", seen)
	}
	// The verify container had the volume at /work, and no folder of this
	// computer there; its git is told the volume's line endings.
	var made []string
	for _, call := range d.calls {
		if call[0] == "create" && slices.Contains(call, "sh") {
			made = call
		}
	}
	joined := strings.Join(made, " ")
	for _, want := range []string{
		"--mount type=volume,source=" + container.WorkVolume(s.project, 7) + ",target=/work --mount",
		"target=/awkit/git,readonly", "GIT_WORK_TREE=/work", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_KEY_1=core.autocrlf",
		"GIT_INDEX_FILE=/work/.git/index",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the verify container lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "source="+wt) || strings.Contains(joined, "target=/work/.git") || strings.Contains(joined, container.SyncVolume(s.project, 7)) {
		t.Errorf("the verify container mounts the worktree's folder, a shield, or the sync's own volume:\n%s", joined)
	}

	// What it wrote is in the worktree, with the worktree's line endings.
	if got := read(t, wt, "made.txt"); got != "made in the container\r\n" {
		t.Errorf("a file the container made: %q", got)
	}
	if got := read(t, wt, "pkg/b.txt"); got != "one\r\nchanged\r\n" {
		t.Errorf("a file the container changed: %q", got)
	}
	if exists(wt, "a.txt") {
		t.Error("a file the container removed is still in the worktree")
	}
	if exists(wt, "node_modules") {
		t.Error("what git ignores came to the worktree")
	}
	if got := read(t, wt, "new-here.txt"); got != "not committed yet\r\n" {
		t.Errorf("a file the container left alone: %q", got)
	}
	status := git(t, wt, "status", "--porcelain")
	for _, want := range []string{" D a.txt", " M pkg/b.txt", "?? made.txt", "?? new-here.txt"} {
		if !strings.Contains(status, want) {
			t.Errorf("git status lacks %q:\n%s", want, status)
		}
	}
	if strings.Contains(status, "run.sh") || strings.Contains(status, ".gitignore") || strings.Contains(status, "win.bat") {
		t.Errorf("files no one touched read as changed:\n%s", status)
	}
	if now := objectFiles(t, root); now != objects {
		t.Errorf("the repository's own objects went from %d files to %d", objects, now)
	}
	if st := stateOf(s, 7); st.Open || st.Have == "" || st.Dir != wt {
		t.Errorf("the lane's state: %+v", st)
	}
	if d.puts != 1 || d.resets != 1 || d.takes != 1 {
		t.Errorf("%d puts (%d of the files) and %d takes for one run", d.puts, d.resets, d.takes)
	}
	if len(d.made) != 0 {
		t.Errorf("containers that were made and not removed: %v", d.made)
	}

	// The lane's next container: nothing changed here, so no file is put
	// (the volume's index is made again: the last container may have
	// written it); what git ignores is still there; and a run that writes
	// nothing leaves the worktree as it is.
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = map[string]string{"module": read(t, work, "node_modules/m/index.js"), "made": read(t, work, "made.txt")}
		return nil
	}
	before := git(t, wt, "status", "--porcelain")
	if _, err := s.Verify(t.Context(), 7, wt, "make test"); err != nil {
		t.Fatal(err)
	}
	if seen["module"] != "module.exports = 1\n" || seen["made"] != "made in the container\n" {
		t.Errorf("the lane's next container: %q", seen)
	}
	if d.puts != 2 || d.resets != 1 || d.takes != 2 {
		t.Errorf("%d puts (%d of the files) and %d takes after a run with nothing to put", d.puts, d.resets, d.takes)
	}
	if after := git(t, wt, "status", "--porcelain"); after != before {
		t.Errorf("a run that wrote nothing changed the worktree:\n%s", after)
	}
}

// What this computer does to the worktree between two containers is in the
// volume for the next: a reset and a clean, as the engine does them, a file
// written, one removed. What git ignores in the volume stays.
func TestVolume_WhatThisComputerChanges(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "made.txt", "made\n")
		write(t, work, "a.txt", "changed in the container\n")
		write(t, work, "node_modules/m/index.js", "1\n")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	git(t, wt, "reset", "-q", "--hard", "HEAD")
	git(t, wt, "clean", "-ffdq")
	write(t, wt, "host.txt", "written here\r\n")
	os.Remove(filepath.Join(wt, "pkg", "b.txt"))

	var seen map[string]string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = map[string]string{
			"a.txt": read(t, work, "a.txt"), "host": read(t, work, "host.txt"), "module": read(t, work, "node_modules/m/index.js"),
			"made": fmt.Sprint(exists(work, "made.txt")), "b": fmt.Sprint(exists(work, "pkg/b.txt")),
		}
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a.txt": "a\n", "host": "written here\n", "module": "1\n", "made": "false", "b": "false"}
	for k, v := range want {
		if seen[k] != v {
			t.Errorf("in the volume, %s: %q, want %q", k, seen[k], v)
		}
	}
	if d.resets != 2 {
		t.Errorf("the files were put %d times", d.resets)
	}
}

// An agent that changes files has the lane's volume at /work, writable, and
// what it wrote is in the worktree when its run ends, however it ended; one
// that only reads has it read only, and nothing is taken after.
func TestVolume_Agents(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	inner := &captured{}
	inner.during = func(env agent.Envelope) {
		if env.Container.ReadOnly {
			return
		}
		write(t, d.folder(env.Container.Work), "agent.txt", "the agent wrote\n")
	}
	r := &Runner{Inner: inner, Sandbox: s}
	res := r.Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Implementer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root})
	if res.Status != agent.StatusOK {
		t.Fatalf("the implementer: %+v", res)
	}
	c := inner.envs[0].Container
	if c.Work != container.WorkVolume(s.project, 7) || c.ReadOnly {
		t.Fatalf("the implementer's container: work %q, read only %v", c.Work, c.ReadOnly)
	}
	env := envOf(c)
	if env["GIT_WORK_TREE"] != "/work" || !strings.HasPrefix(env["GIT_DIR"], containerGit+"/worktrees/") {
		t.Errorf("the container's git: %v", env)
	}
	settings := map[string]string{}
	for i := 0; ; i++ {
		k, ok := env[fmt.Sprintf("GIT_CONFIG_KEY_%d", i)]
		if !ok {
			break
		}
		settings[k] = env[fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)]
	}
	for k, v := range map[string]string{"core.autocrlf": "false", "core.eol": "lf", "core.fileMode": "true", "core.symlinks": "true", "core.ignoreCase": "false", "safe.directory": "*"} {
		if settings[k] != v {
			t.Errorf("the container's git is told %s=%q, want %q", k, settings[k], v)
		}
	}
	if env["GIT_INDEX_FILE"] != "/work/.git/index" || env["GIT_OPTIONAL_LOCKS"] != "0" {
		t.Errorf("the container's git is not told the volume's index: %v", env)
	}
	if env["GIT_CONFIG_COUNT"] != fmt.Sprint(len(settings)) {
		t.Errorf("git is told of %s settings, and given %d", env["GIT_CONFIG_COUNT"], len(settings))
	}
	for _, m := range c.Mounts {
		if strings.HasPrefix(m.Target, agent.ContainerWork) || m.Source == wt || m.Source == container.SyncVolume(s.project, 7) {
			t.Errorf("the container mounts %+v", m)
		}
	}
	if got := read(t, wt, "agent.txt"); got != "the agent wrote\r\n" {
		t.Errorf("what the agent wrote: %q", got)
	}
	if d.puts != 1 || d.takes != 1 || stateOf(s, 7).Open {
		t.Errorf("%d puts, %d takes, state %+v", d.puts, d.takes, stateOf(s, 7))
	}

	// A run that failed is taken all the same: a folder of this computer
	// would hold what it wrote.
	failing := &captured{during: func(env agent.Envelope) {
		write(t, d.folder(env.Container.Work), "partial.txt", "half\n")
	}}
	res = (&Runner{Inner: failedRunner{failing}, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Implementer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root})
	if res.Status != agent.StatusTimeout || !exists(wt, "partial.txt") {
		t.Errorf("a run that ran out of time: %+v, its file here: %v", res, exists(wt, "partial.txt"))
	}

	// A reviewer: no file is put (nothing changed here), the index is made
	// again after the containers that may have written it, and nothing is
	// taken. Another reviewer after it finds everything as it is.
	puts, resets, takes := d.puts, d.resets, d.takes
	res = r.Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root})
	if res.Status != agent.StatusOK {
		t.Fatalf("the reviewer: %+v", res)
	}
	c = inner.envs[len(inner.envs)-1].Container
	if c.Work != container.WorkVolume(s.project, 7) || !c.ReadOnly {
		t.Fatalf("the reviewer's container: work %q, read only %v", c.Work, c.ReadOnly)
	}
	if d.puts != puts+1 || d.resets != resets || d.takes != takes {
		t.Errorf("a reviewer of a worktree that did not change: %d puts (%d of the files), %d takes more", d.puts-puts, d.resets-resets, d.takes-takes)
	}
	if res = r.Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root}); res.Status != agent.StatusOK {
		t.Fatalf("the second reviewer: %+v", res)
	}
	if d.puts != puts+1 || d.takes != takes {
		t.Errorf("a second reviewer with nothing changed: %d puts, %d takes more", d.puts-puts-1, d.takes-takes)
	}
	if st := stateOf(s, 7); st.Open || s.laneOf(7).writers != 0 {
		t.Errorf("after a reviewer: %+v, %d writers", st, s.laneOf(7).writers)
	}
}

// failedRunner has the run it is given end as one that ran out of time.
type failedRunner struct{ inner *captured }

func (f failedRunner) Run(ctx context.Context, env agent.Envelope) agent.Result {
	f.inner.Run(ctx, env)
	return agent.Result{Status: agent.StatusTimeout, Error: "the implementer ran past its 30 minutes"}
}

// What a container left in the volume and was not taken is not the
// worktree's: the next put brings the volume back to the worktree, whether
// the take failed, or awkit died before it.
func TestVolume_NotTaken(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "lost.txt", "written, and not taken\n")
		write(t, work, "a.txt", "changed, and not taken\n")
		write(t, work, "node_modules/m/index.js", "1\n")
		return nil
	}
	d.breakTake = errors.New("fatal: unable to read tree")
	_, err := s.Verify(t.Context(), 7, wt, "make")
	if err == nil || !strings.Contains(err.Error(), "could not be read as a tree") || !strings.Contains(err.Error(), "unable to read tree") {
		t.Fatalf("a take that failed: %v", err)
	}
	if exists(wt, "lost.txt") || read(t, wt, "a.txt") != "a\r\n" {
		t.Fatal("a take that failed changed the worktree")
	}
	if st := stateOf(s, 7); !st.Open || s.laneOf(7).writers != 0 {
		t.Fatalf("after a take that failed: %+v, %d writers", st, s.laneOf(7).writers)
	}
	var seen map[string]string
	look := func(work string, command []string, out io.Writer) error {
		seen = map[string]string{"lost": fmt.Sprint(exists(work, "lost.txt")), "a.txt": read(t, work, "a.txt"), "module": read(t, work, "node_modules/m/index.js")}
		return nil
	}
	d.ran = look
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if seen["lost"] != "false" || seen["a.txt"] != "a\n" || seen["module"] != "1\n" {
		t.Errorf("the volume after a take that failed: %q", seen)
	}
	if d.resets != 2 || stateOf(s, 7).Open {
		t.Errorf("the files were put %d times, state %+v", d.resets, stateOf(s, 7))
	}

	// An awkit that died while a container wrote: the next one finds the
	// lane's state open, and no container of its own writing.
	w := &work{state: syncDir(s.root, 7)}
	st := w.load()
	st.Open = true
	if err := w.save(st); err != nil {
		t.Fatal(err)
	}
	write(t, d.folder(container.WorkVolume(s.project, 7)), "left.txt", "left by a container no one took\n")
	other, err := New(t.Context(), Options{Root: s.root, Cfg: s.cfg, Docker: d, Logins: logins(t, true), Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = map[string]string{"left": fmt.Sprint(exists(work, "left.txt"))}
		return nil
	}
	if _, err := other.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if seen["left"] != "false" || d.resets != 3 {
		t.Errorf("after an awkit that died: %q, the files were put %d times", seen, d.resets)
	}

	// A container that was not started (its making failed after the put)
	// writes no more: it is not waited for, and the volume is brought back
	// before the next one.
	view, err := other.gitOf(t.Context(), wt, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &box{}
	if volume, err := b.volumeOf(t.Context(), other, 7, wt, view, true); err != nil || volume != container.WorkVolume(s.project, 7) {
		t.Fatalf("the volume of a container to be made: %q, %v", volume, err)
	}
	if other.laneOf(7).writers != 1 || !stateOf(s, 7).Open {
		t.Fatalf("with a container that may write: %d writers, %+v", other.laneOf(7).writers, stateOf(s, 7))
	}
	b.close()
	if other.laneOf(7).writers != 0 || !stateOf(s, 7).Open {
		t.Errorf("after a container that was not started: %d writers, %+v", other.laneOf(7).writers, stateOf(s, 7))
	}
	takes := d.takes
	if err := b.take(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.close()
	if other.laneOf(7).writers != 0 || d.takes != takes {
		t.Errorf("a box that was closed was taken, or counted again: %d writers, %d takes more", other.laneOf(7).writers, d.takes-takes)
	}
}

// A volume that is gone, or whose git folder is, is made again from the
// whole tree; a state of this computer that is gone likewise.
func TestVolume_Lost(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	var seen string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = read(t, work, "pkg/b.txt")
		return nil
	}
	run := func(what string) {
		t.Helper()
		seen = ""
		if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if seen != "one\ntwo\n" {
			t.Fatalf("%s: the volume's file reads %q", what, seen)
		}
	}
	run("the first run")

	// The sync's volume removed (docker volume prune): its git folder has
	// nothing of what this computer says it has.
	d.Output(t.Context(), "volume", "rm", "--force", container.SyncVolume(s.project, 7))
	puts := d.puts
	run("the sync's volume removed")
	if d.puts != puts+2 {
		t.Errorf("%d puts for a volume without its base, want one refused and one of the whole tree", d.puts-puts)
	}

	// The work volume removed: its files are put again, though the tree
	// did not change.
	d.Output(t.Context(), "volume", "rm", "--force", container.WorkVolume(s.project, 7))
	run("the work volume removed")

	// This computer's state removed: the whole tree again.
	if err := os.RemoveAll(syncDir(s.root, 7)); err != nil {
		t.Fatal(err)
	}
	run("the state removed")

	// Its objects alone removed, with a file that was in them only (one
	// not committed): its index names what is gone, and is made again.
	write(t, wt, "draft.txt", "not committed\r\n")
	// Written long before the index: git does not read again, to be sure,
	// a file whose time is the index's own.
	long := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(wt, "draft.txt"), long, long); err != nil {
		t.Fatal(err)
	}
	run("with a file not committed")
	if err := os.RemoveAll(filepath.Join(syncDir(s.root, 7), "objects")); err != nil {
		t.Fatal(err)
	}
	run("the objects removed")
	if got := read(t, d.folder(container.WorkVolume(s.project, 7)), "draft.txt"); got != "not committed\n" {
		t.Errorf("a file not committed, after the objects were removed: %q", got)
	}

	// The state removed while a container ran: what it wrote cannot be told
	// from what it was given, and is not taken.
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "orphan.txt", "x\n")
		return os.RemoveAll(syncDir(s.root, 7))
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err == nil || !strings.Contains(err.Error(), "is not known any more") || exists(wt, "orphan.txt") {
		t.Fatalf("a take with no state: %v", err)
	}
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = read(t, work, "pkg/b.txt") + fmt.Sprint(exists(work, "orphan.txt"))
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil || seen != "one\ntwo\nfalse" {
		t.Fatalf("after a take with no state: %v, %q", err, seen)
	}

	// A take of a volume that lost its git folder while its container ran
	// says so, and the next put makes it again.
	d.ran = func(work string, command []string, out io.Writer) error {
		os.RemoveAll(filepath.Join(d.folder(container.SyncVolume(s.project, 7)), "awkit-sync"))
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err == nil || !strings.Contains(err.Error(), "does not have what it was given") {
		t.Fatalf("a take of a volume without its git folder: %v", err)
	}
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = read(t, work, "pkg/b.txt")
		return nil
	}
	run("after a volume lost its git folder")
}

// What a container wrote that the worktree does not take is refused whole,
// with what to do of it, and the worktree is as it was: a git repository of
// the container's own.
func TestVolume_Refused(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "fine.txt", "fine\n")
		sub := filepath.Join(work, "vendor", "lib")
		os.MkdirAll(sub, 0o755)
		write(t, sub, "x.txt", "x\n")
		git(t, sub, "init", "-q")
		git(t, sub, "-c", "user.email=a@example.invalid", "-c", "user.name=a", "add", "x.txt")
		git(t, sub, "-c", "user.email=a@example.invalid", "-c", "user.name=a", "commit", "-q", "-m", "x")
		return nil
	}
	_, err := s.Verify(t.Context(), 7, wt, "make")
	var refused *takeError
	if !errors.As(err, &refused) || len(refused.refused) != 1 || !strings.Contains(err.Error(), "`vendor/lib` is a git repository of its own") || !strings.Contains(err.Error(), "nothing of this run is kept") {
		t.Fatalf("a git repository of the container's own: %v", err)
	}
	if exists(wt, "fine.txt") || exists(wt, "vendor") {
		t.Error("a change that was refused left files in the worktree")
	}
	// The next put removes it from the volume, .git and all.
	var seen string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = fmt.Sprint(exists(work, "vendor"), exists(work, "fine.txt"))
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if seen != "false false" {
		t.Errorf("the volume after a refused change (vendor, fine.txt): %s", seen)
	}

	// One with no commit, which git cannot even name.
	d.ran = func(work string, command []string, out io.Writer) error {
		sub := filepath.Join(work, "empty")
		os.MkdirAll(sub, 0o755)
		git(t, sub, "init", "-q")
		return nil
	}
	_, err = s.Verify(t.Context(), 7, wt, "make")
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "git repository of its own with no commit") {
		t.Fatalf("a git repository with no commit: %v", err)
	}
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = fmt.Sprint(exists(work, "empty"))
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil || seen != "false" {
		t.Fatalf("after a repository with no commit: %v, still there: %s", err, seen)
	}

	// A git repository where git ignores it is the container's to keep: a
	// build that fetches its sources there finds them again.
	d.ran = func(work string, command []string, out io.Writer) error {
		sub := filepath.Join(work, "node_modules", "dep")
		os.MkdirAll(sub, 0o755)
		git(t, sub, "init", "-q")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatalf("a git repository in an ignored folder: %v", err)
	}
	write(t, wt, "next.txt", "next\r\n")
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = fmt.Sprint(exists(work, "node_modules/dep/.git"))
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil || seen != "true" {
		t.Fatalf("an ignored repository after the next put: %v, there: %s", err, seen)
	}
}

// The names Windows has no file by, and the names that are one file where
// case is not told, are refused before anything is written.
func TestVolume_NamesTheWorktreeCannotHold(t *testing.T) {
	for path, refused := range map[string]bool{
		"aux.txt": true, "docs/NUL": true, "COM1.tar.gz": true, "lpt9": true, "con .txt": true, "a/prn.c": true,
		"auxiliary.txt": false, "console.go": false, "com10": false, "nul_test.go": false,
		"trailing.": true, "trailing ": true, "dir./x": true,
		"a:b": true, "what?.txt": true, "star*.go": true, `back\slash`: true, "pipe|x": true, "q\"uote": true, "less<x": true, "more>x": true,
		"tab\tname": true, "ok name.txt": false, "ünï.txt": false, ".hidden": false, "a/b/c.go": false,
	} {
		if got := windowsRefuses(path); (got != "") != refused {
			t.Errorf("%q: refused with %q, want refused %v", path, got, refused)
		}
	}
	pairs := sameByCase([]string{"README.md", "docs/a.txt", "Readme.md", "src/x.go", "Src/y.go", "lib", "LIB/z.go", "same", "same"})
	if fmt.Sprint(pairs) != "[[README.md Readme.md] [lib LIB/]]" {
		t.Errorf("the names that are one file where case is not told: %v", pairs)
	}

	// refused, of a tree the volume gave: the names are checked on Windows
	// only, the case where the worktree's git says names do not tell it,
	// and only of what the change adds.
	s, _, _, wt := volumeBox(t)
	view, err := s.gitOf(t.Context(), wt, nil)
	if err != nil || !view.volume {
		t.Fatalf("the worktree's view: %+v, %v", view, err)
	}
	w, err := s.workOf(t.Context(), 7, wt, view)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(w.state, "objects"), 0o755)
	blob := syncGit(t, s, 7, wt, "hash-object", "-w", "--stdin")
	// tree is a commit of the names, each an empty file, or one that holds
	// what follows its "=".
	tree := func(names ...string) string {
		var lines strings.Builder
		for _, name := range names {
			holds := blob
			if n, text, ok := strings.Cut(name, "="); ok {
				name = n
				id, err := hostGit(t.Context(), wt, w.env(), strings.NewReader(text), "hash-object", "-w", "--stdin")
				if err != nil {
					t.Fatal(err)
				}
				holds = strings.TrimSpace(id)
			}
			fmt.Fprintf(&lines, "100644 %s\t%s\x00", holds, name)
		}
		index := filepath.Join(t.TempDir(), "index")
		env := append(w.env(), "GIT_INDEX_FILE="+index)
		// As a file system that tells case has them, whatever this
		// computer's is.
		if _, err := hostGit(t.Context(), wt, env, strings.NewReader(lines.String()), "-c", "core.ignoreCase=false", "-c", "core.protectNTFS=false", "update-index", "-z", "--index-info"); err != nil {
			t.Fatal(err)
		}
		id, err := hostGit(t.Context(), wt, env, nil, "-c", "core.ignoreCase=false", "-c", "core.protectNTFS=false", "write-tree")
		if err != nil {
			t.Fatal(err)
		}
		commit, err := w.git(t.Context(), nil, "commit-tree", strings.TrimSpace(id), "-m", "t")
		if err != nil {
			t.Fatal(err)
		}
		return commit
	}
	diff := func(from, to string) []change {
		raw, err := hostGit(t.Context(), wt, w.env(), nil, "diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", from, to)
		if err != nil {
			t.Fatal(err)
		}
		return changes(raw)
	}
	// old.txt and nul are changed, not added: what the repository had
	// before is not this change's to answer for.
	base := tree("README.md", "Old.txt", "old.txt", "lib", "nul")
	next := tree("README.md", "Old.txt", "old.txt=changed", "lib", "nul=changed", "LIB/z.go", "Readme.md", "aux.txt", "fine.txt")
	for _, c := range []struct {
		goos       string
		ignoreCase bool
		want       []string
	}{
		{"windows", true, []string{"`aux.txt` cannot be a file on Windows", "`README.md` and `Readme.md` differ by the case", "`lib` and `LIB/` differ by the case"}},
		{"linux", true, []string{"`README.md` and `Readme.md` differ by the case", "`lib` and `LIB/` differ by the case"}},
		{"windows", false, []string{"`aux.txt` cannot be a file on Windows"}},
		{"linux", false, nil},
	} {
		w.s = &Sandbox{goos: c.goos}
		w.ignoreCase = c.ignoreCase
		got, err := w.refused(t.Context(), next, diff(base, next))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s, case told %v: refused %q", c.goos, !c.ignoreCase, got)
			continue
		}
		for i, want := range c.want {
			if !strings.Contains(got[i], want) {
				t.Errorf("%s, case told %v: %q, want %q", c.goos, !c.ignoreCase, got[i], want)
			}
		}
	}
}

// A worktree this computer changed while a container wrote the same file is
// not written over: the take says so, and what was written here stays.
func TestVolume_ChangedHereWhileTheContainerRan(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "a.txt", "the container's\n")
		write(t, wt, "a.txt", "written on this computer meanwhile\r\n")
		return nil
	}
	_, err := s.Verify(t.Context(), 7, wt, "make")
	if err == nil || !strings.Contains(err.Error(), "was the worktree changed on this computer while the container ran?") {
		t.Fatalf("a worktree changed while the container ran: %v", err)
	}
	if got := read(t, wt, "a.txt"); got != "written on this computer meanwhile\r\n" {
		t.Errorf("what was written here: %q", got)
	}
}

// The modes a file system cannot hold (Windows: whether a file is
// executable, whether it is a link) are the volume's to keep: what the
// repository has executable is so in the volume; what a container made
// executable, or a link, stays so there, and is staged so here once the
// engine staged the file; and a mode this computer's git changed since is
// the one the volume takes.
func TestVolume_ModesTheWorktreeCannotHold(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	// As Git for Windows sets a repository up, on every system.
	git(t, root, "config", "core.fileMode", "false")
	git(t, root, "config", "core.symlinks", "false")
	// One file to a git command, so that more than one is run.
	defer func(was int) { stagedAtOnce = was }(stagedAtOnce)
	stagedAtOnce = 1
	store := func() string { return filepath.Join(d.folder(container.SyncVolume(s.project, 7)), "awkit-sync") }
	inVolume := func(work string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "GIT_DIR="+store(), "GIT_WORK_TREE="+work)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in the volume: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// A container makes a file executable, and a link: by the file system
	// where the volume's has such things, by its git's index where the
	// test's volume is a folder of Windows.
	executable := func(work, name string) {
		if runtime.GOOS != "windows" {
			if err := os.Chmod(filepath.Join(work, name), 0o755); err != nil {
				t.Fatal(err)
			}
			return
		}
		inVolume(work, "update-index", "--add", "--chmod=+x", name)
	}
	link := func(work, name, target string) {
		if runtime.GOOS != "windows" {
			if err := os.Symlink(target, filepath.Join(work, name)); err != nil {
				t.Fatal(err)
			}
			return
		}
		write(t, work, name, target)
		blob := inVolume(work, "hash-object", "-w", name)
		inVolume(work, "update-index", "--add", "--cacheinfo", modeLink+","+blob+","+name)
	}
	modes := func(commit string) map[string]string {
		got := map[string]string{}
		for _, line := range strings.Split(syncGit(t, s, 7, wt, "ls-tree", "-r", commit), "\n") {
			meta, path, _ := strings.Cut(line, "\t")
			got[path] = strings.Fields(meta)[0]
		}
		return got
	}
	staged := func() map[string]string {
		got := map[string]string{}
		for path, e := range entries(git(t, wt, "ls-files", "--stage", "-z")) {
			got[path] = e.mode
		}
		return got
	}

	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "tool.sh", "#!/bin/sh\necho tool\n")
		executable(work, "tool.sh")
		executable(work, "a.txt")
		link(work, "current", "pkg/b.txt")
		write(t, work, "plain.txt", "plain\n")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	d.ran = nil
	st := stateOf(s, 7)
	got := modes(st.Have)
	for path, want := range map[string]string{"run.sh": modeExec, "tool.sh": modeExec, "a.txt": modeExec, "current": modeLink, "plain.txt": modeFile, "pkg/b.txt": modeFile} {
		if got[path] != want {
			t.Errorf("the tree taken has %s as %s, want %s", path, got[path], want)
		}
	}
	if len(st.Kept) != 3 || st.Kept["tool.sh"].Mode != modeExec || st.Kept["a.txt"].Mode != modeExec || st.Kept["current"].Mode != modeLink {
		t.Fatalf("the modes kept for this computer: %+v", st.Kept)
	}
	if got := read(t, wt, "current"); got != "pkg/b.txt" {
		t.Errorf("a link, where this computer has none: %q", got)
	}

	// The next put, before anything is staged here: the volume keeps what
	// the container made of them.
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	got = modes(stateOf(s, 7).Have)
	if got["tool.sh"] != modeExec || got["a.txt"] != modeExec || got["current"] != modeLink || got["plain.txt"] != modeFile {
		t.Errorf("the tree after the next put: %v", got)
	}

	// Asked before the engine staged the new files: a file this computer's
	// git has already is given its mode, and the others keep theirs for
	// when they are staged.
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	if got := staged(); got["a.txt"] != modeExec || got["tool.sh"] != "" {
		t.Fatalf("staged before the engine staged the change: %v", got)
	}
	if kept := stateOf(s, 7).Kept; len(kept) != 2 || kept["tool.sh"].Mode != modeExec || kept["current"].Mode != modeLink {
		t.Fatalf("the modes kept for the files not staged yet: %+v", kept)
	}

	// The engine stages the change: this computer's git makes ordinary
	// files of them, and Staged gives them the volume's modes. A sandbox
	// that keeps no worktree in a volume gives none, and another folder
	// than the lane's worktree is given none.
	git(t, wt, "add", "-A")
	if got := staged(); got["tool.sh"] != modeFile || got["current"] != modeFile {
		t.Fatalf("what this computer's git staged by itself: %v", got)
	}
	s.volume = false
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	s.volume = true
	if err := s.Staged(t.Context(), 7, root); err != nil {
		t.Fatal(err)
	}
	if err := s.Staged(t.Context(), 8, wt); err != nil {
		t.Fatal(err)
	}
	if got := staged(); got["tool.sh"] != modeFile || got["current"] != modeFile || len(stateOf(s, 7).Kept) != 2 {
		t.Fatalf("modes were staged with no volume, or for another folder or lane: %v, kept %+v", got, stateOf(s, 7).Kept)
	}
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	got = staged()
	for path, want := range map[string]string{"run.sh": modeExec, "tool.sh": modeExec, "a.txt": modeExec, "current": modeLink, "plain.txt": modeFile} {
		if got[path] != want {
			t.Errorf("staged, %s is %s, want %s", path, got[path], want)
		}
	}
	if kept := stateOf(s, 7).Kept; len(kept) != 0 {
		t.Errorf("modes still kept once the worktree's index has them: %+v", kept)
	}
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	git(t, wt, "-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "-q", "-m", "the change")

	// This computer's git changes a mode after (a rebase onto a commit
	// that did): the volume takes it, and Staged does not put the old one
	// back.
	git(t, wt, "update-index", "--chmod=-x", "a.txt")
	git(t, wt, "update-index", "--chmod=+x", "plain.txt")
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	got = modes(stateOf(s, 7).Have)
	if got["a.txt"] != modeFile || got["plain.txt"] != modeExec || got["tool.sh"] != modeExec || got["current"] != modeLink {
		t.Errorf("the tree after this computer's git changed modes: %v", got)
	}
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	if got := staged(); got["a.txt"] != modeFile || got["plain.txt"] != modeExec {
		t.Errorf("staged after this computer's git changed modes: %v", got)
	}

	// A container changes what an executable file of the repository
	// holds. Its mode is kept with that content until this computer's own
	// index is seen to have it, and from then on that index says: a bit it
	// takes away after is taken away in the volume.
	d.ran = func(work string, command []string, out io.Writer) error {
		return os.WriteFile(filepath.Join(work, "run.sh"), []byte("#!/bin/sh\necho changed\n"), 0o755)
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if kept := stateOf(s, 7).Kept; kept["run.sh"].Mode != modeExec {
		t.Fatalf("the mode kept of a file whose content a container changed: %+v", kept)
	}
	d.ran = nil
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if kept := stateOf(s, 7).Kept; len(kept) != 0 {
		t.Fatalf("a mode this computer's index has is still kept: %+v", kept)
	}
	git(t, wt, "update-index", "--chmod=-x", "run.sh")
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if got := modes(stateOf(s, 7).Have); got["run.sh"] != modeFile {
		t.Errorf("a bit this computer's git took away after: run.sh is %s in the volume", got["run.sh"])
	}

	// A container takes the bit away again, and makes more files
	// executable.
	d.ran = func(work string, command []string, out io.Writer) error {
		if runtime.GOOS != "windows" {
			os.Chmod(filepath.Join(work, "tool.sh"), 0o644)
		} else {
			inVolume(work, "update-index", "--chmod=-x", "tool.sh")
		}
		for _, name := range []string{"second.sh", "third.sh", "fourth.sh"} {
			write(t, work, name, "#!/bin/sh\n")
			executable(work, name)
		}
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	st = stateOf(s, 7)
	if len(st.Kept) != 4 || st.Kept["tool.sh"].Mode != modeFile || st.Kept["second.sh"].Mode != modeExec {
		t.Fatalf("the modes kept: %+v", st.Kept)
	}
	// A kept file a container writes anew keeps its mode with what it
	// holds now; one it removes is kept no more; and neither is one this
	// computer removes.
	was := st.Kept["second.sh"].Blob
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "second.sh", "#!/bin/sh\necho more\n")
		executable(work, "second.sh")
		return os.Remove(filepath.Join(work, "third.sh"))
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	st = stateOf(s, 7)
	if len(st.Kept) != 3 || st.Kept["second.sh"].Mode != modeExec || st.Kept["second.sh"].Blob == was || st.Kept["fourth.sh"].Mode != modeExec {
		t.Fatalf("the modes kept after a container wrote one anew and removed one: %+v", st.Kept)
	}
	d.ran = nil
	os.Remove(filepath.Join(wt, "fourth.sh"))
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	st = stateOf(s, 7)
	if _, still := st.Kept["fourth.sh"]; still || len(st.Kept) != 2 {
		t.Fatalf("the modes kept after this computer removed a file: %+v", st.Kept)
	}
	if got := modes(st.Have); got["second.sh"] != modeExec || got["tool.sh"] != modeFile {
		t.Errorf("the tree: second.sh %s, tool.sh %s", got["second.sh"], got["tool.sh"])
	}
	write(t, wt, "second.sh", "#!/bin/sh\necho rewritten here\r\n")
	git(t, wt, "add", "-A")
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	got = staged()
	if got["tool.sh"] != modeFile || got["second.sh"] != modeFile {
		t.Errorf("staged: tool.sh %s (the container took the bit away), second.sh %s (rewritten here since)", got["tool.sh"], got["second.sh"])
	}
	if kept := stateOf(s, 7).Kept; len(kept) != 0 {
		t.Errorf("modes still kept: %+v", kept)
	}

}

// A file system that holds the modes itself needs none kept.
func TestVolume_ModesTheWorktreeHolds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the file system of Windows holds neither")
	}
	s, d, _, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "tool.sh", "#!/bin/sh\n")
		os.Chmod(filepath.Join(work, "tool.sh"), 0o755)
		return os.Symlink("pkg/b.txt", filepath.Join(work, "current"))
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if kept := stateOf(s, 7).Kept; len(kept) != 0 {
		t.Errorf("modes kept where the file system holds them: %+v", kept)
	}
	info, err := os.Lstat(filepath.Join(wt, "tool.sh"))
	if err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("an executable file here: %v, %v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(wt, "current")); err != nil || target != "pkg/b.txt" {
		t.Errorf("a link here: %q, %v", target, err)
	}
}

// A lane that ended leaves nothing: its volumes go with its cache, and what
// this computer kept of their sync; a sweep removes what was kept of lanes
// that ended while no engine was there.
func TestVolume_Dropped(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if len(d.volumes) != 3 {
		t.Fatalf("the lane's volumes: %v", d.volumes)
	}
	if _, err := os.Stat(syncDir(s.root, 7)); err != nil {
		t.Fatal(err)
	}
	if err := s.DropCache(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if len(d.volumes) != 0 {
		t.Errorf("volumes left after the lane ended: %v", d.volumes)
	}
	if _, err := os.Stat(syncDir(s.root, 7)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lane's sync is still kept: %v", err)
	}

	for _, issue := range []int{3, 4} {
		if err := os.MkdirAll(filepath.Join(syncDir(s.root, issue), "objects"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(filepath.Dir(syncDir(s.root, 0)), "not-a-lane"), 0o755)
	if _, err := s.SweepCaches(t.Context(), func(issue int) bool { return issue == 4 }); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(filepath.Dir(syncDir(s.root, 0)))
	if len(left) != 1 || left[0].Name() != "4" {
		t.Errorf("what a sweep left of the lanes' syncs: %v", left)
	}
}

// A worktree with a submodule, and the project's own checkout, stay folders
// of this computer: a submodule's files are in no tree of the repository's,
// and the project's folder is no lane's.
func TestVolume_NotForEveryFolder(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	view, err := s.gitOf(t.Context(), root, func() (string, error) { return t.TempDir(), nil })
	if err != nil || view.volume {
		t.Fatalf("the project's own checkout: %+v, %v", view, err)
	}
	// A submodule, by the index alone: nothing is checked out of it.
	git(t, wt, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))+",libs/sub")
	view, err = s.gitOf(t.Context(), wt, func() (string, error) { return t.TempDir(), nil })
	if err != nil || view.volume {
		t.Fatalf("a worktree with a submodule: %+v, %v", view, err)
	}
	if !slices.ContainsFunc(view.mounts, func(m agent.Mount) bool { return m.Target == agent.ContainerWork+"/.git" && m.ReadOnly }) {
		t.Errorf("a worktree that stays a folder has no shield over its .git: %+v", view.mounts)
	}
	d.ran = func(work string, command []string, out io.Writer) error {
		if work != wt {
			t.Errorf("the verify container of a worktree with a submodule works in %s", work)
		}
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if d.puts != 0 || d.takes != 0 {
		t.Errorf("%d puts and %d takes for a folder of this computer", d.puts, d.takes)
	}
	// A folder that is no git repository has no view, and no volume.
	plain := t.TempDir()
	if view, err := s.gitOf(t.Context(), plain, nil); err != nil || view != nil {
		t.Fatalf("a folder with no git: %+v, %v", view, err)
	}
}

// Two containers of one lane that write at once share its volume: neither's
// put takes the other's work away, and each take brings what the volume
// holds by then.
func TestVolume_TwoWriters(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	view, err := s.gitOf(t.Context(), wt, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := s.workOf(t.Context(), 7, wt, view)
	second, _ := s.workOf(t.Context(), 7, wt, view)
	if err := first.put(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	volume := d.folder(first.volume)
	write(t, volume, "first.txt", "first\n")
	if err := second.put(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if !exists(volume, "first.txt") {
		t.Fatal("the second container's put took the first's work away")
	}
	write(t, volume, "second.txt", "second\n")
	// A container that only reads comes meanwhile: the two still write,
	// and what they left is still to be taken.
	reader, _ := s.workOf(t.Context(), 7, wt, view)
	if err := reader.put(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if st := stateOf(s, 7); !st.Open || s.laneOf(7).writers != 2 || !exists(volume, "second.txt") {
		t.Fatalf("after a reader's put under two writers: %+v, %d writers", st, s.laneOf(7).writers)
	}
	if err := first.take(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !exists(wt, "first.txt") || !exists(wt, "second.txt") {
		t.Error("the first take did not bring what the volume held")
	}
	if st := stateOf(s, 7); !st.Open || s.laneOf(7).writers != 1 {
		t.Errorf("with one container still writing: %+v, %d writers", st, s.laneOf(7).writers)
	}
	write(t, volume, "third.txt", "third\n")
	if err := second.take(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !exists(wt, "third.txt") {
		t.Error("the second take did not bring what was written after the first")
	}
	if st := stateOf(s, 7); st.Open || s.laneOf(7).writers != 0 {
		t.Errorf("with no container writing: %+v, %d writers", st, s.laneOf(7).writers)
	}
}

// A sandbox made with no word of it keeps worktrees in volumes on Windows
// only.
func TestVolume_ByTheSystem(t *testing.T) {
	t.Setenv(MountEnv, "")
	root, cfg := project(t)
	// project sets the word where there is none: take it away again.
	os.Unsetenv(MountEnv)
	was := goos
	defer func() { goos = was }()
	for system, want := range map[string]bool{"windows": true, "linux": false, "darwin": false} {
		goos = system
		s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, true)})
		if err != nil {
			// A project folder that Windows' Docker Desktop cannot mount
			// is another test's.
			t.Logf("%s: %v", system, err)
			continue
		}
		if s.volume != want {
			t.Errorf("on %s the worktrees are in volumes: %v", system, s.volume)
		}
		s.Close()
	}
}
