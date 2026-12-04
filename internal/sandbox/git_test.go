package sandbox

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
)

// gitSandbox is a sandbox that only looks at git: of the project at root.
func gitSandbox(root string) *Sandbox {
	return &Sandbox{root: root, git: runGit, log: func(string, ...any) {}}
}

// shieldsOf is a folder of the test's for a view's shields.
func shieldsOf(t *testing.T) func() (string, error) {
	dir := t.TempDir()
	return func() (string, error) { return dir, nil }
}

func mountAt(v *gitView, target string) *agent.Mount {
	for i := range v.mounts {
		if v.mounts[i].Target == target {
			return &v.mounts[i]
		}
	}
	return nil
}

// A folder that is no checkout of git has no view of it; the project's own
// checkout has its .git read only at both places git may look for it.
func TestGitOf_TheProjectsCheckout(t *testing.T) {
	root, _ := project(t)
	s := gitSandbox(root)
	if v, err := s.gitOf(t.Context(), t.TempDir(), shieldsOf(t)); err != nil || v != nil {
		t.Fatalf("no git: %+v %v", v, err)
	}
	repo, _ := worktree(t, root)
	v, err := s.gitOf(t.Context(), repo, shieldsOf(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{containerGit, "/work/.git"} {
		m := mountAt(v, target)
		if m == nil || !m.ReadOnly || !sameDir(t, m.Source, filepath.Join(repo, ".git")) {
			t.Fatalf("the repository's .git at %s: %+v", target, v.mounts)
		}
	}
	if len(v.mounts) != 2 || len(v.pointers) != 0 || !slices.Contains(v.env, "GIT_DIR=/awkit/git") || !slices.Contains(v.env, "GIT_CONFIG_COUNT=2") {
		t.Fatalf("the view of the project's checkout: %+v", v)
	}
	if err := v.check(); err != nil {
		t.Fatal(err)
	}

	// A repository of its own is not the project's, whatever it holds.
	other := t.TempDir()
	git(t, other, "init", "-q")
	if _, err := s.gitOf(t.Context(), other, shieldsOf(t)); err == nil || !strings.Contains(err.Error(), "is a git repository of its own, not the project's") {
		t.Fatalf("another repository: %v", err)
	}
	// Without the project's repository there is nothing to check against.
	if _, err := gitSandbox(t.TempDir()).gitOf(t.Context(), repo, shieldsOf(t)); err == nil || !strings.Contains(err.Error(), "is no git repository") {
		t.Fatalf("a project that is no repository: %v", err)
	}
}

// A worktree's view: the project's repository read only, the worktree's
// own git folder in it, and its .git covered by a file nothing in the
// container can change, which git there reads as the pointer.
func TestGitOf_AWorktree(t *testing.T) {
	root, _ := project(t)
	repo, wt := worktree(t, root)
	was, _ := os.ReadFile(filepath.Join(wt, ".git"))
	v, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t))
	if err != nil {
		t.Fatal(err)
	}
	common := mountAt(v, containerGit)
	if common == nil || !common.ReadOnly || !sameDir(t, common.Source, filepath.Join(repo, ".git")) {
		t.Fatalf("the repository's .git: %+v", v.mounts)
	}
	shield := mountAt(v, "/work/.git")
	if shield == nil || !shield.ReadOnly || shield.Volume {
		t.Fatalf("the worktree's .git is not covered: %+v", v.mounts)
	}
	if data, err := os.ReadFile(shield.Source); err != nil || string(data) != "gitdir: /awkit/git/worktrees/wt\n" {
		t.Fatalf("the shield reads %q, %v", data, err)
	}
	if strings.HasPrefix(shield.Source, wt) {
		t.Fatal("the shield is in the worktree, where the agent writes")
	}
	if len(v.mounts) != 2 || !bytes.Equal(v.pointers[".git"], was) || len(v.absent) != 0 {
		t.Fatalf("the view: %+v", v)
	}
	for _, want := range []string{"GIT_DIR=/awkit/git/worktrees/wt", "GIT_WORK_TREE=/work", "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_1=core.autocrlf", "GIT_CONFIG_VALUE_1=true"} {
		if !slices.Contains(v.env, want) {
			t.Errorf("the view's environment lacks %s: %v", want, v.env)
		}
	}
	if err := v.check(); err != nil {
		t.Fatal(err)
	}
}

