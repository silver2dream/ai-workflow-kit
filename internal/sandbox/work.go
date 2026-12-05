package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/gitlock"
	"github.com/silver2dream/ai-workflow-kit/internal/hostgit"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A lane's worktree in a volume (design.md §5.8, "設計（3.5）").
//
// A folder of Windows bound into a Linux container is 10 to 700 times
// slower than a volume of docker's (measured, 2026-12-05), and what the
// container reads in it has the line endings of Windows. So on Windows a
// lane's containers have a volume at /work, and awkit keeps it in step with
// the worktree of this computer, which stays where the git of this computer
// commits and pushes, and where the engine's checks read:
//
//   - put, before a container runs: the git of this computer says what the
//     worktree holds as a tree (with an index and objects of the lane's own,
//     not the repository's), and the objects the volume lacks go to a
//     container of awkit's as a pack on its standard input; it brings the
//     volume to the tree.
//   - take, after a container that may write: a container of awkit's says
//     what the volume holds as a tree, and the new objects come back as a
//     pack; the git of this computer checks the pack and brings the worktree
//     from the tree it put to the tree it took.
//
// What the project's .gitignore ignores (packages installed, build output)
// is in no tree: it stays in the volume, for the lane's next container.
//
// Git in the lane's containers reads the repository as it does with the
// folder bound in (its git folder read only, GIT_DIR), but with an index of
// the volume's own (/work/.git/index), which each put makes of what this
// computer's index holds: this computer's index says the sizes of this
// computer's files, whose lines may end otherwise, and git takes a file of
// another size for a changed one without reading it.
//
// The containers of the sync run commands awkit wrote, on no network, with
// no folder of this computer. Their git folder is a volume of its own that
// no agent's container mounts, and this computer takes from them nothing
// but git objects, which its git checks before it uses them.

// MountEnv says where a lane's containers have its worktree, over what
// awkit chooses by the system it runs on: "volume" (kept in step by awkit;
// chosen on Windows) or "bind" (the folder of this computer; chosen
// elsewhere).
const MountEnv = "AWKIT_WORKTREE_MOUNT"

const (
	mountVolume = "volume"
	mountBind   = "bind"

	// syncAt is where the sync's containers have the volume of their git
	// folder: the image's cache folder, which is the agent user's, so that
	// docker makes the new volume the agent user's too.
	syncAt    = container.Cache
	syncStore = syncAt + "/awkit-sync"
	// syncMark starts the line a sync's container says what it did by.
	syncMark = "awkit-sync"
	// volumeIndex is the index git in a lane's containers reads and
	// writes, in the volume: a .git at the top of a worktree is no file of
	// it, so no take brings it here.
	volumeIndex = container.Work + "/.git/index"
	// syncTimeout is how long a take may last once its run has ended,
	// however the run ended.
	syncTimeout = 10 * time.Minute
)

// worksInVolume says whether the lanes' containers have their worktrees in
// volumes: as asked (MountEnv), or on Windows.
func worksInVolume(goos, asked string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(asked)) {
	case "":
		return goos == "windows", nil
	case mountVolume:
		return true, nil
	case mountBind:
		return false, nil
	}
	return false, fmt.Errorf("%s is %q: it is %q or %q", MountEnv, asked, mountVolume, mountBind)
}

// What the sync's containers run (bash). Both are given the work folder and
// the git folder first. A lock on the git folder's index is one a container
// that was killed left: one sync at a time has the lane, and nothing else
// has its git folder.
const syncStart = `set -e -o pipefail
work=$1; store=$2
unset GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_CEILING_DIRECTORIES
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 LC_ALL=C
export GIT_AUTHOR_NAME=awkit GIT_AUTHOR_EMAIL=awkit@invalid GIT_COMMITTER_NAME=awkit GIT_COMMITTER_EMAIL=awkit@invalid
rm -f "$store/index.lock"
`

