// Package connect puts a project on GitHub: it makes a private repository
// with the gh of this computer, or takes one the person has, as the project's
// origin, and pushes the release and the integration branches there. `awkit
// connect` does it; the workbench starts that command in a process of its own
// and follows the record it writes.
//
// It can be done again. A repository made already is not made again, a
// branch origin has is not pushed again, and a branch origin has otherwise
// than here is left as it is and said: nothing is pushed by force, and no
// other branch is pushed.
package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/install"
	"github.com/silver2dream/ai-workflow-kit/internal/landing"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Record is where a connection of a project to GitHub is: `awkit connect`
// writes it as it goes, the workbench follows it.
type Record struct {
	PID int `json:"pid"`
	// State is working, done or failed.
	State string `json:"state"`
	// Step is where it is: check, create, remote, push <branch>, done.
	Step string `json:"step"`
	// Why names, for a page, how it stopped when it failed:
	//
	//	repo      the folder is no git repository with a commit
	//	config    the configuration cannot be read
	//	branch    a branch to push is neither here nor on origin
	//	origin    origin is another repository than the one asked for
	//	no-origin there is no origin, and none was asked for
	//	gh        gh is not on this computer
	//	login     gh is not logged in
	//	exists    the repository to make is on GitHub already
	//	create    gh could not make it
	//	auth      git could not log in to push
	//	push      a push failed otherwise
	//	error     anything else
	Why   string `json:"why,omitempty"`
	Error string `json:"error,omitempty"`
	// Repo is the GitHub repository origin is (owner/name), when it is one;
	// URL is origin's address.
	Repo string `json:"repo,omitempty"`
	URL  string `json:"url,omitempty"`
	// Created says the repository was made by this connection.
	Created bool `json:"created,omitempty"`
	// Pushed are the branches pushed; Already the ones origin had as they
	// are here; Differ the ones origin has otherwise, left as they are.
	Pushed  []string  `json:"pushed"`
	Already []string  `json:"already"`
	Differ  []string  `json:"differ"`
	Lines   []string  `json:"lines"`
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
}

// The states of a connection.
const (
	Working = "working"
	Done    = "done"
	Failed  = "failed"
)

const maxLines = 40

// Say keeps a line of what the connection said.
func (r *Record) Say(line string) {
	r.Lines = append(r.Lines, line)
	if len(r.Lines) > maxLines {
		r.Lines = r.Lines[len(r.Lines)-maxLines:]
	}
}

// Dir is where a connection keeps its record and its log.
func Dir(root string) string { return layout.State(root, "connect") }

// RecordFile and LogFile are in Dir.
const (
	RecordFile = "connect.json"
	LogFile    = "connect.log"
)