// What an agent can make of its worktree's .git is not believed: the file
// names a worktree the project's repository has, which names this folder
// back, or no container is made of it.
func TestGitOf_AChangedPointer(t *testing.T) {
	root, _ := project(t)
	repo, wt := worktree(t, root)
	_, second := worktree(t, root)
	dotGit := filepath.Join(wt, ".git")
	was, _ := os.ReadFile(dotGit)
	secondPointer, _ := os.ReadFile(filepath.Join(second, ".git"))

	// A git folder of the agent's making, in the worktree: with the
	// settings it likes, and all a real one has.
	evil := filepath.Join(wt, "evil", "worktrees", "wt")
	os.MkdirAll(evil, 0o755)
	os.WriteFile(filepath.Join(evil, "gitdir"), []byte(dotGit+"\n"), 0o644)
	os.WriteFile(filepath.Join(evil, "commondir"), []byte("../..\n"), 0o644)
	os.WriteFile(filepath.Join(evil, "HEAD"), []byte("ref: refs/heads/x\n"), 0o644)
	// A folder of this computer the agent would like mounted.
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "worktrees", "wt"), 0o755)
	os.WriteFile(filepath.Join(home, "worktrees", "wt", "gitdir"), []byte(dotGit+"\n"), 0o644)
	os.WriteFile(filepath.Join(home, "worktrees", "wt", "commondir"), []byte("../..\n"), 0o644)

	for name, tc := range map[string]struct{ pointer, want string }{
		"a git folder in the worktree":     {"gitdir: " + evil + "\n", "is no worktree of the project's repository"},
		"the same, by a path from it":      {"gitdir: evil/worktrees/wt\n", "is no worktree of the project's repository"},
		"a folder of this computer":        {"gitdir: " + filepath.Join(home, "worktrees", "wt") + "\n", "is no worktree of the project's repository"},
		"the repository's own git folder":  {"gitdir: " + filepath.Join(repo, ".git") + "\n", "is no worktree of the project's repository"},
		"another worktree's":               {string(secondPointer), "which is another folder's"},
		"a worktree the repository has no": {"gitdir: " + filepath.Join(repo, ".git", "worktrees", "none") + "\n", "is no worktree of the project's repository"},
		"no pointer of git's":              {"hello\n", "is not a file of git's"},
		"an empty pointer":                 {"gitdir:\n", "is not a file of git's"},
		"two lines":                        {"gitdir: " + evil + "\ngitdir: x\n", "is not a file of git's"},
	} {
		os.WriteFile(dotGit, []byte(tc.pointer), 0o644)
		v, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t))
		if err == nil || v != nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %+v, %v, want %q", name, v, err, tc.want)
		}
	}

	// The pointer git wrote, spelled another way, is the same pointer.
	if strings.HasPrefix(string(was), "gitdir: ") && len(was) > 10 && was[9] == ':' {
		spelled := "gitdir: " + strings.ToLower(string(was[8:9])) + string(was[9:])
		if spelled == string(was) {
			spelled = "gitdir: " + strings.ToUpper(string(was[8:9])) + string(was[9:])
		}
		os.WriteFile(dotGit, []byte(spelled), 0o644)
		if _, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t)); err != nil {
			t.Errorf("the drive in the other case: %v", err)
		}
	}

	// A link where the file was is not followed, wherever it leads.
	os.Remove(dotGit)
	if err := os.Symlink(filepath.Join(second, ".git"), dotGit); err == nil {
		if _, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t)); err == nil || !strings.Contains(err.Error(), "a link is not followed") {
			t.Errorf("a link: %v", err)
		}
		os.Remove(dotGit)
	}
	// A folder where the file was is a repository of its own.
	os.MkdirAll(filepath.Join(dotGit, "objects"), 0o755)
	if _, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t)); err == nil || !strings.Contains(err.Error(), "is a git repository of its own") {
		t.Errorf("a folder: %v", err)
	}
}