// putScript brings the work folder to a commit, and makes the index of the
// git that runs there. It is given: the commit; the commit the git folder is
// said to have (or none); 1 to bring the files to the commit, as `git reset
// --hard` and `git clean -ffd` do (what git ignores stays), or 0 to leave
// them; the blob that lists what the index holds (`git ls-files --stage
// -z`); what the worktree's HEAD says; where the containers have the
// repository's git folder; the repository's object format. The pack is its
// standard input. The work folder's .git is made anew each time: an index
// with the files' own sizes and times, and what git needs to read it as the
// worktree's git folder where it is told of none. The index is kept beside
// the git folder as it was made, where no agent's container reaches: while
// the listing is the same, the next one starts from it, and git reads again
// only the files whose size or times changed.
const putScript = syncStart + `commit=$3; have=$4; reset=$5; listed=$6; head=$7; common=$8; format=$9
if [ ! -f "$store/HEAD" ]; then
  git init -q --bare --object-format="$format" "$store"
  git --git-dir="$store" config core.bare false
  git --git-dir="$store" config core.autocrlf false
  git --git-dir="$store" config core.eol lf
  git --git-dir="$store" config gc.auto 0
fi
export GIT_DIR="$store" GIT_WORK_TREE="$work"
cd "$work"
if [ "$reset" = 1 ] && [ -n "$have" ] && ! git cat-file -e "$have^{commit}" 2>/dev/null; then
  echo "` + syncMark + ` missing-base"
  exit 3
fi
git unpack-objects -q
if [ "$reset" = 1 ]; then
  git read-tree --reset -u "$commit"
  git clean -ffdq
fi
rm -rf .git
mkdir .git
kept="$store/awkit-index"
if [ -f "$kept" ] && [ "$(cat "$kept.of" 2>/dev/null)" = "$listed" ]; then
  cp "$kept" .git/index
else
  git cat-file blob "$listed" | GIT_INDEX_FILE="$work/.git/index" git update-index -z --index-info
fi
GIT_INDEX_FILE="$work/.git/index" git update-index -q --refresh >/dev/null 2>&1 || true
rm -f "$kept" "$kept.of"
if [ -f .git/index ]; then
  cp .git/index "$kept"
  printf '%s\n' "$listed" > "$kept.of"
fi
printf '%s\n' "$common" > .git/commondir
if [ -n "$head" ]; then printf '%s\n' "$head" > .git/HEAD; fi
echo "` + syncMark + ` put $commit"
`

// takeScript says what the work folder holds: the commit it was put at. Its
// first line of standard output is what it found, and the pack follows.
const takeScript = syncStart + `have=$3
if [ ! -f "$store/HEAD" ]; then echo "` + syncMark + ` missing-base" >&2; exit 3; fi
export GIT_DIR="$store" GIT_WORK_TREE="$work"
cd "$work"
if ! git cat-file -e "$have^{commit}" 2>/dev/null; then echo "` + syncMark + ` missing-base" >&2; exit 3; fi
git add -A >&2
tree=$(git write-tree)
if [ "$tree" = "$(git rev-parse "$have^{tree}")" ]; then
  echo "` + syncMark + ` same $have"
  exit 0
fi
new=$(git commit-tree "$tree" -p "$have" -m take)
echo "` + syncMark + ` took $new"
printf '%s\n^%s\n' "$new" "$have" | git pack-objects --revs --stdout -q
`

// syncLane is what the runs of one lane share of its sync: one at a time
// puts or takes, and writers are the containers that may write and were not
// taken yet.
type syncLane struct {
	mu      sync.Mutex
	writers int
}

func (s *Sandbox) laneOf(issue int) *syncLane {
	s.lanesMu.Lock()
	defer s.lanesMu.Unlock()
	if s.lanes == nil {
		s.lanes = map[int]*syncLane{}
	}
	if s.lanes[issue] == nil {
		s.lanes[issue] = &syncLane{}
	}
	return s.lanes[issue]
}

// syncDir is where this computer keeps a lane's sync: its index, its
// objects, and what it knows of the volume.
func syncDir(root string, issue int) string {
	return layout.State(root, "engine", "sync", strconv.Itoa(issue))
}

// syncState is what this computer knows of a lane's volume.
type syncState struct {
	// Dir is the worktree the volume was last in step with.
	Dir string `json:"dir"`
	// Have is the commit of the tree both hold: the one last put or taken.
	Have string `json:"have,omitempty"`
	// Open says a container that may write was started on the volume, and
	// what it left was not taken: the volume may hold what the worktree
	// does not.
	Open bool `json:"open,omitempty"`
	// Listed is the blob that lists what the volume's index was made of;
	// none once a container that may write was let in, which may have
	// written the index too.
	Listed string `json:"listed,omitempty"`
	// Kept are the modes of files that the file system of this computer
	// cannot hold, as the volume has them, by path: a file a container made
	// executable, or a link it made. Each is a mode of that content only.
	Kept map[string]keptMode `json:"kept,omitempty"`
}

type keptMode struct {
	Mode string `json:"mode"`
	Blob string `json:"blob"`
}

// The modes git has of a file.
const (
	modeFile    = "100644"
	modeExec    = "100755"
	modeLink    = "120000"
	modeGitlink = "160000"
	modeNone    = "000000"
)

