package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// A lane whose worktree is another folder than the one its volume was in
// step with has the volume brought to that folder's tree, and nothing this
// computer kept of the first folder's files is taken for the second's: not
// their modes, and not what the index knew of them (a file the second has
// with the line endings of Windows in the repository keeps them).
func TestVolume_AnotherWorktree(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "made.txt", "made in the first\n")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	w := &work{state: syncDir(s.root, 7)}
	st := w.load()
	st.Kept = map[string]keptMode{"a.txt": {Mode: modeExec, Blob: strings.TrimSpace(git(t, wt, "rev-parse", "HEAD:a.txt"))}}
	if err := w.save(st); err != nil {
		t.Fatal(err)
	}

	_, other := worktree(t, root)
	write(t, other, "legacy.bat", "rem one\r\nrem two\r\n")
	git(t, other, "-c", "core.autocrlf=false", "add", "legacy.bat")
	git(t, other, "commit", "-q", "-m", "a file with the line endings of Windows")
	var seen map[string]string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = map[string]string{"made": fmt.Sprint(exists(work, "made.txt")), "legacy": read(t, work, "legacy.bat"), "a.txt": read(t, work, "a.txt")}
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, other, "make"); err != nil {
		t.Fatal(err)
	}
	if seen["made"] != "false" || seen["legacy"] != "rem one\r\nrem two\r\n" || seen["a.txt"] != "a\n" {
		t.Errorf("the volume, for another worktree: %q", seen)
	}
	st = stateOf(s, 7)
	if st.Dir != other || len(st.Kept) != 0 {
		t.Errorf("the lane's state for another worktree: %+v", st)
	}
	if dirty := git(t, other, "status", "--porcelain"); strings.TrimSpace(dirty) != "" {
		t.Errorf("the other worktree was changed:\n%s", dirty)
	}
}

