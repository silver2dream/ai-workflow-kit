package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/connect"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	projectsettings "github.com/silver2dream/ai-workflow-kit/internal/settings"
)

// area is a part of a project a page is told has changed, and where on disk
// it is.
type area struct {
	name string
	dir  string
	// skip are folders of dir that change without changing the area.
	skip []string
	// only, when set, are the names of the files that count, wherever they
	// are in dir; every other file, and every calls folder, is passed over.
	only []string
	// file, when set, is the one file of dir the area is: nothing else of
	// dir is looked at.
	file string
	// derived, when set, says what the server works out of the area that
	// its files do not say: whether the process a file names is still
	// there. A process that is gone changes no file; the area changes all
	// the same, so that every page asks again and shows what the server
	// says now, from the same functions the API answers with.
	derived func(s *Server, root string) string
}

// areas are what a stream watches. The tickets are on GitHub, not on disk:
// a page is told every ticketsEvery to ask again.
var areas = []area{
	// The run: its lock, its session, how many loops and failures, the
	// result of each ticket. Not its logs and events, which grow all the
	// time a run goes on.
	{name: "status", dir: layout.StateDir, skip: []string{"logs", "events", "council", "tmp", "settings", "engine", "connect", "calls"}},
	// The engine: its run file (its beat and the step it is on), its lanes,
	// its inbox and answers. Not what each of its agents was given, which
	// grows with every step.
	{name: "engine", dir: layout.StateDir + "/engine", skip: []string{"runs"}, derived: (*Server).runDerived},
	{name: "events", dir: layout.StateDir + "/events"},
	{name: "plans", dir: council.PlansDir},
	// A meeting that goes on: where it is, what was said, what the owner
	// said. Not every prompt and answer it keeps, which grow all the time.
	{name: "meeting", dir: layout.StateDir + "/council", only: []string{council.LiveFile, council.TranscriptFile, council.RecordFile, "owner.jsonl", "questions.json", council.ApprovalFile},
		derived: (*Server).meetingsDerived},
	// A change of the settings on its way to the integration branch.
	{name: "settings", dir: layout.StateDir + "/settings", only: []string{projectsettings.RecordFile}, derived: (*Server).applyDerived},
	// The project going on GitHub (awkit connect).
	{name: "connect", dir: layout.StateDir + "/connect", only: []string{connect.RecordFile}, derived: (*Server).connectDerived},
	// The record of model calls: a call that began or ended. Not what each
	// was asked and answered.
	{name: "calls", dir: layout.StateDir + "/calls", skip: []string{"bodies"}, derived: (*Server).callsDerived},
	// What the reviews taught: a new lesson, one held back, one decided on.
	{name: "lessons", dir: layout.StateDir, file: "lessons.json"},
}

const (
	ticketsEvery = 30 * time.Second
	pingEvery    = 15 * time.Second
	// maxWatched bounds how many files a look counts, so that a state
	// folder that has grown large does not make every second slow.
	maxWatched = 5000
)

