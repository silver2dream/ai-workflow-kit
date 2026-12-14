package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/connect"
	"github.com/silver2dream/ai-workflow-kit/internal/generate"
	"github.com/silver2dream/ai-workflow-kit/internal/install"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A new project is set up from the page in two parts (workbench design.md,
// 4b). The first is done here, in the request: the folder, AWK's files
// (install.Install, as `awkit init` writes them), git (install.SetUpGit),
// and the project added to the list. The second puts it on GitHub: `awkit
// connect`, in a process of its own, which the page follows.

// FolderView is what the workbench sees in a folder a person names for a
// new project, and what setting it up would do.
type FolderView struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Empty  bool   `json:"empty"`
	// Git is the repository the folder is; nil when it is none.
	Git *FolderGit `json:"git"`
	// AWK says the folder has AWK's configuration; Ready that git is set up
	// for it too (the configuration is committed, the integration branch is
	// there): the folder is only added.
	AWK   bool `json:"awk"`
	Ready bool `json:"ready"`
	// Listed is the id of the project, when the workbench lists it already.
	Listed   string `json:"listed,omitempty"`
	OwnRules bool   `json:"own_rules"`
	// Refused names why the folder cannot be set up here, for the page:
	//
	//	path     it is not a full path
	//	parent   it is not there, and neither is the folder it would be in
	//	file     it is a file
	//	old      an earlier awkit set it up (awkit upgrade moves its files)
	//	config   its configuration cannot be read
	//	files    it has files and is no git repository
	//	inside   it is inside another git repository
	//	branch   its repository is on another branch than the two
	//	detached its repository is on no branch
	//
	// Problem says it in English.
	Refused  string        `json:"refused,omitempty"`
	Problem  string        `json:"problem,omitempty"`
	Defaults NewDefaults   `json:"defaults"`
	Presets  []PresetView  `json:"presets"`
	Tools    NewToolsView  `json:"tools"`
	Branches *BranchesView `json:"branches,omitempty"`
}

// FolderGit is the repository a folder is.
type FolderGit struct {
	Commit bool   `json:"commit"`
	Branch string `json:"branch"`
	Dirty  bool   `json:"dirty"`
	Origin string `json:"origin"`
	// Repo is the GitHub repository origin is (owner/name), when it is one.
	Repo string `json:"repo"`
	// Branches are the branches here; OriginBranches the ones of origin git
	// knew of when it last fetched.
	Branches       []string `json:"branches"`
	OriginBranches []string `json:"origin_branches"`
}

// BranchesView are the branches a configuration names.
type BranchesView struct {
	Integration string `json:"integration"`
	Release     string `json:"release"`
}

// NewDefaults are what the form starts with: what `awkit init` would choose.
type NewDefaults struct {
	Name        string `json:"name"`
	Preset      string `json:"preset"`
	Implementer string `json:"implementer"`
	Integration string `json:"integration"`
	Release     string `json:"release"`
}

// PresetView is a preset as the form offers it.
type PresetView struct {
	Name  string           `json:"name"`
	Repos []PresetRepoView `json:"repos"`
	// Skeleton says the preset has a project skeleton and it has room here.
	Skeleton bool `json:"skeleton"`
}

// PresetRepoView is a repo a preset's configuration starts with.
type PresetRepoView struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// NewToolsView says which of the tools a project needs this computer has.
type NewToolsView struct {
	Claude bool `json:"claude"`
	Codex  bool `json:"codex"`
	Gh     bool `json:"gh"`
}

// GitHubView is who the gh of this computer is logged in as.
type GitHubView struct {
	Installed bool   `json:"installed"`
	User      string `json:"user"`
	Problem   string `json:"problem,omitempty"`
}

