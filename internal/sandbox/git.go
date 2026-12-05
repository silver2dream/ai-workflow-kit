package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/confined"
)

// A worktree's .git is a file in it that names its git folder, and the
// worktree is mounted writable: an agent that changes the file has the git
// of this computer use a git folder of its own making, whose settings name
// commands to run, and has the next container given whatever folder the
// file leads to (design.md §5.8, 3.3e). So the file is checked against the
// project's repository before it is believed, covered in the container by
// a file that cannot be changed, and checked again when the container ends.
// A submodule's .git is such a file too.

// pointerRule names the check in the verdicts it records.
const pointerRule = "worktree/1#git-pointer"

// gitView is how git in a container sees a worktree, and what keeps the
// worktree's git pointers as they are.
type gitView struct {
	mounts []agent.Mount
	env    []string
	// common is the repository's git folder on this computer; gitDir the
	// worktree's git folder as the container has it.
	common, gitDir string
	// volume says the container has the worktree in a volume that awkit
	// keeps in step with it (work.go), not the folder of this computer.
	volume bool
	// dir is the worktree; pointers are its .git files as they were found,
	// by their path from it; absent are the submodules that had none.
	dir      string
	pointers map[string][]byte
	absent   []string
}

// repoGit is the git folder of the project's repository: asked of git in
// the project's folder, never of a worktree an agent wrote.
func (s *Sandbox) repoGit(ctx context.Context) (string, error) {
	out, err := s.git(ctx, s.root, "rev-parse", "--git-common-dir")
	path := strings.TrimSpace(out)
	if err != nil || path == "" {
		return "", fmt.Errorf("the project's folder (%s) is no git repository, so a worktree's git folder cannot be checked against it", s.root)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.root, path)
	}
	return filepath.Clean(path), nil
}

// gitOf is how git in the container sees the worktree dir: the repository's
// git folder mounted read only (the agent changes neither its settings nor
// its hooks, and commits nothing: the engine does), the worktree's own git
// folder in it, and the line-ending settings of the repository, without
// which a Windows checkout's every line reads as changed. The worktree's
// .git, and that of each submodule in it, is covered by a read-only file of
// shields, a folder of the caller's. A folder with no .git has no view.
//
// Where the sandbox keeps worktrees in volumes (s.volume), a lane's worktree
// with no submodule is seen in one: the folder of this computer is not
// mounted, so its .git needs no shield (nothing a container writes reaches
// it), the volume's files have the line endings of the repository, not of
// this computer, and git there has an index of the volume's own. A worktree
// with submodules stays the folder: its submodules' files are in no tree of
// the repository's.
func (s *Sandbox) gitOf(ctx context.Context, dir string, shields func() (string, error)) (*gitView, error) {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Lstat(dotGit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	common, err := s.repoGit(ctx)
	if err != nil {
		return nil, err
	}
	v := &gitView{dir: dir, common: common, pointers: map[string][]byte{}}
	gitDir, modules := containerGit, "modules"
	switch {
	case info.IsDir():
		// The project's own checkout: its .git is the repository's.
		if !sameFile(dotGit, common) {
			return nil, fmt.Errorf("%s is a git repository of its own, not the project's (%s)", dir, common)
		}
	case info.Mode().IsRegular():
		data, name, err := worktreePointer(dir, common)
		if err != nil {
			return nil, err
		}
		v.pointers[".git"] = data
		gitDir = containerGit + "/worktrees/" + name
		modules = "worktrees/" + name + "/modules"
	default:
		return nil, fmt.Errorf("the worktree's .git (%s) is neither a file nor a folder: a link is not followed", dotGit)
	}
	v.gitDir = gitDir

	// The submodules the repository has in this worktree, by its index:
	// nothing an agent wrote says which they are.
	listed, err := s.git(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, fmt.Errorf("the worktree's files could not be listed: %w", err)
	}
	subs := gitlinks(listed)
	v.volume = s.volume && info.Mode().IsRegular() && len(subs) == 0
	switch {
	case info.IsDir():
		v.mounts = append(v.mounts, agent.Mount{Source: common, Target: agent.ContainerWork + "/.git", ReadOnly: true})
	case !v.volume:
		shield, err := shieldOf(shields, len(v.pointers), gitDir)
		if err != nil {
			return nil, err
		}
		v.mounts = append(v.mounts, agent.Mount{Source: shield, Target: agent.ContainerWork + "/.git", ReadOnly: true})
	}
	v.mounts = append(v.mounts, agent.Mount{Source: common, Target: containerGit, ReadOnly: true})

	for _, sub := range subs {
		at := sub + "/.git"
		data, rel, err := modulePointer(dir, sub, common, modules)
		if err != nil {
			return nil, err
		}
		if data == nil {
			v.absent = append(v.absent, at)
			continue
		}
		v.pointers[at] = data
		shield, err := shieldOf(shields, len(v.pointers), containerGit+"/"+rel)
		if err != nil {
			return nil, err
		}
		v.mounts = append(v.mounts, agent.Mount{Source: shield, Target: agent.ContainerWork + "/" + at, ReadOnly: true})
	}

	settings := []string{"safe.directory=*"}
	if v.volume {
		// The volume is a file system of Linux, whatever this computer's
		// is: its files end their lines as the repository has them, and
		// say themselves whether they are executable or links.
		settings = append(settings, "core.autocrlf=false", "core.eol=lf", "core.fileMode=true", "core.symlinks=true", "core.ignoreCase=false")
	} else {
		for _, key := range []string{"core.autocrlf", "core.eol"} {
			if val, err := s.git(ctx, dir, "config", "--get", key); err == nil && strings.TrimSpace(val) != "" {
				settings = append(settings, key+"="+strings.TrimSpace(val))
			}
		}
	}
	v.env = []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + agent.ContainerWork, "GIT_OPTIONAL_LOCKS=0", fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(settings))}
	if v.volume {
		// The index of the volume's own (work.go): this computer's says
		// the sizes of this computer's files.
		v.env = append(v.env, "GIT_INDEX_FILE="+volumeIndex)
	}
	for i, kv := range settings {
		k, val, _ := strings.Cut(kv, "=")
		v.env = append(v.env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, k), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, val))
	}
	return v, nil
}

