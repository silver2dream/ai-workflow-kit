package workbench

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/landing"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Where the project's working tree is, against its integration branch. What
// the settings page changes goes to the integration branch through a pull
// request, and reaches the working tree only when the tree is on that branch
// (settings apply). A meeting, a run and the settings page read the working
// tree: a project whose tree is on another branch, the release branch say,
// meets with a roster the page no longer shows. The page says so, and brings
// the tree to the integration branch when the person asks.

// TreeView is where the working tree is.
type TreeView struct {
	// Branch is the branch the working tree is on; empty when it is on none.
	Branch      string `json:"branch"`
	Integration string `json:"integration"`
	// Known says there is an integration branch to compare with, here or on
	// origin; what follows is nothing without one.
	Known bool `json:"known"`
	// Origin says origin has the integration branch, as git last fetched it.
	// Behind is how many of its commits the working tree lacks; Ahead, how
	// many of the working tree's it lacks.
	Origin bool `json:"origin"`
	Behind int  `json:"behind"`
	Ahead  int  `json:"ahead"`
	// Settings are the settings files that are not here as the integration
	// branch has them.
	Settings []string `json:"settings"`
	// Busy is what holds the tree where it is: a run, a meeting, an
	// approval or a change of the settings.
	Busy *Busy `json:"busy,omitempty"`
}

// treeOf says where the working tree of the project at root is. It asks git
// what it knows and does not fetch.
func (s *Server) treeOf(ctx context.Context, root string) (*TreeView, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	integration := cfg.Git.IntegrationBranch
	git := func(args ...string) (string, error) {
		out, err := landing.Exec(ctx, root, "git", args...)
		return strings.TrimSpace(out), err
	}
	view := &TreeView{Integration: integration, Settings: []string{}, Busy: s.busy(root)}
	view.Branch, _ = git("branch", "--show-current")
	ref := integration
	if _, err := git("rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+integration); err == nil {
		view.Origin, ref = true, "origin/"+integration
	} else if _, err := git("rev-parse", "--verify", "--quiet", "refs/heads/"+integration); err != nil {
		// No integration branch here or on origin: nothing to compare with.
		return view, nil
	}
	view.Known = true
	if count, err := git("rev-list", "--count", "HEAD.."+ref); err == nil {
		view.Behind, _ = strconv.Atoi(count)
	}
	if count, err := git("rev-list", "--count", ref+"..HEAD"); err == nil {
		view.Ahead, _ = strconv.Atoi(count)
	}
	for _, file := range []string{layout.RosterFile, layout.ConfigFile} {
		there, err := git("show", ref+":"+file)
		if err != nil {
			continue
		}
		here, err := readText(layout.In(root, file))
		if err != nil || !sameText(here, there) {
			view.Settings = append(view.Settings, file)
		}
	}
	return view, nil
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request, root string) {
	view, err := s.treeOf(r.Context(), root)
	if err != nil {
		writeError(w, http.StatusConflict, "where the project's working tree is cannot be told: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleSyncTree brings the working tree to the integration branch as origin
// has it: the branch is checked out, and moved forward to origin's. Nothing
// of the person's is lost or taken out of the folder: a branch with commits
// the integration branch lacks is not switched from, git refuses to switch
// over a change of theirs the switch would overwrite, and the branch is only
// moved forward. Plans that may go on keep the roster they began with
// (council.KeepRosters).
func (s *Server) handleSyncTree(w http.ResponseWriter, r *http.Request, root string) {
	if busy := s.busy(root); busy != nil {
		message := map[string]string{
			"run":      "a run is going in this project: stop it before the working tree changes branch",
			"meeting":  "the meeting of plan " + busy.Plan + " is going on: pause it before the working tree changes branch",
			"approval": "plan " + busy.Plan + " is being approved",
			"settings": "a change of the settings is on its way",
		}[busy.Kind]
		errorWithCode(w, http.StatusConflict, "busy", message)
		return
	}
	cfg, err := config.Load(root)
	if err != nil {
		writeError(w, http.StatusConflict, "the project's configuration cannot be read: "+err.Error())
		return
	}
	integration := cfg.Git.IntegrationBranch
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	git := func(args ...string) (string, error) {
		out, err := landing.Exec(ctx, root, "git", args...)
		return strings.TrimSpace(out), err
	}
	if _, err := council.KeepRosters(root); err != nil {
		writeError(w, http.StatusInternalServerError, "the plans' rosters cannot be kept: "+err.Error())
		return
	}
	origin := false
	if out, err := git("remote"); err == nil && hasLine(out, "origin") {
		if _, err := git("fetch", "--quiet", "origin", integration); err != nil {
			if strings.Contains(err.Error(), "couldn't find remote ref") {
				errorWithCode(w, http.StatusConflict, "noorigin", "origin has no branch "+integration+": connect the project to GitHub first")
				return
			}
			errorWithCode(w, http.StatusBadGateway, "fetch", "origin cannot be reached: "+err.Error())
			return
		}
		_, err := git("rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+integration)
		origin = err == nil
	}
	if branch, _ := git("branch", "--show-current"); branch != integration {
		ref := integration
		if origin {
			ref = "origin/" + integration
		}
		if count, err := git("rev-list", "--count", ref+"..HEAD"); err == nil && count != "0" {
			on := branch
			if on == "" {
				on = "the commit checked out"
			}
			errorWithCode(w, http.StatusConflict, "ahead", fmt.Sprintf("%s has %s commits that %s lacks: on %s their files would go from the folder. Merge them into %s first, through a pull request",
				on, count, ref, integration, integration))
			return
		}
		if _, err := git("switch", "--quiet", integration); err != nil {
			errorWithCode(w, http.StatusConflict, "switch", "git did not switch to "+integration+": "+err.Error())
			return
		}
	}
	if origin {
		if _, err := git("merge", "--quiet", "--ff-only", "origin/"+integration); err != nil {
			errorWithCode(w, http.StatusConflict, "diverged", integration+" here has commits that are not on origin, and cannot be moved forward to it: "+err.Error())
			return
		}
	}
	view, err := s.treeOf(r.Context(), root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func hasLine(text, line string) bool {
	for got := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(got) == line {
			return true
		}
	}
	return false
}

func readText(file string) (string, error) {
	data, err := os.ReadFile(file)
	return string(data), err
}

// sameText compares two files as text: a checkout may have turned the line
// ends to CRLF, and what git shows was trimmed.
func sameText(a, b string) bool {
	norm := func(s string) []byte {
		return bytes.TrimSpace(bytes.ReplaceAll([]byte(s), []byte("\r\n"), []byte("\n")))
	}
	return bytes.Equal(norm(a), norm(b))
}