// NewRequest is the form of a new project.
type NewRequest struct {
	Path        string            `json:"path"`
	Name        string            `json:"name"`
	Preset      string            `json:"preset"`
	Skeleton    bool              `json:"skeleton"`
	Implementer string            `json:"implementer"`
	Integration string            `json:"integration"`
	Release     string            `json:"release"`
	Decided     map[string]string `json:"decided"`
	Contract    string            `json:"contract"`
}

// NewResult is what setting a project up did.
type NewResult struct {
	Project ProjectView `json:"project"`
	// Wrote says AWK's files were written; Git what was done in git (nil
	// when the folder was ready).
	Wrote    bool              `json:"wrote"`
	Git      *install.GitSetup `json:"git"`
	Warnings []string          `json:"warnings"`
}

// gitAt runs a git that reads, in dir. The folder is where it runs, not one
// of its arguments: a folder a person named is never read as an option.
func gitAt(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func lines(out string) []string {
	var list []string
	for line := range strings.SplitSeq(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			list = append(list, line)
		}
	}
	return list
}

// inspectFolder looks at a folder named for a new project.
func (s *Server) inspectFolder(raw string) FolderView {
	v := FolderView{Presets: []PresetView{}}
	v.Tools = NewToolsView{Claude: s.has("claude"), Codex: s.has("codex"), Gh: s.has("gh")}
	v.Defaults = NewDefaults{Preset: install.PresetGeneric, Implementer: install.DefaultWorker(s.opts.LookPath), Integration: "develop", Release: "main"}
	refuse := func(code, problem string) FolderView {
		v.Refused, v.Problem = code, problem
		return v
	}
	// A full path, cleaned: one that still has ".." in it is refused rather
	// than guessed at, as the folder of a project added is.
	path := filepath.Clean(strings.TrimSpace(raw))
	if strings.TrimSpace(raw) == "" || !filepath.IsAbs(path) || strings.Contains(path, "..") {
		return refuse("path", "give the folder's full path, as the file manager's address bar shows it")
	}
	v.Path = path
	v.Defaults.Name = filepath.Base(path)
	if settings, err := s.opts.Store.Load(); err == nil {
		if _, listed := findProject(settings, projectID(path)); listed {
			v.Listed = projectID(path)
		}
	}
	for _, preset := range install.Presets {
		view := PresetView{Name: preset, Repos: []PresetRepoView{}, Skeleton: install.SkeletonFits(path, preset)}
		for _, repo := range install.PresetRepos(preset) {
			view.Repos = append(view.Repos, PresetRepoView{Name: repo.Name, Path: repo.Path})
		}
		v.Presets = append(v.Presets, view)
	}

	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		parent, err := os.Stat(filepath.Dir(path))
		if err != nil || !parent.IsDir() {
			return refuse("parent", fmt.Sprintf("%s is not there, and neither is %s to make it in", path, filepath.Dir(path)))
		}
		if top, err := gitAt(filepath.Dir(path), "rev-parse", "--show-toplevel"); err == nil {
			return refuse("inside", fmt.Sprintf("%s would be inside the git repository %s: a project is the root of its own repository", path, filepath.FromSlash(top)))
		}
		v.Empty = true
		return v
	case err != nil:
		return refuse("parent", fmt.Sprintf("%s cannot be opened: %v", path, err))
	case !info.IsDir():
		return refuse("file", fmt.Sprintf("%s is a file, not a folder", path))
	}
	v.Exists = true
	entries, _ := os.ReadDir(path)
	v.Empty = len(entries) == 0
	v.OwnRules = install.HasOwnRules(path)
	if _, err := os.Stat(layout.In(path, layout.OldConfigFile)); err == nil {
		return refuse("old", fmt.Sprintf("an earlier awkit set %s up: run awkit upgrade there to move its files, then add it", path))
	}
	if cfg, err := config.LoadFile(layout.Config(path)); err == nil {
		v.AWK = true
		if cfg.Project.Name != "" {
			v.Defaults.Name = cfg.Project.Name
		}
		v.Branches = &BranchesView{Integration: cfg.Git.IntegrationBranch, Release: cfg.Git.ReleaseBranch}
	} else if _, statErr := os.Stat(layout.Config(path)); statErr == nil {
		v.AWK = true
		return refuse("config", fmt.Sprintf("the configuration of %s cannot be read: %v", path, err))
	}

	top, err := gitAt(path, "rev-parse", "--show-toplevel")
	switch {
	case err != nil && !v.Empty:
		// A folder `awkit init` set up has AWK's files and its skeleton's
		// only: they are what would be committed, so it is set up.
		others := []string{"its files"}
		if v.AWK {
			others = s.othersIn(path, v.Defaults.Name)
		}
		if len(others) > 0 {
			if len(others) > 3 {
				others = append(others[:3], "…")
			}
			return refuse("files", fmt.Sprintf("%s has files and is no git repository (%s): make it one in a terminal (git init), commit what belongs in it, and come back", path, strings.Join(others, ", ")))
		}
		return v
	case err != nil:
		return v
	case !install.SamePath(top, path):
		return refuse("inside", fmt.Sprintf("%s is inside the git repository %s: a project is the root of its own repository", path, filepath.FromSlash(top)))
	}
	g := &FolderGit{Branches: []string{}, OriginBranches: []string{}}
	v.Git = g
	_, err = gitAt(path, "rev-parse", "--verify", "--quiet", "HEAD")
	g.Commit = err == nil
	g.Branch, _ = gitAt(path, "symbolic-ref", "--quiet", "--short", "HEAD")
	status, _ := gitAt(path, "status", "--porcelain")
	g.Dirty = status != ""
	g.Origin, _ = gitAt(path, "config", "--get", "remote.origin.url")
	g.Repo = connect.RepoOf(g.Origin)
	if out, err := gitAt(path, "for-each-ref", "--format=%(refname:short)", "refs/heads"); err == nil {
		g.Branches = append(g.Branches, lines(out)...)
	}
	if out, err := gitAt(path, "for-each-ref", "--format=%(refname:lstrip=3)", "refs/remotes/origin"); err == nil {
		for _, b := range lines(out) {
			if b != "HEAD" {
				g.OriginBranches = append(g.OriginBranches, b)
			}
		}
	}
	if g.Commit && !v.AWK {
		detected := install.DetectBranches(path)
		v.Defaults.Integration, v.Defaults.Release = detected.Integration, detected.Release
	}

	if v.AWK && g.Commit {
		tracked, _ := gitAt(path, "ls-files", "--", layout.ConfigFile)
		integration := v.Branches.Integration
		v.Ready = tracked != "" && (integration == "" || slices.Contains(g.Branches, integration) || slices.Contains(g.OriginBranches, integration))
		if v.Ready {
			return v
		}
	}
	trunks := []string{v.Defaults.Release, v.Defaults.Integration}
	if v.Branches != nil {
		trunks = []string{v.Branches.Release, v.Branches.Integration}
	}
	switch {
	case g.Branch == "":
		return refuse("detached", "the repository is on no branch (a detached HEAD): check out the release or the integration branch first")
	case g.Commit && !slices.Contains(trunks, g.Branch):
		return refuse("branch", fmt.Sprintf("the repository is on %s: AWK's files are committed on %s, so check it out first", g.Branch, strings.Join(slices.Compact(slices.Clone(trunks)), " or ")))
	}
	return v
}