// ReadRecord reads where the last connection is.
func ReadRecord(root string) (*Record, error) {
	data, err := os.ReadFile(filepath.Join(Dir(root), RecordFile))
	if err != nil {
		return nil, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

// WriteRecord writes where a connection is, whole.
func WriteRecord(root string, record *Record) error {
	record.Updated = time.Now()
	for _, list := range []*[]string{&record.Pushed, &record.Already, &record.Differ, &record.Lines} {
		if *list == nil {
			*list = []string{}
		}
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(Dir(root), RecordFile)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, file)
}

// Options are a connection asked for. Create and Remote are one or neither:
// neither pushes to the origin the project has.
type Options struct {
	Root string
	// Create is the private repository to make on GitHub (owner/name) and
	// take as origin.
	Create string
	// Remote is the address of a repository the person has, to take as
	// origin.
	Remote string
	// Run runs git and gh in the project; landing.Exec when nil.
	Run landing.Runner
	// Save is told the record each time it changes; Say each line said.
	Save func(*Record)
	Say  func(string)
}

var (
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	remotePrefix = []string{"https://", "ssh://", "git@", "file://"}
)

// CheckRepo says whether name is a GitHub repository's owner/name.
func CheckRepo(name string) error {
	if !repoPattern.MatchString(name) || strings.HasSuffix(name, ".git") || strings.Contains(name, "..") {
		return fmt.Errorf("%q is not a GitHub repository's owner/name (letters, digits, - . _; like octocat/my-game)", name)
	}
	return nil
}

// CheckRemote says whether url can be taken as an address of a repository:
// https://, ssh://, git@host:owner/name, or file:// for one on this
// computer.
func CheckRemote(url string) error {
	if strings.ContainsAny(url, " \t\r\n") {
		return fmt.Errorf("%q is not a repository's address: it has a space in it", url)
	}
	for _, prefix := range remotePrefix {
		if strings.HasPrefix(url, prefix) && len(url) > len(prefix) {
			return nil
		}
	}
	return fmt.Errorf("%q is not a repository's address: give the one GitHub shows under Code (https://github.com/owner/name.git or git@github.com:owner/name.git)", url)
}

// RepoOf returns the GitHub repository (owner/name) an address names, or ""
// when it names none.
func RepoOf(url string) string {
	rest := ""
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "ssh://git@github.com/", "git@github.com:", "https://www.github.com/"} {
		if strings.HasPrefix(strings.ToLower(url), prefix) {
			rest = url[len(prefix):]
			break
		}
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if CheckRepo(rest) != nil {
		return ""
	}
	return rest
}

// failure is how a connection stopped.
type failure struct {
	why string
	err error
}

func (f *failure) Error() string { return f.err.Error() }

func fail(why string, format string, args ...any) error {
	return &failure{why: why, err: fmt.Errorf(format, args...)}
}

// Connect connects the project, saying where it is as it goes, and returns
// the record it ends with.
func Connect(ctx context.Context, opts Options) *Record {
	if opts.Run == nil {
		opts.Run = landing.Exec
	}
	record := &Record{PID: os.Getpid(), State: Working, Step: "check", Started: time.Now()}
	save := func() {
		if opts.Save != nil {
			opts.Save(record)
		}
	}
	say := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		record.Say(line)
		if opts.Say != nil {
			opts.Say(line)
		}
		save()
	}
	save()

	err := connect(ctx, opts, record, say, func(step string) {
		record.Step = step
		save()
	})
	if err != nil {
		record.State, record.Why, record.Error = Failed, "error", err.Error()
		if f, ok := errors.AsType[*failure](err); ok {
			record.Why = f.why
		}
		save()
		return record
	}
	record.State, record.Step = Done, "done"
	save()
	return record
}

func connect(ctx context.Context, opts Options, record *Record, say func(string, ...any), step func(string)) error {
	root := opts.Root
	run := func(name string, args ...string) (string, error) {
		out, err := opts.Run(ctx, root, name, args...)
		return strings.TrimSpace(out), err
	}
	git := func(args ...string) (string, error) { return run("git", args...) }

	switch {
	case opts.Create != "" && opts.Remote != "":
		return fail("error", "make a repository or take one the project has, not both")
	case opts.Create != "":
		if err := CheckRepo(opts.Create); err != nil {
			return fail("error", "%v", err)
		}
	case opts.Remote != "":
		if err := CheckRemote(opts.Remote); err != nil {
			return fail("error", "%v", err)
		}
	}

	// check: a repository with a commit, its branches, its origin.
	if _, err := git("rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return fail("repo", "%s is not a git repository with a commit yet: set the project up first (the workbench's new project does it)", root)
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail("config", "the configuration cannot be read: %v", err)
	}
	var branches []string
	for _, b := range []string{cfg.Git.ReleaseBranch, cfg.Git.IntegrationBranch} {
		if b == "" || slices.Contains(branches, b) {
			continue
		}
		if err := install.CheckBranch(b); err != nil {
			return fail("config", "%s: %v", layout.ConfigFile, err)
		}
		branches = append(branches, b)
	}
	if len(branches) == 0 {
		return fail("config", "%s names no branch (git.release_branch, git.integration_branch)", layout.ConfigFile)
	}
	// origin as the project names it: `git remote get-url` gives it as git
	// rewrites it (url.<base>.insteadOf).
	origin, _ := git("config", "--get", "remote.origin.url")
	record.URL, record.Repo = origin, RepoOf(origin)
	release := branches[0]
	_, releaseErr := git("rev-parse", "--verify", "--quiet", "refs/heads/"+release)
	// A repository made now has no branch: the release branch is pushed
	// from here (and the integration branch made from it, when need be).
	if opts.Create != "" && origin == "" && releaseErr != nil {
		return fail("branch", "there is no %s here to push: the project's first commit is on it (the workbench's new project makes it)", release)
	}

	switch {
	case opts.Create != "" && origin != "":
		if !strings.EqualFold(record.Repo, opts.Create) {
			return fail("origin", "the project's origin is %s already, not %s: connect without making a repository to push there", origin, opts.Create)
		}
		say("origin is %s already: it is not made again", opts.Create)
	case opts.Remote != "" && origin != "":
		if !sameRemote(origin, opts.Remote) {
			return fail("origin", "the project's origin is %s already, not %s", origin, opts.Remote)
		}
		say("origin is %s already", origin)
	case opts.Create == "" && opts.Remote == "" && origin == "":
		return fail("no-origin", "the project has no origin: make a repository for it (--create owner/name) or name one it has (--remote <url>)")
	}

	// create, or remote.
	switch {
	case opts.Create != "" && origin == "":
		step("create")
		if _, err := run("gh", "--version"); err != nil {
			return fail("gh", "gh is not on this computer: install it (https://cli.github.com) and log in (gh auth login)")
		}
		login, err := run("gh", "api", "user", "--jq", ".login")
		if err != nil || login == "" {
			return fail("login", "gh is not logged in to GitHub: run gh auth login in a terminal, then try again")
		}
		if out, err := run("gh", "repo", "view", opts.Create, "--json", "nameWithOwner", "--jq", ".nameWithOwner"); err == nil {
			return fail("exists", "%s is on GitHub already: name another repository, or take that one as the project's (--remote) if it is this project's", out)
		} else if !notFound(err) {
			return fail("create", "GitHub could not be asked whether %s is there: %v", opts.Create, err)
		}
		out, err := run("gh", "repo", "create", opts.Create, "--private", "--source", ".", "--remote", "origin")
		if out != "" {
			say("%s", out)
		}
		if err != nil {
			return fail("create", "gh could not make %s: %v", opts.Create, err)
		}
		record.Created = true
		origin, err = git("config", "--get", "remote.origin.url")
		if err != nil || origin == "" {
			return fail("create", "%s was made on GitHub, but gh did not take it as origin: take it with --remote <its address>", opts.Create)
		}
		record.URL, record.Repo = origin, RepoOf(origin)
		say("made %s (private), origin is %s", opts.Create, origin)
	case opts.Remote != "" && origin == "":
		step("remote")
		if _, err := git("remote", "add", "origin", opts.Remote); err != nil {
			return fail("error", "origin cannot be set to %s: %v", opts.Remote, err)
		}
		origin = opts.Remote
		record.URL, record.Repo = origin, RepoOf(origin)
		say("origin is %s", origin)
	}

	// push: what origin does not have.
	heads, err := git("ls-remote", "--heads", "origin")
	if err != nil {
		return pushFailure("origin cannot be reached", err)
	}
	there := map[string]string{}
	for line := range strings.SplitSeq(strings.ReplaceAll(heads, "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			there[strings.TrimPrefix(fields[1], "refs/heads/")] = fields[0]
		}
	}
	for _, branch := range branches {
		here, err := git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
		theirs, onOrigin := there[branch]
		switch {
		case err != nil && onOrigin:
			say("origin has %s, this folder does not: left as it is", branch)
			record.Already = append(record.Already, branch)
			continue
		case err != nil && branch != release && releaseErr == nil:
			// The integration branch, nowhere yet: made from the release
			// branch, as a project set up by the workbench has it.
			if _, err := git("branch", "--quiet", branch, "refs/heads/"+release); err != nil {
				return fail("branch", "%s cannot be made from %s: %v", branch, release, err)
			}
			say("made %s from %s", branch, release)
		case err != nil:
			return fail("branch", "there is no %s here or on origin: make it (git branch %s) and try again", branch, branch)
		case onOrigin && theirs == here:
			say("origin has %s as it is here", branch)
			record.Already = append(record.Already, branch)
			continue
		case onOrigin:
			say("origin has %s, not as it is here: left as it is", branch)
			record.Differ = append(record.Differ, branch)
			continue
		}
		step("push " + branch)
		out, err := git("push", "--quiet", "-u", "origin", "refs/heads/"+branch+":refs/heads/"+branch)
		if out != "" {
			say("%s", out)
		}
		if err != nil {
			return pushFailure("pushing "+branch+" failed", err)
		}
		// git push -u with a full refspec sets the upstream as it does for
		// a branch's name.
		record.Pushed = append(record.Pushed, branch)
		say("pushed %s", branch)
	}
	return nil
}

// pushFailure says why git could not talk to origin: a login it has not, or
// something else.
func pushFailure(what string, err error) error {
	text := strings.ToLower(err.Error())
	for _, sign := range []string{"terminal prompts disabled", "authentication failed", "could not read username", "permission denied", "403"} {
		if strings.Contains(text, sign) {
			return fail("auth", "%s: git could not log in to GitHub (%v). Let it use gh's login once (gh auth setup-git in a terminal), then try again", what, err)
		}
	}
	return fail("push", "%s: %v", what, err)
}

// notFound says whether gh said a repository is not there.
func notFound(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "could not resolve to a repository") || strings.Contains(text, "not found")
}

// sameRemote says whether two addresses name one repository: the same
// GitHub repository, or the same address.
func sameRemote(a, b string) bool {
	if ra, rb := RepoOf(a), RepoOf(b); ra != "" || rb != "" {
		return strings.EqualFold(ra, rb)
	}
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}