// Which modes a file system does not hold is said by its git, one by one:
// only what it cannot say is given to the tree from elsewhere.
func TestVolume_OneModeTheWorktreeCannotHold(t *testing.T) {
	for _, c := range []struct {
		fileMode, symlinks bool
		exec, link         bool
	}{{true, true, false, false}, {false, true, true, false}, {true, false, false, true}, {false, false, true, true}} {
		w := &work{fileMode: c.fileMode, symlinks: c.symlinks}
		if w.lossy(modeExec) != c.exec || w.lossy(modeLink) != c.link || w.lossy(modeFile) || w.lossy(modeGitlink) || w.lossy(modeNone) {
			t.Errorf("file modes %v, links %v: executable lost %v, link lost %v, file lost %v", c.fileMode, c.symlinks, w.lossy(modeExec), w.lossy(modeLink), w.lossy(modeFile))
		}
	}

	s, _, _, wt := volumeBox(t)
	view, err := s.gitOf(t.Context(), wt, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.workOf(t.Context(), 7, wt, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.state, "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	// This computer's git made a.txt executable and current a link (a
	// checkout of a commit that has them so), where the file system shows
	// neither: the index says so, and the files are ordinary ones.
	write(t, wt, "current", "pkg/b.txt")
	blob := strings.TrimSpace(git(t, wt, "hash-object", "-w", "current"))
	git(t, wt, "update-index", "--add", "--cacheinfo", modeLink+","+blob+",current")
	git(t, wt, "update-index", "--chmod=+x", "a.txt")
	modes := func(fileMode, symlinks bool) map[string]string {
		t.Helper()
		os.Remove(filepath.Join(w.state, "index"))
		w.fileMode, w.symlinks = fileMode, symlinks
		// As the git of such a file system reads the worktree.
		git(t, wt, "config", "core.fileMode", fmt.Sprint(fileMode))
		git(t, wt, "config", "core.symlinks", fmt.Sprint(symlinks))
		st := syncState{}
		listed, err := w.real(t.Context(), nil, "ls-files", "--stage", "-z")
		if err != nil {
			t.Fatal(err)
		}
		tree, err := w.tree(t.Context(), &st, listed)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, line := range strings.Split(syncGit(t, s, 7, wt, "ls-tree", "-r", tree), "\n") {
			meta, path, _ := strings.Cut(line, "\t")
			got[path] = strings.Fields(meta)[0]
		}
		return got
	}
	if got := modes(false, false); got["a.txt"] != modeExec || got["current"] != modeLink || got["run.sh"] != modeExec || got["pkg/b.txt"] != modeFile {
		t.Errorf("a file system that holds neither: %v", got)
	}
	// The other two are told apart only where the file system holds what
	// its git says it does: Windows holds neither.
	if runtime.GOOS == "windows" {
		return
	}
	if got := modes(false, true); got["a.txt"] != modeExec || got["current"] != modeFile {
		t.Errorf("a file system that holds links and no executable bit: %v", got)
	}
	if got := modes(true, false); got["a.txt"] != modeFile || got["current"] != modeLink {
		t.Errorf("a file system that holds the executable bit and no links: %v", got)
	}
}

// What a container of the sync says is believed only when it says what it
// did: a put that ends well and says nothing did nothing, and a take that
// says anything but what it found brings nothing.
func TestVolume_WhatASyncContainerSays(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	d.breakPut = errors.New("fatal: early EOF")
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err == nil || !strings.Contains(err.Error(), "could not be brought to the worktree's tree") || !strings.Contains(err.Error(), "early EOF") {
		t.Fatalf("a put whose container failed: %v", err)
	}
	d.silentPut = true
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err == nil || !strings.Contains(err.Error(), "was not brought to the worktree's tree") {
		t.Fatalf("a put that said nothing: %v", err)
	}
	if st := stateOf(s, 7); st.Have != "" || s.laneOf(7).writers != 0 {
		t.Fatalf("after a put that said nothing: %+v, %d writers", st, s.laneOf(7).writers)
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	have := stateOf(s, 7).Have
	for _, said := range []string{
		"hello\n",
		syncMark + " took\n",
		syncMark + " took not-an-object\n",
		syncMark + " moved " + have + "\n",
		"other took " + have + "\n",
		syncMark + " took " + have + " and more\n",
	} {
		d.takeSays = said
		_, err := s.Verify(t.Context(), 7, wt, "make")
		if err == nil || !strings.Contains(err.Error(), "not what it found") {
			t.Errorf("a take that said %q: %v", said, err)
		}
		if st := stateOf(s, 7); !st.Open || st.Have != have {
			t.Errorf("after a take that said %q: %+v", said, st)
		}
	}
	// One that found nothing new says so, and that is taken.
	d.takeSays = syncMark + " same " + have + "\n"
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil || stateOf(s, 7).Open {
		t.Fatalf("a take that found nothing new: %v, %+v", err, stateOf(s, 7))
	}
}

// The objects a volume gives are checked by this computer's git before
// anything is made of them: a tree with a .git in it, which no git writes
// from files, is not taken.
func TestVolume_ObjectsGitDoesNotTake(t *testing.T) {
	s, _, _, wt := volumeBox(t)
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	view, err := s.gitOf(t.Context(), wt, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.workOf(t.Context(), 7, wt, view)
	if err != nil {
		t.Fatal(err)
	}
	st := stateOf(s, 7)
	// Made where no check is in the way: a repository of the test's own.
	scratch := t.TempDir()
	git(t, scratch, "init", "-q")
	make := func(in string, args ...string) string {
		t.Helper()
		out, err := hostGit(t.Context(), scratch, []string{"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.invalid", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.invalid"}, strings.NewReader(in), args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	blob := strings.TrimSpace(make("[core]\n\tfsmonitor = touch pwned\n", "hash-object", "-w", "--stdin"))
	inner := strings.TrimSpace(make("100644 blob "+blob+"\tconfig\n", "mktree"))
	tree := strings.TrimSpace(make("040000 tree "+inner+"\t.git\n", "mktree"))
	commit := strings.TrimSpace(make("", "commit-tree", tree, "-m", "x"))
	pack := make(commit+"\n", "pack-objects", "--revs", "--stdout", "-q")
	err = w.bring(t.Context(), &st, commit, pack)
	if err == nil || !strings.Contains(err.Error(), "are not ones git takes") {
		t.Fatalf("a tree with a .git in it: %v", err)
	}
	if exists(wt, ".git/config") || st.Have == commit {
		t.Fatal("a tree with a .git in it was made something of")
	}
	if now, err := os.ReadFile(filepath.Join(wt, ".git")); err != nil || !strings.HasPrefix(string(now), "gitdir: ") {
		t.Fatalf("the worktree's .git: %q, %v", now, err)
	}
}

// A run that was stopped is taken all the same: what its container wrote
// until then is in the worktree, as a folder of this computer would have
// it.
func TestVolume_ARunThatWasStopped(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "half.txt", "written before the stop\n")
		cancel()
		return errors.New("signal: killed")
	}
	_, err := s.Verify(ctx, 7, wt, "make")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a verify that was stopped: %v", err)
	}
	if got := read(t, wt, "half.txt"); got != "written before the stop\r\n" {
		t.Errorf("what a stopped run wrote: %q", got)
	}
	if st := stateOf(s, 7); st.Open || s.laneOf(7).writers != 0 {
		t.Errorf("after a run that was stopped: %+v, %d writers", st, s.laneOf(7).writers)
	}
}

// On Windows, a worktree its containers have in a volume is mounted from
// nowhere, however deep it is: Docker Desktop's limit is of the folders it
// mounts.
func TestVolume_ADeepWorktreeOnWindows(t *testing.T) {
	s, d, root, _ := volumeBox(t)
	s.goos = "windows"
	deep := filepath.Join(deeper(t, t.TempDir(), container.DesktopMountDepth), "wt")
	git(t, root, "worktree", "add", "-q", "-b", "feat/deep", deep)
	var seen string
	d.ran = func(work string, command []string, out io.Writer) error {
		seen = read(t, work, "a.txt")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, deep, "make"); err != nil || seen != "a\n" {
		t.Fatalf("verify in a deep worktree: %v, %q", err, seen)
	}
	inner := &captured{}
	for _, role := range []agent.Role{agent.Reviewer, agent.Implementer} {
		res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(role, agent.Profile{}), Dir: deep, Issue: 7, StateRoot: s.root})
		if res.Status != agent.StatusOK {
			t.Fatalf("the %s in a deep worktree: %+v", role, res)
		}
	}
	// One that stays a folder of this computer is still refused, before
	// anything is made for it.
	s.volume = false
	d.calls = nil
	if _, err := s.Verify(t.Context(), 7, deep, "make"); err == nil || !strings.Contains(err.Error(), "Docker Desktop on Windows") {
		t.Fatalf("a deep worktree that is mounted: %v", err)
	}
	if strings.Contains(d.said(), "network create") {
		t.Error("a deep worktree that is mounted had a network made for it")
	}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: deep, Issue: 7, StateRoot: s.root})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "Docker Desktop on Windows") {
		t.Fatalf("the reviewer in a deep worktree that is mounted: %+v", res)
	}
}

