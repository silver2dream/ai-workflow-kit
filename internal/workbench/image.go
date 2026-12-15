package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// The agent image of a project, built from the page
// (docs/developer/specs/setup-checks): `awkit image build`, in a process of
// its own as a run is, so that closing the page or the workbench does not
// end it. Whether the image is built is docker's to say, every time it is
// asked; what the page keeps is the process of the build it started, and
// what that build said.

// imageLog is where the build the page started writes what it says.
func imageLog(root string) string { return filepath.Join(layout.Logs(root), "workbench-image.log") }

// imageRecord is where the page keeps the process of the build it started.
func imageRecord(root string) string { return layout.State(root, "workbench-image.json") }

// imageBuild is the build the page started: its process, and when.
type imageBuild struct {
	PID     int       `json:"pid"`
	Started time.Time `json:"started_at"`
}

// ImageView is where the project's agent image is.
type ImageView struct {
	// Image is the image's name; empty when the configuration makes none
	// (Problem says why).
	Image string `json:"image"`
	// Containers says the agents run in containers: no run starts without
	// the image.
	Containers bool `json:"containers"`
	// Building says the build the page started goes on, since Started.
	Building bool       `json:"building"`
	Started  *time.Time `json:"started_at,omitempty"`
	// Built says docker has the image.
	Built bool `json:"built"`
	// Docker is what keeps docker from being asked; empty when it answers.
	Docker string `json:"docker,omitempty"`
	// Problem is why the configuration makes no image.
	Problem string `json:"problem,omitempty"`
	// Log says the build the page started last said something: its output
	// is the log named image.
	Log bool `json:"log"`
}

// imageBuilding is the build the page started, while its process goes on.
func (s *Server) imageBuilding(root string) (imageBuild, bool) {
	data, err := os.ReadFile(imageRecord(root))
	if err != nil {
		return imageBuild{}, false
	}
	var b imageBuild
	if json.Unmarshal(data, &b) != nil || b.PID <= 0 {
		return imageBuild{}, false
	}
	return b, s.opts.Alive(b.PID, b.Started)
}

// imageOf says where the project's image is.
func (s *Server) imageOf(ctx context.Context, root string) ImageView {
	var view ImageView
	if b, going := s.imageBuilding(root); going {
		view.Building, view.Started = true, &b.Started
	}
	if info, err := os.Stat(imageLog(root)); err == nil && info.Size() > 0 {
		view.Log = true
	}
	cfg, err := config.Load(root)
	if err != nil {
		view.Problem = err.Error()
		return view
	}
	view.Containers = cfg.InContainers()
	plan, err := container.PlanOf(root, cfg)
	if err != nil {
		view.Problem = err.Error()
		return view
	}
	view.Image = plan.Image
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	status := container.StatusOf(ctx, s.opts.Docker, root, plan)
	view.Docker, view.Built = status.Docker, status.Built
	return view
}

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request, root string) {
	writeJSON(w, http.StatusOK, s.imageOf(r.Context(), root))
}

// handleBuildImage starts `awkit image build` in the project. What keeps it
// from building (no docker, a configuration that makes no image) it says in
// its output.
func (s *Server) handleBuildImage(w http.ResponseWriter, r *http.Request, root string) {
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	if _, going := s.imageBuilding(root); going {
		writeError(w, http.StatusConflict, "the agent image is being built already")
		return
	}
	// What the last build said is not this one's.
	if err := os.Remove(imageLog(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	started := s.opts.Now()
	pid, err := s.opts.Spawn(root, []string{"image", "build"}, imageLog(root))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the image cannot be built: "+err.Error())
		return
	}
	data, err := json.Marshal(imageBuild{PID: pid, Started: started})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(imageRecord(root)), 0o755)
	}
	if err == nil {
		err = os.WriteFile(imageRecord(root), data, 0o644)
	}
	if err != nil {
		// A build the page cannot follow is not left going.
		_ = s.opts.Kill(pid)
		writeError(w, http.StatusInternalServerError, "the build cannot be followed: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleStopImage ends the build the page started, and the docker it runs.
func (s *Server) handleStopImage(w http.ResponseWriter, r *http.Request, root string) {
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	b, going := s.imageBuilding(root)
	if !going {
		writeError(w, http.StatusConflict, "no build of the agent image is going")
		return
	}
	if err := s.opts.Kill(b.PID); err != nil {
		writeError(w, http.StatusInternalServerError, "the build cannot be ended: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
}