// submodule gives the project's repository a submodule at sub, checked out
// in the worktree or not.
func submodule(t *testing.T, root string, checkedOut bool) (repo, wt string) {
	t.Helper()
	lib := t.TempDir()
	git(t, lib, "init", "-q", "-b", "main")
	git(t, lib, "config", "user.email", "t@example.invalid")
	git(t, lib, "config", "user.name", "t")
	os.WriteFile(filepath.Join(lib, "lib.txt"), []byte("lib\n"), 0o644)
	git(t, lib, "add", "lib.txt")
	git(t, lib, "commit", "-q", "-m", "lib")
	repo, first := worktree(t, root)
	git(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "sub")
	git(t, repo, "commit", "-q", "-m", "a submodule")
	git(t, repo, "worktree", "remove", "--force", first)
	_, wt = worktree(t, root)
	if checkedOut {
		git(t, wt, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	}
	return repo, wt
}

// A submodule's .git is a pointer an agent can change too: it is covered,
// and it names the worktree's own part of the project's repository, or no
// container is made.
func TestGitOf_ASubmodule(t *testing.T) {
	root, _ := project(t)
	repo, wt := submodule(t, root, true)
	name := filepath.Base(strings.TrimSpace(strings.TrimPrefix(string(mustRead(t, filepath.Join(wt, ".git"))), "gitdir:")))
	pointer := filepath.Join(wt, "sub", ".git")
	was := mustRead(t, pointer)
	s := gitSandbox(root)
	v, err := s.gitOf(t.Context(), wt, shieldsOf(t))
	if err != nil {
		t.Fatal(err)
	}
	shield := mountAt(v, "/work/sub/.git")
	if shield == nil || !shield.ReadOnly {
		t.Fatalf("the submodule's .git is not covered: %+v", v.mounts)
	}
	if data := mustRead(t, shield.Source); string(data) != "gitdir: /awkit/git/worktrees/"+name+"/modules/sub\n" {
		t.Fatalf("the submodule's shield reads %q", data)
	}
	if root := mountAt(v, "/work/.git"); root == nil || root.Source == shield.Source {
		t.Fatalf("the worktree's shield and the submodule's: %+v", v.mounts)
	}
	if len(v.mounts) != 3 || !bytes.Equal(v.pointers["sub/.git"], was) || len(v.pointers) != 2 {
		t.Fatalf("the view: %+v", v)
	}

	evil := filepath.Join(wt, "evil")
	os.MkdirAll(filepath.Join(evil, "objects"), 0o755)
	for name, tc := range map[string]struct{ pointer, want string }{
		"a git folder in the worktree":       {"gitdir: ../evil\n", "is not where the project's repository keeps this worktree's submodules"},
		"the repository's own git folder":    {"gitdir: " + filepath.Join(repo, ".git") + "\n", "is not where the project's repository keeps this worktree's submodules"},
		"the folder of all its submodules":   {"gitdir: " + filepath.Join(repo, ".git", "worktrees", name, "modules") + "\n", "is not where the project's repository keeps this worktree's submodules"},
		"the main checkout's submodule":      {"gitdir: " + filepath.Join(repo, ".git", "modules", "sub") + "\n", "is not where the project's repository keeps this worktree's submodules"},
		"a folder that is not there":         {"gitdir: " + filepath.Join(repo, ".git", "worktrees", name, "modules", "none") + "\n", "is not where the project's repository keeps this worktree's submodules"},
		"no pointer of git's, in the module": {"x\n", "is not a file of git's"},
	} {
		os.WriteFile(pointer, []byte(tc.pointer), 0o644)
		v, err := s.gitOf(t.Context(), wt, shieldsOf(t))
		if err == nil || v != nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %+v, %v, want %q", name, v, err, tc.want)
		}
	}
	// A git folder where the pointer was is one an agent can write.
	os.Remove(pointer)
	os.MkdirAll(filepath.Join(pointer, "objects"), 0o755)
	if _, err := s.gitOf(t.Context(), wt, shieldsOf(t)); err == nil || !strings.Contains(err.Error(), "git submodule absorbgitdirs") {
		t.Errorf("a submodule with a git folder of its own: %v", err)
	}
}

