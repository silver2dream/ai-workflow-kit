package workbench

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
)

// A process that is gone changes no file, and changes what the server says:
// a meeting whose process is gone has stopped, a call whose process is gone
// was lost. The stream tells the page, so that every place that shows it
// asks again: the side bar, the list of plans and the plan's page say the
// same.
func TestStream_AProcessThatIsGone(t *testing.T) {
	s, root, base := added(t, nil)
	var mu sync.Mutex
	gone := map[int]bool{}
	s.opts.Alive = func(pid int, _ time.Time) bool {
		mu.Lock()
		defer mu.Unlock()
		return !gone[pid]
	}
	end := func(pid int) {
		mu.Lock()
		gone[pid] = true
		mu.Unlock()
	}

	const plan = "20261208-three-js"
	planDir := filepath.Join(root, filepath.FromSlash(council.PlansDir), plan)
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planDir, "brief.md"), []byte("A tennis game, played online.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := council.StateDir(root, plan)
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, council.LiveFile), []byte(`{"pid":777,"state":"meeting","topics":8}`), 0o644); err != nil {
		t.Fatal(err)
	}
	day := filepath.Join(calls.Dir(root), time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(day, "170919-888.jsonl"), []byte(`{"v":1,"kind":"start","id":"x","at":"2026-12-14T10:09:19Z","by":{"command":"plan","pid":888}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The page asks the server the stream is of.
	get := func(target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Host = fmt.Sprintf("127.0.0.1:%d", s.port)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: s.Token()})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	stateOf := func() string {
		plans := decode[struct{ Plans []PlanView }](t, get(base+"/plans")).Plans
		if len(plans) != 1 || plans[0].Meeting == nil {
			t.Fatalf("plans = %+v", plans)
		}
		return plans[0].Meeting.State
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	s.port = srv.Listener.Addr().(*net.TCPAddr).Port
	if got := stateOf(); got != council.LiveMeeting {
		t.Fatalf("a meeting whose process is there: %s", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+base+"/stream", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: s.Token()})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	next := func() string {
		for lines.Scan() {
			if line := lines.Text(); strings.HasPrefix(line, "data: ") {
				return line
			}
		}
		t.Fatalf("the stream ended: %v", lines.Err())
		return ""
	}

	// The meeting's process goes, and writes nothing as it goes.
	end(777)
	if got := next(); got != `data: {"areas":["meeting"]}` {
		t.Errorf("a meeting whose process went: %s", got)
	}
	if got := stateOf(); got != meetingStopped {
		t.Errorf("the list says the meeting is %s; its page says %s", got, meetingStopped)
	}
	detail := decode[PlanDetail](t, get(base+"/plans/"+plan))
	if detail.Meeting == nil || detail.Meeting.State != meetingStopped {
		t.Errorf("the plan's page: %+v", detail.Meeting)
	}

	// The process that made a call goes: the call was lost.
	end(888)
	if got := next(); got != `data: {"areas":["calls"]}` {
		t.Errorf("the process of a call went: %s", got)
	}
}