// worktreePointer reads the .git of the worktree dir and says the name the
// repository whose git folder is common has it by. The file is one git
// wrote for a worktree of that repository, or an error: it names a folder
// in common's worktrees, and that folder's record names this worktree back.
func worktreePointer(dir, common string) (data []byte, name string, err error) {
	dotGit := filepath.Join(dir, ".git")
	if data, err = confined.ReadFile(dir, ".git"); err != nil {
		return nil, "", fmt.Errorf("the worktree's .git: %w", err)
	}
	own, err := gitdirOf(data, dir)
	if err != nil {
		return nil, "", fmt.Errorf("the worktree's .git (%s): %w", dotGit, err)
	}
	name = filepath.Base(own)
	registered := filepath.Join(common, "worktrees", name)
	if !sameFile(own, registered) {
		return nil, "", fmt.Errorf("the worktree's .git (%s) names %s, which is no worktree of the project's repository (%s): it is not followed", dotGit, own, common)
	}
	back, err := os.ReadFile(filepath.Join(registered, "gitdir"))
	if err != nil {
		return nil, "", fmt.Errorf("the repository's record of the worktree %s cannot be read: %w", name, err)
	}
	recorded := strings.TrimSpace(string(back))
	if !filepath.IsAbs(recorded) {
		recorded = filepath.Join(registered, recorded)
	}
	if !sameFile(recorded, dotGit) {
		return nil, "", fmt.Errorf("the worktree's .git (%s) names the repository's worktree %s, which is another folder's (%s): it is not followed", dotGit, name, filepath.Dir(recorded))
	}
	return data, name, nil
}

// modulePointer reads the .git of the submodule at sub of the worktree dir,
// and says where in the repository's git folder (common) its git folder is.
// A submodule that is not checked out has none: no data, and no error. The
// file names a folder under modules, the worktree's part of common that
// holds its submodules' git folders, or it is an error.
func modulePointer(dir, sub, common, modules string) (data []byte, rel string, err error) {
	at := filepath.Join(filepath.FromSlash(sub), ".git")
	path := filepath.Join(dir, at)
	info, err := confined.Lstat(dir, at)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "", nil
	case err != nil:
		return nil, "", fmt.Errorf("the submodule %s: %w", sub, err)
	case info.IsDir():
		return nil, "", fmt.Errorf("the submodule %s keeps its git folder in the worktree (%s), where an agent can change it: `git submodule absorbgitdirs` in the project moves it into the repository's", sub, path)
	case !info.Mode().IsRegular():
		return nil, "", fmt.Errorf("the submodule's .git (%s) is neither a file nor a folder: a link is not followed", path)
	}
	if data, err = confined.ReadFile(dir, at); err != nil {
		return nil, "", fmt.Errorf("the submodule %s: %w", sub, err)
	}
	own, err := gitdirOf(data, filepath.Dir(path))
	if err != nil {
		return nil, "", fmt.Errorf("the submodule's .git (%s): %w", path, err)
	}
	inside, err := relIn(filepath.Join(common, filepath.FromSlash(modules)), own)
	if err != nil {
		return nil, "", fmt.Errorf("the submodule's .git (%s) names %s, which is not where the project's repository keeps this worktree's submodules (%s): it is not followed", path, own, filepath.Join(common, filepath.FromSlash(modules)))
	}
	return data, modules + "/" + inside, nil
}