// A submodule that is not checked out has no .git to cover; one that
// appears while a container runs is the agent's, and is removed.
func TestGitView_Check(t *testing.T) {
	root, _ := project(t)
	_, wt := submodule(t, root, false)
	dotGit := filepath.Join(wt, ".git")
	was := mustRead(t, dotGit)
	view := func() *gitView {
		t.Helper()
		v, err := gitSandbox(root).gitOf(t.Context(), wt, shieldsOf(t))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := view()
	if !slices.Equal(v.absent, []string{"sub/.git"}) || mountAt(v, "/work/sub/.git") != nil {
		t.Fatalf("a submodule that is not checked out: %+v", v)
	}
	if err := v.check(); err != nil {
		t.Fatal(err)
	}
	var none *gitView
	if err := none.check(); err != nil {
		t.Fatalf("a folder with no git: %v", err)
	}

	for name, change := range map[string]func(){
		"written":           func() { os.WriteFile(dotGit, []byte("gitdir: "+filepath.Join(wt, "evil")+"\n"), 0o644) },
		"removed":           func() { os.Remove(dotGit) },
		"a folder":          func() { os.Remove(dotGit); os.MkdirAll(filepath.Join(dotGit, "hooks"), 0o755) },
		"the same, shorter": func() { os.WriteFile(dotGit, was[:len(was)-1], 0o644) },
	} {
		v := view()
		change()
		err := v.check()
		if err == nil || !strings.Contains(err.Error(), "changed where git looks for the worktree's repository (.git)") || !strings.Contains(err.Error(), "nothing of this run is kept") {
			t.Errorf("%s: %v", name, err)
		}
		if now, err := os.ReadFile(dotGit); err != nil || !bytes.Equal(now, was) {
			t.Fatalf("%s: the pointer was not put back: %q, %v", name, now, err)
		}
		if err := v.check(); err != nil {
			t.Errorf("%s: put back, and still wrong: %v", name, err)
		}
	}

	// A .git made in a submodule that had none.
	for name, change := range map[string]func(){
		"a pointer": func() { os.WriteFile(filepath.Join(wt, "sub", ".git"), []byte("gitdir: ../evil\n"), 0o644) },
		"a folder":  func() { os.MkdirAll(filepath.Join(wt, "sub", ".git", "hooks"), 0o755) },
	} {
		v := view()
		change()
		err := v.check()
		if err == nil || !strings.Contains(err.Error(), filepath.Join("sub", ".git")) {
			t.Errorf("a submodule's .git, %s: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(wt, "sub", ".git")); !os.IsNotExist(err) {
			t.Fatalf("a submodule's .git, %s: it was not removed: %v", name, err)
		}
	}
}

// What runs in a container changes the worktree's .git (it cannot, through
// the shield; a docker that mounted none is what this is for): the run is
// not kept, the file is put back, and the engine's record says so.
func TestRunner_AChangedPointer(t *testing.T) {
	root, cfg := project(t)
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: &fakeDocker{built: true}, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	dotGit := filepath.Join(wt, ".git")
	was := mustRead(t, dotGit)
	inner := &captured{during: func(env agent.Envelope) {
		os.WriteFile(dotGit, []byte("gitdir: "+filepath.Join(wt, "evil")+"\n"), 0o644)
	}}
	res := (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Implementer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "changed where git looks for the worktree's repository") {
		t.Fatalf("the run: %+v", res)
	}
	if now := mustRead(t, dotGit); !bytes.Equal(now, was) {
		t.Fatalf("the pointer was not put back: %q", now)
	}
	c := inner.envs[0].Container
	shield := slices.IndexFunc(c.Mounts, func(m agent.Mount) bool { return m.Target == "/work/.git" })
	if shield < 0 || !c.Mounts[shield].ReadOnly {
		t.Fatalf("the container was given no shield: %+v", c.Mounts)
	}
	if _, err := os.Stat(c.Mounts[shield].Source); !os.IsNotExist(err) {
		t.Fatalf("the shield was left behind: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", "guard.jsonl"))
	if err != nil || !strings.Contains(string(data), pointerRule) || !strings.Contains(string(data), `"issue_id":7`) {
		t.Fatalf("the change was not recorded: %s %v", data, err)
	}

	// A worktree whose .git is not git's is given no container at all.
	os.WriteFile(dotGit, []byte("gitdir: "+filepath.Join(wt, "evil")+"\n"), 0o644)
	inner.envs = nil
	res = (&Runner{Inner: inner, Sandbox: s}).Run(t.Context(), agent.Envelope{Profile: agent.Defaults(agent.Implementer, agent.Profile{}), Dir: wt, Issue: 7, StateRoot: root})
	if res.Status != agent.StatusFailed || !strings.Contains(res.Error, "is no worktree of the project's repository") || len(inner.envs) != 0 {
		t.Fatalf("a worktree with a pointer of the agent's: %+v, %d runs", res, len(inner.envs))
	}
}

// A project's command that changes the worktree's .git did not pass,
// whatever it printed.
func TestVerify_AChangedPointer(t *testing.T) {
	root, cfg := project(t)
	d := &fakeDocker{built: true}
	s, err := New(t.Context(), Options{Root: root, Cfg: cfg, Docker: d, Logins: logins(t, true)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, wt := worktree(t, root)
	dotGit := filepath.Join(wt, ".git")
	was := mustRead(t, dotGit)
	d.run = func(_ context.Context, out io.Writer, args []string) error {
		if args[0] == "start" {
			os.Remove(dotGit)
			io.WriteString(out, "ok\n")
		}
		return nil
	}
	out, err := s.Verify(t.Context(), 7, wt, "go test ./...")
	if err == nil || !strings.Contains(err.Error(), "changed where git looks for the worktree's repository") || out != "ok\n" {
		t.Fatalf("verify: %q, %v", out, err)
	}
	if now := mustRead(t, dotGit); !bytes.Equal(now, was) {
		t.Fatalf("the pointer was not put back: %q", now)
	}
	var made []string
	for _, c := range d.calls {
		if c[0] == "create" && slices.Contains(c, "sh") {
			made = c
		}
	}
	if joined := strings.Join(made, " "); !strings.Contains(joined, "target=/work/.git,readonly") {
		t.Fatalf("the verify container was given no shield: %s", joined)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