// work is a lane's worktree in a volume.
type work struct {
	s     *Sandbox
	issue int
	lane  *syncLane
	// dir is the worktree of this computer; state the folder of its sync;
	// common the repository's git folder; head what the worktree's HEAD
	// says (a branch, or a commit while one is rebased); format the
	// repository's object format.
	dir, state, common, head, format string
	// What the worktree's file system holds of a file, by its git's
	// settings: whether a file can be executable, whether one can be a
	// link, and whether names that differ by case only are one file.
	fileMode, symlinks, ignoreCase bool
	// The volumes, once put has made them.
	volume, store string
}

// workOf is the sync of a lane whose worktree is dir, as view found it.
func (s *Sandbox) workOf(ctx context.Context, issue int, dir string, view *gitView) (*work, error) {
	w := &work{s: s, issue: issue, lane: s.laneOf(issue), dir: dir, state: syncDir(s.root, issue), common: view.common}
	// The worktree's own git folder in the repository's, by the name the
	// container has it by.
	if data, err := os.ReadFile(filepath.Join(view.common, "worktrees", path.Base(view.gitDir), "HEAD")); err == nil {
		if line := strings.TrimSpace(string(data)); headLine.MatchString(line) {
			w.head = line
		}
	}
	// A setting git does not have is the one it takes when it is not said.
	setting := func(key string, unset bool) bool {
		out, _ := hostGit(ctx, dir, nil, nil, "config", "--type=bool", "--get", key)
		switch strings.TrimSpace(out) {
		case "true":
			return true
		case "false":
			return false
		}
		return unset
	}
	w.fileMode, w.symlinks, w.ignoreCase = setting("core.fileMode", true), setting("core.symlinks", true), setting("core.ignoreCase", false)
	format, err := hostGit(ctx, dir, nil, nil, "rev-parse", "--show-object-format")
	if err != nil {
		return nil, fmt.Errorf("the repository's object format could not be read: %w", err)
	}
	w.format = strings.TrimSpace(format)
	return w, nil
}

// headLine is what a HEAD says: a branch, or a commit.
var headLine = regexp.MustCompile(`^(ref: refs/[!-~]+|[0-9a-f]{40}([0-9a-f]{24})?)$`)

// hostGit runs the git of this computer in dir, with env over this
// process's and awkit's settings for container mode, and says what it
// printed. What it said of an error is in the error.
func hostGit(ctx context.Context, dir string, env []string, in io.Reader, args ...string) (string, error) {
	var out bytes.Buffer
	err := hostGitTo(ctx, dir, env, in, &out, args...)
	return out.String(), err
}