// handleStream tells the page what changed in the project, as it changes:
// the page asks again for what it shows of it.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, root string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "this server cannot stream")
		return
	}
	// What the project is now is taken before the page hears it is
	// connected: a change it makes, or sees made, after that is a change.
	seen := map[string]string{}
	for _, a := range areas {
		seen[a.name] = s.look(root, a)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 2000\n\n")
	flusher.Flush()

	send := func(changed []string) {
		data, _ := json.Marshal(map[string][]string{"areas": changed})
		fmt.Fprintf(w, "event: change\ndata: %s\n\n", data)
		flusher.Flush()
	}
	poll := time.NewTicker(s.opts.Poll)
	tickets := time.NewTicker(ticketsEvery)
	ping := time.NewTicker(pingEvery)
	defer poll.Stop()
	defer tickets.Stop()
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-poll.C:
			var changed []string
			for _, a := range areas {
				if now := s.look(root, a); now != seen[a.name] {
					seen[a.name] = now
					changed = append(changed, a.name)
				}
			}
			if len(changed) > 0 {
				send(changed)
			}
		case <-tickets.C:
			send([]string{"tickets"})
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// look sums up an area as a page sees it: its files, and what the server
// works out of them.
func (s *Server) look(root string, a area) string {
	sum := fingerprint(root, a)
	if a.derived != nil {
		sum += "\x00" + a.derived(s, root)
	}
	return sum
}

// meetingsDerived is where each plan's meeting and approval are, as the API
// says: a meeting whose process is gone has stopped, though its file still
// says it is meeting.
func (s *Server) meetingsDerived(root string) string {
	var b strings.Builder
	for _, id := range planIDs(root) {
		if meeting := s.meetingOf(root, id); meeting != nil {
			fmt.Fprintf(&b, "%s m %s\n", id, meeting.State)
		}
		if approval := s.approvalOf(root, id); approval != nil {
			fmt.Fprintf(&b, "%s a %s\n", id, approval.State)
		}
	}
	return b.String()
}

// applyDerived is where the last change of the settings is, as the API says.
func (s *Server) applyDerived(root string) string {
	if record := s.applyOf(root); record != nil {
		return record.State
	}
	return ""
}

// connectDerived is where putting the project on GitHub is, as the API says.
func (s *Server) connectDerived(root string) string {
	if record := s.connectOf(root); record != nil {
		return record.State
	}
	return ""
}

// runDerived says whether the engine's run is going: its file stays when
// its process is gone, and it stops beating.
func (s *Server) runDerived(root string) string {
	run, found := engine.ReadRun(root)
	return fmt.Sprint(found && run.Alive(s.opts.Now()))
}

// callsDerived says which processes that keep a file of the record of model
// calls are there, of the files of the last two days: a call under way whose
// process is gone is lost, though its file still says it began. A process's
// file is named for the time it started and its id, in the folder of a day
// (package calls): it is that process if it ran then.
func (s *Server) callsDerived(root string) string {
	var b strings.Builder
	now := s.opts.Now()
	for _, day := range []time.Time{now.AddDate(0, 0, -1), now} {
		dir := filepath.Join(calls.Dir(root), day.Local().Format("2006-01-02"))
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".jsonl")
			if !ok {
				continue
			}
			clock, pid, ok := strings.Cut(name, "-")
			n, err := strconv.Atoi(pid)
			if !ok || err != nil {
				continue
			}
			// The process ran when its file's day began at the latest; at
			// the time its name says when that was the day it started.
			since, err := time.ParseInLocation("2006-01-02 150405", day.Local().Format("2006-01-02")+" "+clock, time.Local)
			if err != nil {
				since = time.Time{}
			}
			if s.opts.Alive(n, since) {
				fmt.Fprintf(&b, "%s\n", name)
			}
		}
	}
	return b.String()
}

// fingerprint sums up the files of an area: their names, sizes and times. It
// changes when a file is written, added or removed, and not when only a
// folder's time does.
func fingerprint(root string, a area) string {
	hash := sha256.New()
	base := filepath.Join(root, filepath.FromSlash(a.dir))
	if a.file != "" {
		if info, err := os.Stat(filepath.Join(base, a.file)); err == nil {
			fmt.Fprintf(hash, "%s\x00%d\x00%d\n", a.file, info.Size(), info.ModTime().UnixNano())
		}
		return hex.EncodeToString(hash.Sum(nil))
	}
	count := 0
	_ = filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != base && slices.Contains(a.skip, entry.Name()) && filepath.Dir(path) == base {
				return filepath.SkipDir
			}
			if len(a.only) > 0 && entry.Name() == "calls" {
				return filepath.SkipDir
			}
			// A folder changes when anything is made in it, a skipped folder
			// too: its files are what count.
			return nil
		}
		if len(a.only) > 0 && !slices.Contains(a.only, entry.Name()) {
			return nil
		}
		if count++; count > maxWatched {
			return filepath.SkipAll
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(base, path)
		fmt.Fprintf(hash, "%s\x00%d\x00%d\n", rel, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return hex.EncodeToString(hash.Sum(nil))
}
