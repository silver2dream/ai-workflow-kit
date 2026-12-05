package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// TestRealWorktreeInAVolume has a lane's verify containers work in a real
// volume of docker's, kept in step with a worktree of this computer
// (design.md §5.8, "設計（3.5）"): the volume's files end their lines as the
// repository has them and the worktree's as this computer's git checks them
// out; an executable script runs; what a container writes, changes and
// removes is in the worktree after; what git ignores stays in the volume
// for the next container; a file made executable and a link are staged as
// such whatever this computer's file system holds; what the worktree cannot
// hold is refused whole, with why; and the lane's volumes go with it. The
// same work is timed with the worktree bound in as a folder, and both times
// are logged. It is skipped unless AWKIT_REAL_CONTAINERS names volume; the
// image of a Go 1.22 project must be built (awkit image build), and
// AWKIT_EGRESS_DIR may name the proxy's folder. No model is asked and
// nothing is signed in.
func TestRealWorktreeInAVolume(t *testing.T) {
	if !slices.Contains(strings.Split(os.Getenv("AWKIT_REAL_CONTAINERS"), ","), "volume") {
		t.Skip("set AWKIT_REAL_CONTAINERS to volume to keep a worktree in a real volume")
	}
	nl := string(rune(10))
	crlf := string(rune(13)) + nl
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".ai"), 0o755)
	os.WriteFile(layout.Config(root), []byte("version: \"1.0\""+nl+"project: {name: rally, type: single-repo}"+nl+"repos:"+nl+"  - {name: root, path: ./, type: root, language: go}"+nl+"git: {integration_branch: develop}"+nl), 0o644)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	// The project: a Go module of 60 packages, 3000 other files, a script
	// that is executable in the repository, and a folder git ignores.
	git(t, root, "init", "-q", "-b", "develop")
	git(t, root, "config", "user.email", "t@example.invalid")
	git(t, root, "config", "user.name", "t")
	git(t, root, "config", "core.autocrlf", "true")
	write(t, root, "go.mod", "module example.com/rally"+nl+nl+"go 1.22"+nl)
	for p := 1; p <= 60; p++ {
		for f := 1; f <= 5; f++ {
			write(t, root, fmt.Sprintf("pkg%d/f%d.go", p, f), fmt.Sprintf("package pkg%d"+nl+nl+"import \"strings\""+nl+nl+"// F%d says it louder."+nl+"func F%d(s string) string { return strings.ToUpper(s) }"+nl, p, f, f))
		}
	}
	for i := 1; i <= 3000; i++ {
		write(t, root, fmt.Sprintf("docs/n%d.txt", i), fmt.Sprintf("line %d"+nl, i))
	}
	write(t, root, "a.txt", "a"+nl)
	write(t, root, "scripts/build.sh", "#!/bin/sh"+nl+"echo built"+nl)
	write(t, root, ".gitignore", "node_modules/"+nl+".ai/state/"+nl)
	git(t, root, "add", "-A")
	git(t, root, "update-index", "--chmod=+x", "scripts/build.sh")
	git(t, root, "commit", "-q", "-m", "first")
	_, wt := worktree(t, root)
	if got := read(t, wt, "a.txt"); got != "a"+crlf {
		t.Fatalf("the worktree's checkout: %q", got)
	}
	const issue = 7
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	box := func(mount string) *Sandbox {
		t.Helper()
		t.Setenv(MountEnv, mount)
		s, err := New(ctx, Options{Root: root, Cfg: cfg, Log: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// What a build and a look at every file cost, by where the worktree is.
	const work = "git status --short | wc -l && go build ./... && go vet ./... && find . -path ./.git -prune -o -type f -print | xargs cat | wc -c"
	timed := func(s *Sandbox, what string) time.Duration {
		t.Helper()
		started := time.Now()
		out, err := s.Verify(ctx, issue, wt, work)
		took := time.Since(started)
		if err != nil {
			t.Fatalf("%s: %v%s%s", what, err, nl, out)
		}
		t.Logf("%s: %v (%s)", what, took.Round(100*time.Millisecond), strings.Join(strings.Fields(out), " "))
		return took
	}

	bound := box(mountBind)
	timed(bound, "the worktree bound in as a folder, first")
	slow := timed(bound, "the worktree bound in as a folder, again")
	bound.Close()

	s := box(mountVolume)
	defer s.Close()
	defer s.DropCache(context.Background(), issue)
	timed(s, "the worktree in a volume, first (the whole tree is put)")
	fast := timed(s, "the worktree in a volume, again")
	t.Logf("again: the folder %v, the volume %v", slow.Round(100*time.Millisecond), fast.Round(100*time.Millisecond))
	if dirty := git(t, wt, "status", "--porcelain"); strings.TrimSpace(dirty) != "" {
		t.Fatalf("a build changed the worktree:%s%s", nl, dirty)
	}

	// What the container sees, and what it writes.
	script := strings.Join([]string{
		"echo cr=$(grep -c \"$(printf '\\r')\" a.txt)",
		"echo script=$(./scripts/build.sh)",
		"echo status=$(git status --short | wc -l)",
		"echo plain=$(env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE git status --short | wc -l)",
		"cat .git/HEAD .git/commondir",
		"echo made > made.txt",
		"echo changed >> a.txt",
		"rm pkg1/f5.go",
		"printf '#!/bin/sh\\necho tool\\n' > tool.sh && chmod +x tool.sh",
		"ln -s a.txt link",
		"mkdir -p node_modules/m && echo 1 > node_modules/m/index.js",
		"echo wrote",
	}, nl)
	out, err := s.Verify(ctx, issue, wt, script)
	t.Logf("in the container:%s%s", nl, out)
	if err != nil {
		t.Fatalf("the verify container: %v", err)
	}
	for _, want := range []string{"cr=0", "script=built", "status=0", "plain=0", "ref: refs/heads/feat/", "/awkit/git", "wrote"} {
		if !strings.Contains(out, want) {
			t.Errorf("the container did not say %q", want)
		}
	}
	if got := read(t, wt, "made.txt"); got != "made"+crlf {
		t.Errorf("a file the container made: %q", got)
	}
	if got := read(t, wt, "a.txt"); got != "a"+crlf+"changed"+crlf {
		t.Errorf("a file the container changed: %q", got)
	}
	if exists(wt, "pkg1/f5.go") || exists(wt, "node_modules") {
		t.Errorf("a file the container removed is here (%v), or what git ignores is (%v)", exists(wt, "pkg1/f5.go"), exists(wt, "node_modules"))
	}
	status := git(t, wt, "status", "--porcelain")
	t.Logf("git status here:%s%s", nl, status)
	for _, want := range []string{" M a.txt", " D pkg1/f5.go", "?? made.txt", "?? tool.sh", "?? link"} {
		if !strings.Contains(status, want) {
			t.Errorf("git status lacks %q", want)
		}
	}
	if n := len(strings.Split(strings.TrimSpace(status), nl)); n != 5 {
		t.Errorf("git status has %d lines, want the 5 the container changed", n)
	}
	// Staged as the engine does, the modes are the volume's.
	git(t, wt, "add", "-A")
	if err := s.Staged(ctx, issue, wt); err != nil {
		t.Fatal(err)
	}
	staged := entries(git(t, wt, "ls-files", "--stage", "-z"))
	if staged["tool.sh"].mode != modeExec || staged["link"].mode != modeLink || staged["scripts/build.sh"].mode != modeExec || staged["made.txt"].mode != modeFile {
		t.Errorf("staged: tool.sh %s, link %s, scripts/build.sh %s, made.txt %s", staged["tool.sh"].mode, staged["link"].mode, staged["scripts/build.sh"].mode, staged["made.txt"].mode)
	}

	// The lane's next container.
	// The lane's next container: what git ignores is there, the modes are,
	// and its git says what this computer's does of the change (staged
	// here: three files added, one changed, one removed).
	out, err = s.Verify(ctx, issue, wt, "cat node_modules/m/index.js && test -x tool.sh && echo executable && test -L link && echo linked && cat link | head -1 && git status --short")
	t.Logf("the lane's next container:%s%s", nl, out)
	if err != nil || !strings.Contains(out, "1"+nl+"executable"+nl+"linked"+nl+"a") {
		t.Fatalf("the lane's next container: %v%s%s", err, nl, out)
	}
	for _, want := range []string{"M  a.txt", "A  link", "A  made.txt", "D  pkg1/f5.go", "A  tool.sh"} {
		if !strings.Contains(out, want) {
			t.Errorf("git in the container does not say %q", want)
		}
	}
	if strings.Contains(out, "docs/") || strings.Contains(out, "??") {
		t.Errorf("git in the container says more than was changed")
	}

	// What the worktree does not take: a git repository of the container's
	// own, and on Windows a name it has no file by.
	refuse := "env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE git init -q inner && cd inner && echo x > x.txt && env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE git add x.txt && env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE git -c user.name=a -c user.email=a@example.invalid commit -q -m x && cd .. && echo kept > kept.txt"
	if runtime.GOOS == "windows" {
		refuse += " && echo x > aux.txt && echo x > 'what?.txt'"
	}
	out, err = s.Verify(ctx, issue, wt, refuse)
	t.Logf("a change the worktree does not take: %v%s%s", err, nl, out)
	var refused *takeError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "`inner` is a git repository of its own") {
		t.Fatalf("a git repository of the container's own: %v", err)
	}
	if runtime.GOOS == "windows" && (!strings.Contains(err.Error(), "`aux.txt` cannot be a file on Windows") || !strings.Contains(err.Error(), "`what?.txt` cannot be a file on Windows")) {
		t.Errorf("the names Windows has no file by: %v", err)
	}
	if exists(wt, "kept.txt") || exists(wt, "inner") {
		t.Error("a change that was refused left files in the worktree")
	}
	out, err = s.Verify(ctx, issue, wt, "ls -a")
	if err != nil || strings.Contains(out, "inner") || strings.Contains(out, "aux.txt") || strings.Contains(out, "kept.txt") || !strings.Contains(out, "node_modules") {
		t.Fatalf("the volume after a refused change: %v%s%s", err, nl, out)
	}

	// The lane ends: its volumes and what this computer kept of them go.
	if err := s.DropCache(ctx, issue); err != nil {
		t.Fatal(err)
	}
	left, err := s.docker.Output(ctx, "volume", "ls", "--filter", "label="+container.LabelProject+"="+s.project, "--format", "{{.Name}}")
	if err != nil || strings.TrimSpace(left) != "" {
		t.Errorf("volumes left after the lane ended: %q, %v", left, err)
	}
	if _, err := os.Stat(syncDir(root, issue)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lane's sync is still kept: %v", err)
	}
}