// awkFiles are AWK's files in a project set up already, from its root: what
// install.AWKPaths names, of any preset, and the files of a skeleton that are
// there.
func (s *Server) awkFiles(root, name string) []string {
	if s.opts.Kit == nil {
		return nil
	}
	var skeleton []string
	for _, preset := range install.ScaffoldPresets() {
		// A dry run names the files of the skeleton that are there as the
		// ones it would leave alone.
		if found, _ := install.Scaffold(root, install.ScaffoldOptions{Preset: preset, TargetDir: root, ProjectName: name, DryRun: true}); found != nil {
			skeleton = append(skeleton, found.Skipped...)
		}
	}
	return install.AWKPaths(s.opts.Kit, root, "", skeleton)
}

// othersIn lists the files of a folder that are not AWK's, from its root:
// what a run leaves behind (.ai/state, .worktrees) is not counted.
func (s *Server) othersIn(root, name string) []string {
	if s.opts.Kit == nil {
		return []string{"its files"}
	}
	awk := map[string]bool{}
	for _, p := range s.awkFiles(root, name) {
		awk[p] = true
	}
	var others []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == layout.StateDir || rel == ".worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if !awk[rel] {
			others = append(others, rel)
		}
		return nil
	})
	return others
}

func (s *Server) has(program string) bool {
	_, err := s.opts.LookPath(program)
	return err == nil
}