// gitdirOf is the folder a .git file names, a path of its own or one from
// the folder the file is in.
func gitdirOf(data []byte, from string) (string, error) {
	text := strings.TrimSpace(string(data))
	own, ok := strings.CutPrefix(text, "gitdir:")
	if own = strings.TrimSpace(own); !ok || own == "" || strings.ContainsAny(own, "\r\n") {
		return "", errors.New("it is not a file of git's that names a git folder")
	}
	own = filepath.FromSlash(own)
	if !filepath.IsAbs(own) {
		own = filepath.Join(from, own)
	}
	return filepath.Clean(own), nil
}

// sameFile says whether two paths are one file or folder of this computer,
// however each is spelled. A link at the end of either is not followed.
func sameFile(a, b string) bool {
	ia, err := os.Lstat(a)
	if err != nil {
		return false
	}
	ib, err := os.Lstat(b)
	return err == nil && os.SameFile(ia, ib)
}

// relIn is path as a path from the folder base, with slashes, when it is a
// folder under it: by where both are once every link is followed.
func relIn(base, path string) (string, error) {
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realBase, realPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s is not under %s", path, base)
	}
	if info, err := os.Stat(realPath); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s is no folder", path)
	}
	return filepath.ToSlash(rel), nil
}

// gitlinks are the paths of the submodules in what `git ls-files --stage
// -z` printed: the entries of mode 160000.
func gitlinks(listed string) []string {
	var subs []string
	for _, entry := range strings.Split(listed, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(meta, "160000 ") && path != "" {
			subs = append(subs, path)
		}
	}
	return subs
}

// shieldOf writes the file that covers a .git in the container: one git
// there reads as the pointer to gitDir, and nothing there can change.
func shieldOf(shields func() (string, error), n int, gitDir string) (string, error) {
	dir, err := shields()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, strconv.Itoa(n))
	if err := os.WriteFile(path, []byte("gitdir: "+gitDir+"\n"), 0o444); err != nil {
		return "", err
	}
	return path, nil
}

// check says what of the worktree's git pointers is not as it was found,
// and puts it back: a .git that was changed is written again, and one that
// was not there is removed. Nil is a view of no git, and has nothing to
// check.
func (v *gitView) check() error {
	if v == nil {
		return nil
	}
	var changed []string
	for at, was := range v.pointers {
		at = filepath.FromSlash(at)
		if file, err := confined.Regular(v.dir, at); err == nil && file {
			if now, err := confined.ReadFile(v.dir, at); err == nil && bytes.Equal(now, was) {
				continue
			}
		}
		changed = append(changed, at)
		if err := confined.RemoveAll(v.dir, at); err != nil {
			return fmt.Errorf("%s was changed, and could not be put back: %w", filepath.Join(v.dir, at), err)
		}
		if err := confined.WriteFile(v.dir, at, was, 0o644); err != nil {
			return fmt.Errorf("%s was changed, and could not be put back: %w", filepath.Join(v.dir, at), err)
		}
	}
	for _, at := range v.absent {
		at = filepath.FromSlash(at)
		if _, err := confined.Lstat(v.dir, at); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		changed = append(changed, at)
		if err := confined.RemoveAll(v.dir, at); err != nil {
			return fmt.Errorf("%s was made, and could not be removed: %w", filepath.Join(v.dir, at), err)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return fmt.Errorf("what ran in the container changed where git looks for the worktree's repository (%s): it was put back as it was, and nothing of this run is kept", strings.Join(changed, ", "))
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	err := cmd.Run()
	return out.String(), err
}