// An agent whose work the worktree does not take has failed, and says why
// to whoever makes the change again: with how the agent itself ended, when
// it did not end well.
func TestVolume_AnAgentWhoseWorkIsRefused(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	inner := &captured{during: func(env agent.Envelope) {
		sub := filepath.Join(d.folder(env.Container.Work), "third_party")
		os.MkdirAll(sub, 0o755)
		write(t, sub, "x.txt", "x\n")
		git(t, sub, "init", "-q")
		git(t, sub, "-c", "user.email=a@example.invalid", "-c", "user.name=a", "add", "x.txt")
		git(t, sub, "-c", "user.email=a@example.invalid", "-c", "user.name=a", "commit", "-q", "-m", "x")
	}}
	env := agent.Envelope{Profile: agent.Defaults(agent.Implementer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), env)
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "`third_party` is a git repository of its own") || strings.Contains(res.Error, "itself ended") {
		t.Fatalf("an agent that left a git repository: %+v", res)
	}
	if exists(wt, "third_party") {
		t.Error("a refused change is in the worktree")
	}
	res = (&Runner{Inner: failedRunner{inner}, Sandbox: s}).Run(t.Context(), env)
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "`third_party` is a git repository of its own") ||
		!strings.Contains(res.Error, "(the implementer itself ended timeout: the implementer ran past its 30 minutes)") {
		t.Fatalf("an agent that ran out of time and left a git repository: %+v", res)
	}
}