func hostGitTo(ctx context.Context, dir string, env []string, in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(append(os.Environ(), hostgit.Env(os.Getenv)...), env...)
	var said bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &said
	if err := cmd.Run(); err != nil {
		if text := lastOf(said.String(), 2000); text != "" {
			return fmt.Errorf("git %s: %w: %s", args[0], err, text)
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

// lastOf is the end of what a command said, on one line.
func lastOf(text string, max int) string {
	text = strings.TrimSpace(text)
	if len(text) > max {
		text = "..." + text[len(text)-max:]
	}
	return strings.Join(strings.Fields(text), " ")
}

// alternate is a path as git reads it among its alternate object folders:
// quoted where the path would read as two.
func alternate(path string) string {
	if runtime.GOOS == "windows" || !strings.ContainsAny(path, ":\"") {
		return path
	}
	return strconv.Quote(path)
}

// env is what the git of this computer is told for the sync: an index and
// an object folder of the lane's own. The repository's objects are read,
// and nothing is written among them.
func (w *work) env() []string {
	return []string{
		"GIT_INDEX_FILE=" + filepath.Join(w.state, "index"),
		"GIT_OBJECT_DIRECTORY=" + filepath.Join(w.state, "objects"),
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + alternate(filepath.Join(w.common, "objects")),
		"GIT_AUTHOR_NAME=awkit", "GIT_AUTHOR_EMAIL=awkit@invalid",
		"GIT_COMMITTER_NAME=awkit", "GIT_COMMITTER_EMAIL=awkit@invalid",
	}
}

// git runs the sync's git on the worktree; real the worktree's own.
func (w *work) git(ctx context.Context, in io.Reader, args ...string) (string, error) {
	out, err := hostGit(ctx, w.dir, w.env(), in, args...)
	return strings.TrimSpace(out), err
}

func (w *work) real(ctx context.Context, in io.Reader, args ...string) (string, error) {
	return hostGit(ctx, w.dir, nil, in, args...)
}

// unlock removes the lock a sync that was killed left on the lane's own
// index: one sync at a time has the lane (its mutex), and nothing else uses
// that index.
func (w *work) unlock() {
	os.Remove(filepath.Join(w.state, "index.lock"))
}

func (w *work) load() syncState {
	var st syncState
	if data, err := os.ReadFile(filepath.Join(w.state, "state.json")); err == nil {
		// A state that cannot be read is no state: the next put is of the
		// whole tree.
		if json.Unmarshal(data, &st) != nil {
			st = syncState{}
		}
	}
	return st
}

func (w *work) save(st syncState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(w.state, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(w.state, "state.json"))
}

// errMissingBase is a volume that does not have the commit this computer
// says it has: its git folder was removed, or made anew.
var errMissingBase = errors.New("the volume does not have what it was last given")

// put brings the lane's volume to what the worktree holds, before a
// container runs in it. writes says the container may write: what it leaves
// is taken after (take), or the run is left (leave).
func (w *work) put(ctx context.Context, writes bool) error {
	w.lane.mu.Lock()
	defer w.lane.mu.Unlock()
	volume, store, made, err := container.EnsureWork(ctx, w.s.docker, w.s.project, w.issue)
	if err != nil {
		return err
	}
	w.volume, w.store = volume, store
	if err := os.MkdirAll(filepath.Join(w.state, "objects"), 0o755); err != nil {
		return err
	}
	w.unlock()
	st := w.load()
	// The volume is brought to the tree whether or not the tree changed,
	// when it may hold something else: it was made now, or a run that wrote
	// in it was not taken (it failed to be, or awkit died).
	stale := made
	if st.Open && w.lane.writers == 0 {
		stale = true
		w.s.log("#%d: what a container left in the lane's volume was not taken: the volume is brought back to the worktree", w.issue)
	}
	// Another worktree than the one the volume was in step with (the lane's
	// was made again elsewhere): what this computer kept of that one's
	// files, their modes and what the index knew of them, is not this
	// one's.
	if st.Dir != w.dir && st.Dir != "" {
		os.Remove(filepath.Join(w.state, "index"))
		st.Kept = nil
	}
	if st.Have != "" {
		if _, err := w.git(ctx, nil, "cat-file", "-e", st.Have+"^{commit}"); err != nil {
			st.Have = ""
		}
	}
	// What this computer's index holds of the worktree: the modes its file
	// system cannot say, and what the volume's index is made of.
	listed, err := w.real(ctx, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return fmt.Errorf("the worktree's index could not be read: %w", err)
	}
	tree, err := w.tree(ctx, &st, listed)
	if err != nil {
		return err
	}
	index, err := w.git(ctx, strings.NewReader(listed), "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	commit := st.Have
	if commit != "" {
		had, err := w.git(ctx, nil, "rev-parse", commit+"^{tree}")
		if err != nil {
			return err
		}
		if had != tree {
			commit = ""
		}
	}
	if commit == "" {
		args := []string{"commit-tree", tree, "-m", "put"}
		if st.Have != "" {
			args = append(args, "-p", st.Have)
		}
		if commit, err = w.git(ctx, nil, args...); err != nil {
			return err
		}
	}
	// The files are brought to the tree when it changed, or when the
	// volume may hold something else; the index is made again with them,
	// and by itself when this computer's changed or a container may have
	// written the volume's.
	bring := commit != st.Have || stale
	if bring || index != st.Listed {
		err := w.send(ctx, commit, st.Have, bring, index)
		if errors.Is(err, errMissingBase) {
			// The whole tree, as a commit with no history: the volume
			// takes nothing of what it does not have.
			if commit, err = w.git(ctx, nil, "commit-tree", tree, "-m", "put"); err == nil {
				err = w.send(ctx, commit, "", true, index)
			}
		}
		if err != nil {
			return err
		}
		if made {
			w.s.log("#%d: its containers work in the volume %s, which is kept in step with the worktree", w.issue, w.volume)
		}
	}
	st.Dir, st.Have, st.Listed = w.dir, commit, index
	switch {
	case writes:
		st.Open, st.Listed = true, ""
	case w.lane.writers == 0:
		st.Open = false
	}
	if err := w.save(st); err != nil {
		return err
	}
	if writes {
		w.lane.writers++
	}
	return nil
}

// tree says what the worktree holds as a tree of git's, written to the
// lane's own objects: everything in it but what git ignores. An index that
// cannot say it (it names objects the lane no longer has: its folder of
// objects was removed) is made again from the branch's commit.
func (w *work) tree(ctx context.Context, st *syncState, listed string) (string, error) {
	index := filepath.Join(w.state, "index")
	_, missing := os.Stat(index)
	tree, err := w.read(ctx, st, listed)
	if err != nil && missing == nil {
		os.Remove(index)
		tree, err = w.read(ctx, st, listed)
	}
	return tree, err
}

func (w *work) read(ctx context.Context, st *syncState, listed string) (string, error) {
	if _, err := os.Stat(filepath.Join(w.state, "index")); err != nil {
		if _, err := w.git(ctx, nil, "read-tree", "HEAD"); err != nil {
			// A branch with no commit yet.
			if _, err := w.git(ctx, nil, "read-tree", "--empty"); err != nil {
				return "", err
			}
		}
	}
	if _, err := w.git(ctx, nil, "add", "-A"); err != nil {
		return "", fmt.Errorf("the worktree could not be read as a tree: %w", err)
	}
	if err := w.settle(ctx, st, listed); err != nil {
		return "", err
	}
	return w.git(ctx, nil, "write-tree")
}

// entry is a file of an index: its mode and its content.
type entry struct{ mode, blob string }

// entries reads what `git ls-files --stage -z` printed: the files that are
// not in a merge.
func entries(listed string) map[string]entry {
	all := map[string]entry{}
	for _, line := range strings.Split(listed, "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[2] != "0" {
			continue
		}
		all[path] = entry{mode: fields[0], blob: fields[1]}
	}
	return all
}

// lossy says whether the worktree's file system does not hold the mode: an
// executable file where it has no such bit, a link where it has none.
func (w *work) lossy(mode string) bool {
	return (mode == modeExec && !w.fileMode) || (mode == modeLink && !w.symlinks)
}

// settle gives the files of the sync's index the modes the worktree's file
// system cannot say (Windows: whether a file is executable, whether it is a
// link). The index keeps the mode a file had there, and a new file is an
// ordinary one. So each file is given the mode a container gave it, while
// its content is the one the container left; any other the mode the
// worktree's own index has, which is what a checkout or a rebase on this
// computer made of it; and a file neither knows is an ordinary file. listed
// is what the worktree's own index holds.
func (w *work) settle(ctx context.Context, st *syncState, listed string) error {
	if w.fileMode && w.symlinks {
		return nil
	}
	mine, err := w.git(ctx, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	ours, theirs := entries(mine), entries(listed)
	var lines strings.Builder
	for path, e := range ours {
		if e.mode == modeGitlink {
			continue
		}
		want := modeFile
		r, staged := theirs[path]
		staged = staged && r.mode != modeGitlink
		if staged {
			want = r.mode
		}
		// A mode a container gave stands for the content it left, until
		// the worktree's own index has it: from then on that index says.
		if k, ok := st.Kept[path]; ok && k.Blob == e.blob && !(staged && r.mode == k.Mode) {
			want = k.Mode
		} else {
			delete(st.Kept, path)
		}
		// Only what the file system cannot say is given: the rest the
		// index read from it.
		if want == e.mode || !(w.lossy(want) || w.lossy(e.mode)) {
			continue
		}
		fmt.Fprintf(&lines, "%s %s\t%s\x00", want, e.blob, path)
	}
	for path := range st.Kept {
		if _, ok := ours[path]; !ok {
			delete(st.Kept, path)
		}
	}
	if lines.Len() == 0 {
		return nil
	}
	_, err = w.git(ctx, strings.NewReader(lines.String()), "update-index", "-z", "--index-info")
	return err
}

// send makes the volume's index of what listed lists, and, to bring, gives
// the volume the objects of commit it lacks (those not of have, the commit
// it is said to hold) and brings its files to commit's tree.
func (w *work) send(ctx context.Context, commit, have string, bring bool, listed string) error {
	pack := filepath.Join(w.state, "put.pack")
	defer os.Remove(pack)
	file, err := os.Create(pack)
	if err != nil {
		return err
	}
	revs, reset := listed+"\n", "0"
	if bring {
		revs, reset = revs+commit+"\n", "1"
		if have != "" {
			revs += "^" + have + "\n"
		}
	}
	err = hostGitTo(ctx, w.dir, w.env(), strings.NewReader(revs), file, "pack-objects", "--revs", "--stdout", "-q")
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("the worktree's objects could not be packed: %w", err)
	}
	in, err := os.Open(pack)
	if err != nil {
		return err
	}
	defer in.Close()
	said, err := w.helper(ctx, in, putScript, commit, have, reset, listed, w.head, containerGit, w.format)
	switch {
	case err != nil && bring && have != "" && strings.Contains(said, syncMark+" missing-base"):
		return errMissingBase
	case err != nil:
		return fmt.Errorf("the volume %s could not be brought to the worktree's tree: %w: %s", w.volume, err, lastOf(said, 2000))
	case !strings.Contains(said, syncMark+" put "+commit):
		return fmt.Errorf("the volume %s was not brought to the worktree's tree: its container said %q", w.volume, lastOf(said, 400))
	}
	return nil
}

// helper runs a script of the sync in a container of awkit's: the lane's
// two volumes and nothing else, on no network, as the agent user. With in,
// it says what the script printed, out and err together; without, what it
// printed on standard output, as it is.
func (w *work) helper(ctx context.Context, in io.Reader, script string, args ...string) (string, error) {
	name := "awkit-sync-" + container.DispatchID(w.s.project)
	spec := container.RunSpec{
		Name: name, Image: w.s.image, Labels: w.s.labels(), Network: "none",
		Mounts: []container.Mount{
			{Source: w.volume, Target: container.Work, Volume: true},
			{Source: w.store, Target: syncAt, Volume: true},
		},
		Limits: w.s.limits,
	}
	command := append([]string{"bash", "-c", script, syncMark, container.Work, syncStore}, args...)
	if err := container.Make(ctx, w.s.docker, spec, command...); err != nil {
		return "", err
	}
	defer func() {
		removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		w.s.docker.Output(removeCtx, "rm", "--force", name)
	}()
	if in == nil {
		return w.s.docker.Output(ctx, container.StartArgs(name)...)
	}
	var out bytes.Buffer
	err := w.s.docker.Run(ctx, in, &out, container.StartArgs(name)...)
	return out.String(), err
}

// leave is a container that may write and was not started, or whose take is
// not tried: it writes no more, and what the volume holds is not known to
// be the worktree's until the next put brings it back.
func (w *work) leave() {
	w.lane.mu.Lock()
	defer w.lane.mu.Unlock()
	w.lane.writers--
}

// takeError is what a container wrote that the worktree of this computer
// cannot hold, or may not: nothing of the run is kept, and what it says is
// for whoever makes the change again.
type takeError struct{ refused []string }

func (e *takeError) Error() string {
	return "what was written in the container was not brought back to the worktree, and nothing of this run is kept: " + strings.Join(e.refused, "; ")
}

// take brings the worktree to what the lane's volume holds, after a
// container that may write.
func (w *work) take(ctx context.Context) error {
	w.lane.mu.Lock()
	defer w.lane.mu.Unlock()
	// Whatever comes of it, this container writes no more.
	w.lane.writers--
	w.unlock()
	st := w.load()
	if st.Have == "" {
		return errors.New("what the lane's volume was given is not known any more (its state on this computer is gone), and what was written in it cannot be told from it")
	}
	out, err := w.helper(ctx, nil, takeScript, st.Have)
	if err != nil {
		reason := err.Error()
		switch {
		case strings.Contains(reason, syncMark+" missing-base"):
			return fmt.Errorf("the lane's volume %s does not have what it was given: it was removed or made anew while the lane ran, and what was written in it is not kept", w.volume)
		case strings.Contains(reason, "does not have a commit checked out"):
			return &takeError{refused: []string{"a folder there is a git repository of its own with no commit (" + lastOf(reason, 400) + "): the working folder holds no git repository of its own (no `git init`, no `git clone` into it)"}}
		}
		return fmt.Errorf("what the lane's volume %s holds could not be read as a tree: %w", w.volume, err)
	}
	head, pack, _ := strings.Cut(out, "\n")
	said := strings.Fields(head)
	if len(said) != 3 || said[0] != syncMark || !objectName.MatchString(said[2]) {
		return fmt.Errorf("the container that reads the lane's volume %s said %q, not what it found", w.volume, lastOf(head, 200))
	}
	switch said[1] {
	case "same":
	case "took":
		if err := w.bring(ctx, &st, said[2], pack); err != nil {
			return err
		}
	default:
		return fmt.Errorf("the container that reads the lane's volume %s said %q, not what it found", w.volume, lastOf(head, 200))
	}
	if w.lane.writers == 0 {
		st.Open = false
	}
	return w.save(st)
}

// objectName is the name of a git object, of either format.
var objectName = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// change is one path of `git diff-tree --raw`: what it was, and what it is.
type change struct {
	oldMode, newMode, oldBlob, newBlob, status, path string
}

// changes reads what `git diff-tree -r -z --raw --no-renames --no-abbrev`
// printed: ":<old mode> <new mode> <old> <new> <status>", a NUL, the path,
// a NUL.
func changes(raw string) []change {
	var all []change
	fields := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(meta) < 5 || !strings.HasPrefix(fields[i], ":") {
			continue
		}
		all = append(all, change{oldMode: meta[0], newMode: meta[1], oldBlob: meta[2], newBlob: meta[3], status: meta[4], path: fields[i+1]})
	}
	return all
}

// bring takes the pack of commit, the tree the volume holds now, and brings
// the worktree from the tree it was put at to that one. The pack is checked
// by the git of this computer, and the files are written by its checkout,
// with the worktree's own line endings. What the worktree cannot hold, or
// may not, is refused before anything is written (a *takeError).
func (w *work) bring(ctx context.Context, st *syncState, commit, pack string) error {
	if _, err := w.git(ctx, strings.NewReader(pack), "unpack-objects", "-q", "--strict"); err != nil {
		return fmt.Errorf("the objects the lane's volume gave are not ones git takes: %w", err)
	}
	raw, err := hostGit(ctx, w.dir, w.env(), nil, "diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", st.Have, commit)
	if err != nil {
		return fmt.Errorf("the tree the lane's volume gave could not be read: %w", err)
	}
	changed := changes(raw)
	refused, err := w.refused(ctx, commit, changed)
	if err != nil {
		return err
	}
	if len(refused) > 0 {
		return &takeError{refused: refused}
	}
	if _, err := w.git(ctx, nil, "read-tree", "-u", "-m", st.Have+"^{tree}", commit+"^{tree}"); err != nil {
		return fmt.Errorf("the worktree could not be brought to what the container wrote (was the worktree changed on this computer while the container ran?): %w", err)
	}
	for _, c := range changed {
		w.keep(st, c)
	}
	st.Have = commit
	return nil
}

// keep remembers the mode the volume has of a changed file, where the
// worktree's file system cannot hold it: for Staged, and for the next put.
func (w *work) keep(st *syncState, c change) {
	_, had := st.Kept[c.path]
	switch {
	case c.newMode == modeNone || c.newMode == modeGitlink:
		delete(st.Kept, c.path)
	case had, w.lossy(c.newMode), w.lossy(c.oldMode) && c.oldMode != c.newMode:
		if st.Kept == nil {
			st.Kept = map[string]keptMode{}
		}
		st.Kept[c.path] = keptMode{Mode: c.newMode, Blob: c.newBlob}
	}
}

// refused says what of a change the worktree does not take: a git
// repository of a container's own; on Windows, a name it has no file by;
// and, where names that differ by case only are one file, two such names.
func (w *work) refused(ctx context.Context, commit string, changed []change) ([]string, error) {
	var refused []string
	added := map[string]bool{}
	for _, c := range changed {
		if c.newMode == modeGitlink && c.oldMode != modeGitlink {
			refused = append(refused, fmt.Sprintf("`%s` is a git repository of its own (a folder with a .git in it): the working folder holds no git repository of its own (no `git init`, no `git clone` into it)", c.path))
			continue
		}
		if c.oldMode != modeNone || c.newMode == modeNone {
			continue
		}
		added[c.path] = true
		if w.s.goos == "windows" {
			if why := windowsRefuses(c.path); why != "" {
				refused = append(refused, fmt.Sprintf("`%s` cannot be a file on Windows, where this project's worktree is (%s): give it another name", c.path, why))
			}
		}
	}
	if !w.ignoreCase || len(added) == 0 {
		return refused, nil
	}
	listed, err := hostGit(ctx, w.dir, w.env(), nil, "ls-tree", "-r", "-z", "--name-only", commit)
	if err != nil {
		return nil, fmt.Errorf("the tree the lane's volume gave could not be listed: %w", err)
	}
	// Only what the change adds: names the repository had so before are
	// not this run's.
	adds := func(name string) bool {
		if !strings.HasSuffix(name, "/") {
			return added[name]
		}
		for path := range added {
			if strings.HasPrefix(path, name) {
				return true
			}
		}
		return false
	}
	for _, pair := range sameByCase(strings.Split(strings.TrimRight(listed, "\x00"), "\x00")) {
		if adds(pair[0]) || adds(pair[1]) {
			refused = append(refused, fmt.Sprintf("`%s` and `%s` differ by the case of their letters only, which the file system of this computer does not tell: keep one name", pair[0], pair[1]))
		}
	}
	return refused, nil
}

// sameByCase are the pairs of paths that a file system whose names do not
// tell case holds as one: two files, or a file and a folder (said with a
// slash after it).
func sameByCase(paths []string) [][2]string {
	sort.Strings(paths)
	files, folders := map[string]string{}, map[string]string{}
	var pairs [][2]string
	for _, path := range paths {
		if path == "" {
			continue
		}
		for i := 0; i < len(path); i++ {
			if path[i] == '/' {
				folders[strings.ToLower(path[:i])] = path[:i]
			}
		}
		lower := strings.ToLower(path)
		if other, ok := files[lower]; ok && other != path {
			pairs = append(pairs, [2]string{other, path})
			continue
		}
		files[lower] = path
	}
	for lower, file := range files {
		if folder, ok := folders[lower]; ok {
			pairs = append(pairs, [2]string{file, folder + "/"})
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i][0] < pairs[j][0] })
	return pairs
}

// windowsReserved are the names Windows keeps for its devices, whatever
// follows a dot after them.
var windowsReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9]|conin\$|conout\$) *([.:].*)?$`)

// windowsRefuses says why Windows has no file by the path (with slashes),
// or nothing: as Git for Windows refuses a path at a checkout.
func windowsRefuses(path string) string {
	for _, part := range strings.Split(path, "/") {
		switch {
		case part == "":
			continue
		case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
			return "a name there does not end in a dot or a space"
		case strings.ContainsAny(part, `<>:"|?*\`):
			return `a name there has none of < > : " | ? * \`
		case strings.ContainsFunc(part, func(r rune) bool { return r < 0x20 }):
			return "a name there has no control character"
		case windowsReserved.MatchString(part):
			return "the name is one Windows keeps for a device"
		}
	}
	return ""
}

// stagedAtOnce is how many files one git command of Staged gives their
// modes; a variable for tests.
var stagedAtOnce = 200

// Staged gives what the engine staged in a lane's worktree the modes the
// lane's volume has of it, where the worktree's file system cannot hold
// them: a file a container made executable is staged as an ordinary file by
// the git of Windows, and a link a container made as a file that holds its
// target. It is for after `git add`, before the change is checked and
// committed; a worktree that is in no volume has nothing to give.
func (s *Sandbox) Staged(ctx context.Context, issue int, dir string) error {
	if !s.volume {
		return nil
	}
	lane := s.laneOf(issue)
	lane.mu.Lock()
	defer lane.mu.Unlock()
	state := syncDir(s.root, issue)
	if _, err := os.Stat(filepath.Join(state, "state.json")); err != nil {
		return nil
	}
	common, err := s.repoGit(ctx)
	if err != nil {
		return err
	}
	w := &work{s: s, issue: issue, lane: lane, dir: dir, state: state, common: common}
	st := w.load()
	if len(st.Kept) == 0 || st.Dir != dir {
		return nil
	}
	w.unlock()
	// The sync's index says what each file holds now: a mode is of the
	// content the container left, not of what was written there since.
	if _, err := w.git(ctx, nil, "add", "-A"); err != nil {
		return fmt.Errorf("the worktree could not be read as a tree: %w", err)
	}
	listed, err := w.git(ctx, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	ours := entries(listed)
	listed, err = w.real(ctx, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	theirs := entries(listed)
	var infos, given []string
	for path, k := range st.Kept {
		if e, ok := ours[path]; !ok || e.blob != k.Blob {
			delete(st.Kept, path)
			continue
		}
		r, ok := theirs[path]
		if !ok || r.mode == modeGitlink {
			// Not staged (the engine staged other paths): kept for when
			// it is.
			continue
		}
		if r.mode != k.Mode {
			infos = append(infos, "--cacheinfo", k.Mode+","+r.blob+","+path)
			given = append(given, path)
		}
		// The worktree's own index has the mode from here on.
		delete(st.Kept, path)
	}
	// The worktree's own index is written as the engine's other git
	// commands write it: with the repository's lock, and again a little
	// later when git's own is taken (an editor's git looking at the
	// worktree). So many files at a time: a command line has an end.
	each := 2 * stagedAtOnce
	for at := 0; at < len(infos); at += each {
		args := append([]string{"update-index"}, infos[at:min(at+each, len(infos))]...)
		if _, err := (gitlock.Command{Dir: dir, Args: args, Env: hostgit.Env(os.Getenv)}).Run(ctx); err != nil {
			return fmt.Errorf("the modes the containers gave %s could not be staged: %w", strings.Join(given, ", "), err)
		}
	}
	return w.save(st)
}

// dropWork removes what a lane's worktree had in volumes, and what this
// computer kept of their sync: the lane ended.
func (s *Sandbox) dropWork(ctx context.Context, issue int) error {
	lane := s.laneOf(issue)
	lane.mu.Lock()
	defer lane.mu.Unlock()
	err := container.RemoveWork(ctx, s.docker, s.project, issue)
	return errors.Join(err, os.RemoveAll(syncDir(s.root, issue)))
}

// sweepWork removes what this computer kept of the sync of the lanes keep
// does not keep. Their volumes go with the caches' (container.SweepCaches).
func (s *Sandbox) sweepWork(keep func(issue int) bool) error {
	dir := filepath.Dir(syncDir(s.root, 0))
	found, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed []error
	for _, d := range found {
		if issue, err := strconv.Atoi(d.Name()); err == nil && keep(issue) {
			continue
		}
		failed = append(failed, os.RemoveAll(filepath.Join(dir, d.Name())))
	}
	return errors.Join(failed...)
}