func (s *Server) handleInspectFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.inspectFolder(body.Path))
}

// handleGitHub says who the gh of this computer is logged in as.
func (s *Server) handleGitHub(w http.ResponseWriter, r *http.Request) {
	view := GitHubView{Installed: s.has("gh")}
	if view.Installed {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		user, err := s.opts.GitHubUser(ctx)
		switch {
		case err != nil:
			view.Problem = err.Error()
		case user == "":
			view.Problem = "gh is not logged in"
		}
		view.User = user
	}
	writeJSON(w, http.StatusOK, view)
}

// githubUserWithGh asks the gh of this computer who it is logged in as.
func githubUserWithGh(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "gh", "api", "user", "--jq", ".login").Output()
	if err != nil {
		return "", fmt.Errorf("gh is not logged in to GitHub (gh auth login): %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// checkNew checks the answers of the form, for a folder without AWK.
func checkNew(req *NewRequest, view FolderView) error {
	req.Name = strings.TrimSpace(req.Name)
	if err := install.CheckProjectName(req.Name); err != nil {
		return err
	}
	if err := install.CheckPreset(req.Preset); err != nil {
		return err
	}
	if !slices.Contains(install.WorkerBackends, req.Implementer) {
		return fmt.Errorf("%q writes no code here: the implementer is one of %s", req.Implementer, strings.Join(install.WorkerBackends, ", "))
	}
	req.Integration, req.Release = strings.TrimSpace(req.Integration), strings.TrimSpace(req.Release)
	for _, b := range []string{req.Integration, req.Release} {
		if err := install.CheckBranch(b); err != nil {
			return err
		}
	}
	decided := map[string]string{}
	for repo, what := range req.Decided {
		if what = strings.TrimSpace(what); what != "" {
			decided[repo] = what
		}
	}
	req.Decided = decided
	if err := install.CheckDecided(req.Preset, decided); err != nil {
		return err
	}
	req.Contract = strings.TrimSpace(req.Contract)
	if req.Contract != "" && len(install.PresetRepos(req.Preset)) < 2 {
		return fmt.Errorf("the preset %s has one repo: there is no contract between repos to name", req.Preset)
	}
	if req.Skeleton {
		fits := false
		for _, p := range view.Presets {
			fits = fits || (p.Name == req.Preset && p.Skeleton)
		}
		if !fits {
			return fmt.Errorf("the preset %s has no skeleton, or it has no room in this folder", req.Preset)
		}
	}
	return nil
}

// handleNewProject sets a project up in a folder and adds it: the first
// part of a new project. The folder is looked at again here, whatever the
// page saw: what is done follows what is there now.
func (s *Server) handleNewProject(w http.ResponseWriter, r *http.Request) {
	var req NewRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.opts.Kit == nil {
		writeError(w, http.StatusInternalServerError, "this awkit cannot set a project up: it was started without the kit's files")
		return
	}
	// One at a time: two at once in one folder would both write it.
	s.newMu.Lock()
	defer s.newMu.Unlock()

	view := s.inspectFolder(req.Path)
	if view.Refused != "" {
		errorWithCode(w, http.StatusConflict, view.Refused, view.Problem)
		return
	}
	root := view.Path
	result := NewResult{Warnings: []string{}}
	if !view.Ready {
		preset := ""
		var extra []string
		branches := install.Branches{}
		if view.Branches != nil {
			branches = install.Branches{Integration: view.Branches.Integration, Release: view.Branches.Release}
		}
		if !view.AWK {
			if err := checkNew(&req, view); err != nil {
				errorWithCode(w, http.StatusUnprocessableEntity, "invalid", err.Error())
				return
			}
			if !view.Exists {
				if err := os.Mkdir(root, 0o755); err != nil {
					errorWithCode(w, http.StatusConflict, "parent", fmt.Sprintf("%s cannot be made: %v", root, err))
					return
				}
			}
			preset = req.Preset
			installed, err := install.Install(s.opts.Kit, root, install.Options{
				Preset: req.Preset, ProjectName: req.Name, Branches: install.Branches{Integration: req.Integration, Release: req.Release}, Worker: req.Implementer,
				Answers: install.Answers{Contract: req.Contract, Decided: req.Decided},
				CI:      generate.CISync, Scaffold: req.Skeleton,
			})
			if err != nil {
				errorWithCode(w, http.StatusInternalServerError, "install", "AWK's files could not be written: "+err.Error())
				return
			}
			result.Wrote = true
			// git is set up for the branches the configuration names, as
			// it was written: what a run will work from.
			written, err := config.Load(root)
			if err != nil {
				errorWithCode(w, http.StatusInternalServerError, "install", "the configuration just written cannot be read: "+err.Error())
				return
			}
			branches = install.Branches{Integration: written.Git.IntegrationBranch, Release: written.Git.ReleaseBranch}
			if sr := installed.ScaffoldResult; sr != nil {
				extra = sr.Created
				for i, file := range sr.Failed {
					result.Warnings = append(result.Warnings, fmt.Sprintf("a file of the skeleton was not written: %s: %v", file, sr.Errors[i]))
				}
			}
			if installed.ScaffoldError != nil && (installed.ScaffoldResult == nil || len(installed.ScaffoldResult.Failed) == 0) {
				result.Warnings = append(result.Warnings, "the skeleton was not written: "+installed.ScaffoldError.Error())
			}
			if installed.GenerateError != nil {
				result.Warnings = append(result.Warnings, "CLAUDE.md, AGENTS.md and the CI workflows were not written: "+installed.GenerateError.Error())
			}
			result.Warnings = append(result.Warnings, installed.GenerateWarnings...)
		}
		paths := install.AWKPaths(s.opts.Kit, root, preset, extra)
		if view.AWK && (view.Git == nil || !view.Git.Commit) {
			// Set up by `awkit init`, its skeleton too, before any commit:
			// all of it is AWK's. In a repository with commits, the files
			// at a skeleton's paths are the person's.
			paths = s.awkFiles(root, view.Defaults.Name)
		}
		setup, err := install.SetUpGit(root, branches, paths)
		if err != nil {
			code := "git"
			if errors.Is(err, install.ErrGitIdentity) {
				code = "identity"
			}
			message := err.Error()
			if result.Wrote {
				message = "AWK's files are written; git could not take them: " + message
			}
			errorWithCode(w, http.StatusConflict, code, message)
			return
		}
		result.Git = setup
		if setup.Stayed != "" {
			result.Warnings = append(result.Warnings, setup.Stayed+". What the settings page changes reaches the folder on the integration branch only: the project's pages offer the switch.")
		}
	}
	project, err := s.AddProject(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result.Project = project
	writeJSON(w, http.StatusOK, result)
}

// ConnectView is where a project is with GitHub: its origin, and the last
// connection the page started.
type ConnectView struct {
	Origin      string          `json:"origin"`
	Repo        string          `json:"repo"`
	Integration string          `json:"integration"`
	Release     string          `json:"release"`
	Record      *connect.Record `json:"record"`
}

// The state of a connection whose process is gone without saying it ended.
const connectStopped = "stopped"

// connectOf returns where the last connection of the project is; nil when
// there was none. One that said it was working, and whose process is gone,
// is said to have stopped.
func (s *Server) connectOf(root string) *connect.Record {
	record, err := connect.ReadRecord(root)
	if err != nil {
		return nil
	}
	if record.State == connect.Working && !s.opts.Alive(record.PID, record.Started) {
		if last, err := connect.ReadRecord(root); err == nil && last.State != connect.Working {
			return last
		}
		record.State, record.Why = connectStopped, "stopped"
		record.Error = "the process that put the project on GitHub is gone (it was stopped, or the computer was): try again to go on"
	}
	return record
}

func (s *Server) handleConnectView(w http.ResponseWriter, r *http.Request, root string) {
	view := ConnectView{Record: s.connectOf(root)}
	view.Origin, _ = gitAt(root, "config", "--get", "remote.origin.url")
	view.Repo = connect.RepoOf(view.Origin)
	if cfg, err := config.Load(root); err == nil {
		view.Integration, view.Release = cfg.Git.IntegrationBranch, cfg.Git.ReleaseBranch
	}
	writeJSON(w, http.StatusOK, view)
}

// handleConnect starts `awkit connect` for a project. Making a repository on
// GitHub is done only when the person said so on the page: confirm names
// the repository, as the page showed it.
func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Create  string `json:"create"`
		Confirm string `json:"confirm"`
		Remote  string `json:"remote"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if record := s.connectOf(root); record != nil && record.State == connect.Working {
		errorWithCode(w, http.StatusConflict, "busy", "the project is being put on GitHub already")
		return
	}
	args := []string{"connect"}
	switch {
	case body.Create != "" && body.Remote != "":
		errorWithCode(w, http.StatusBadRequest, "invalid", "make a repository or take one you have, not both")
		return
	case body.Create != "":
		if err := connect.CheckRepo(body.Create); err != nil {
			errorWithCode(w, http.StatusBadRequest, "invalid", err.Error())
			return
		}
		if body.Confirm != body.Create {
			errorWithCode(w, http.StatusBadRequest, "confirm", "a repository is made on GitHub only when you confirm it by its name")
			return
		}
		args = append(args, "--create", body.Create)
	case body.Remote != "":
		if err := connect.CheckRemote(body.Remote); err != nil {
			errorWithCode(w, http.StatusBadRequest, "invalid", err.Error())
			return
		}
		args = append(args, "--remote", body.Remote)
	}
	args = append(args, "--state-root", root)
	// A record from a connection before is not this one's: the page waits
	// for the new process to write its own.
	_ = os.Remove(filepath.Join(connect.Dir(root), connect.RecordFile))
	log := filepath.Join(connect.Dir(root), connect.LogFile)
	pid, err := s.opts.Spawn(root, args, log)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "putting the project on GitHub cannot be started: "+err.Error())
		return
	}
	startingRecord(root, pid, s.opts.Now())
	w.WriteHeader(http.StatusAccepted)
}

// startingRecord says a connection started, by the pid of its process,
// until the process writes a record of its own: one that ends before it
// writes is then said to have stopped, not to be starting for ever. The
// process's record is put in place whole (renamed over this one); one it
// wrote already is not written over.
func startingRecord(root string, pid int, now time.Time) {
	record := &connect.Record{PID: pid, State: connect.Working, Step: "check", Started: now, Updated: now,
		Pushed: []string{}, Already: []string{}, Differ: []string{}, Lines: []string{}}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(connect.Dir(root), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(connect.Dir(root), connect.RecordFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = file.Write(data)
	_ = file.Close()
}