// Git in a lane's containers has an index of the volume's own, made of what
// this computer's index holds: with this computer's index, whose sizes are
// of this computer's files, it takes every file whose lines end otherwise
// for a changed one. The index is made again when this computer's changes,
// and after a container that may have written it.
func TestVolume_TheContainersGit(t *testing.T) {
	s, d, _, wt := volumeBox(t)
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	volume := d.folder(container.WorkVolume(s.project, 7))
	hostGitDir := strings.TrimSpace(git(t, wt, "rev-parse", "--absolute-git-dir"))
	// As git in a container reads the volume: the repository's git folder,
	// the volume's files, and the index it is told.
	inContainer := func(index string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "core.autocrlf=false", "-c", "core.eol=lf"}, args...)...)
		cmd.Dir = volume
		cmd.Env = append(os.Environ(), "GIT_DIR="+hostGitDir, "GIT_WORK_TREE="+volume, "GIT_OPTIONAL_LOCKS=0")
		if index != "" {
			cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v as a container runs it: %v", args, err)
		}
		return string(out)
	}
	own := filepath.Join(volume, ".git", "index")
	if status := inContainer(own, "status", "--porcelain"); status != "" {
		t.Fatalf("with the volume's index, files no one changed read as changed:\n%s", status)
	}
	// Why it has one: this computer's index is of files of another size.
	if status := inContainer("", "status", "--porcelain"); !strings.Contains(status, " M a.txt") {
		t.Logf("with this computer's index, a.txt does not read as changed here: %q", status)
	}

	// A file changed here, and one staged here: git in the next container
	// says so, of each what this computer's git says.
	write(t, wt, "a.txt", "a\r\nmore\r\n")
	write(t, wt, "pkg/b.txt", "one\r\ntwo\r\nthree\r\n")
	git(t, wt, "add", "pkg/b.txt")
	inner := &captured{}
	reviewer := agent.Envelope{Profile: agent.Defaults(agent.Reviewer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: s.root}
	if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), reviewer); res.Status != agent.StatusOK {
		t.Fatalf("the reviewer: %+v", res)
	}
	if status := inContainer(own, "status", "--porcelain"); status != " M a.txt\nM  pkg/b.txt\n" {
		t.Fatalf("what git in the container says of a change made and one staged here:\n%s", status)
	}
	if staged := inContainer(own, "diff", "--cached", "--name-only"); staged != "pkg/b.txt\n" {
		t.Errorf("what git in the container says is staged: %q", staged)
	}

	// Only this computer's index changes (the engine stages the rest): the
	// volume's index is made again, though no file is put.
	puts, resets := d.puts, d.resets
	git(t, wt, "add", "a.txt")
	if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), reviewer); res.Status != agent.StatusOK {
		t.Fatalf("the reviewer: %+v", res)
	}
	if d.puts != puts+1 || d.resets != resets {
		t.Errorf("after this computer's index changed: %d puts (%d of the files) more", d.puts-puts, d.resets-resets)
	}
	if status := inContainer(own, "status", "--porcelain"); status != "M  a.txt\nM  pkg/b.txt\n" {
		t.Errorf("what git in the container says once both are staged here:\n%s", status)
	}

	// A container that may write wrote the volume's index, and left what
	// it liked in its .git: the next container's is made anew.
	d.ran = func(work string, command []string, out io.Writer) error {
		os.WriteFile(filepath.Join(work, ".git", "index"), []byte("not an index"), 0o644)
		os.MkdirAll(filepath.Join(work, ".git", "hooks"), 0o755)
		return os.WriteFile(filepath.Join(work, ".git", "config"), []byte("[core]\n\tfsmonitor = touch pwned\n"), 0o644)
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if exists(wt, ".git/config") || exists(wt, ".git/hooks") {
		t.Fatal("what a container wrote in the volume's .git came to the worktree")
	}
	if res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), reviewer); res.Status != agent.StatusOK {
		t.Fatalf("the reviewer: %+v", res)
	}
	if exists(volume, ".git/config") || exists(volume, ".git/hooks") {
		t.Error("what a container wrote in the volume's .git is there for the next container")
	}
	if status := inContainer(own, "status", "--porcelain"); status != "M  a.txt\nM  pkg/b.txt\n" {
		t.Errorf("git in the container after one wrote the volume's index:\n%s", status)
	}
	if head := read(t, volume, ".git/HEAD"); !strings.HasPrefix(head, "ref: refs/heads/feat/") {
		t.Errorf("the volume's HEAD: %q", head)
	}
}

// What a HEAD says is a branch or a commit, and nothing else is written to
// the volume as one.
func TestHeadLine(t *testing.T) {
	for line, want := range map[string]bool{
		"ref: refs/heads/feat/ai-issue-7":                                  true,
		"ref: refs/heads/develop":                                          true,
		"0123456789abcdef0123456789abcdef01234567":                         true,
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef": true,
		"":                               false,
		"ref: refs/heads/with space":     false,
		"ref: heads/develop":             false,
		"0123456789abcdef":               false,
		"ref: refs/heads/x\nref: refs/y": false,
		"gitdir: /somewhere":             false,
	} {
		if got := headLine.MatchString(line); got != want {
			t.Errorf("%q is a HEAD's line: %v, want %v", line, got, want)
		}
	}
}

// A file a container made executable, whose lines it ended as Windows does:
// this computer's git stages it with its lines ended as the repository has
// them, and the mode is given to what was staged, which is left as it is.
func TestVolume_AModeOfAFileWithOtherLineEndings(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	git(t, root, "config", "core.fileMode", "false")
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "win.sh", "#!/bin/sh\r\necho x\r\n")
		return d.executable(s, 7, work, "win.sh")
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, wt, "win.sh"); got != "#!/bin/sh\r\necho x\r\n" {
		t.Fatalf("the file here: %q", got)
	}
	kept := stateOf(s, 7).Kept["win.sh"]
	git(t, wt, "add", "-A")
	before := entries(git(t, wt, "ls-files", "--stage", "-z"))["win.sh"]
	if before.mode != modeFile || before.blob == kept.Blob {
		t.Fatalf("what this computer's git staged by itself: %+v (the container's content is %s)", before, kept.Blob)
	}
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatal(err)
	}
	after := entries(git(t, wt, "ls-files", "--stage", "-z"))["win.sh"]
	if after.mode != modeExec || after.blob != before.blob {
		t.Errorf("staged: %+v, want the mode %s of what was staged (%s)", after, modeExec, before.blob)
	}
}

// A sync that was killed leaves a lock on the index it was writing, here or
// in the volume: the next one removes it, and the lane goes on.
func TestVolume_ALockLeftBehind(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	git(t, root, "config", "core.fileMode", "false")
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "tool.sh", "#!/bin/sh\n")
		return d.executable(s, 7, work, "tool.sh")
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	here := filepath.Join(syncDir(s.root, 7), "index.lock")
	there := filepath.Join(d.folder(container.SyncVolume(s.project, 7)), "awkit-sync", "index.lock")
	lock := func() {
		t.Helper()
		for _, path := range []string{here, there} {
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Before a put that has files to bring, and the take after it.
	lock()
	write(t, wt, "next.txt", "next\r\n")
	d.ran = func(work string, command []string, out io.Writer) error {
		lock()
		write(t, work, "made.txt", "made\n")
		return nil
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatalf("a run after a sync that was killed: %v", err)
	}
	if !exists(wt, "made.txt") || !exists(d.folder(container.WorkVolume(s.project, 7)), "next.txt") {
		t.Error("a run after a sync that was killed did not put, or did not take")
	}
	// Before the modes are staged.
	lock()
	git(t, wt, "add", "-A")
	if err := s.Staged(t.Context(), 7, wt); err != nil {
		t.Fatalf("the modes after a sync that was killed: %v", err)
	}
	if got := entries(git(t, wt, "ls-files", "--stage", "-z"))["tool.sh"].mode; got != modeExec {
		t.Errorf("tool.sh is staged as %s", got)
	}
}

// A mode a container gave a file is of what the file held then: written
// anew on this computer, the file is an ordinary one in the volume again,
// and its mode is kept no more.
func TestVolume_AModeOfOtherContent(t *testing.T) {
	s, d, root, wt := volumeBox(t)
	git(t, root, "config", "core.fileMode", "false")
	d.ran = func(work string, command []string, out io.Writer) error {
		write(t, work, "gen.sh", "#!/bin/sh\necho generated\n")
		write(t, work, "keep.sh", "#!/bin/sh\necho kept\n")
		if err := d.executable(s, 7, work, "gen.sh"); err != nil {
			return err
		}
		return d.executable(s, 7, work, "keep.sh")
	}
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	if kept := stateOf(s, 7).Kept; kept["gen.sh"].Mode != modeExec || kept["keep.sh"].Mode != modeExec {
		t.Fatalf("the modes kept: %+v", kept)
	}
	write(t, wt, "gen.sh", "#!/bin/sh\r\necho written anew here\r\n")
	d.ran = nil
	if _, err := s.Verify(t.Context(), 7, wt, "make"); err != nil {
		t.Fatal(err)
	}
	st := stateOf(s, 7)
	got := map[string]string{}
	for _, line := range strings.Split(syncGit(t, s, 7, wt, "ls-tree", "-r", st.Have), "\n") {
		meta, path, _ := strings.Cut(line, "\t")
		got[path] = strings.Fields(meta)[0]
	}
	if got["gen.sh"] != modeFile || got["keep.sh"] != modeExec {
		t.Errorf("in the volume, gen.sh (written anew here) is %s and keep.sh %s", got["gen.sh"], got["keep.sh"])
	}
	if _, still := st.Kept["gen.sh"]; still || st.Kept["keep.sh"].Mode != modeExec {
		t.Errorf("the modes kept after one file was written anew: %+v", st.Kept)
	}
}
