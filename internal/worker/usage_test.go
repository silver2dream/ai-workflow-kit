package worker

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

func writeLog(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "issue-1.worker.log")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	return path
}

func TestScanUsageFromLog_ClaudeResultEvent(t *testing.T) {
	log := `starting worker...
{"type":"system","subtype":"init"}
{"type":"result","subtype":"success","total_cost_usd":0.1234,"usage":{"input_tokens":1500,"output_tokens":800}}
done
`
	got := ScanUsageFromLog(writeLog(t, log))
	if got.CostUSD != 0.1234 {
		t.Errorf("CostUSD = %v, want 0.1234", got.CostUSD)
	}
	if got.TokensIn != 1500 || got.TokensOut != 800 {
		t.Errorf("tokens = %d/%d, want 1500/800", got.TokensIn, got.TokensOut)
	}
}

func TestScanUsageFromLog_NestedUsageAndLastWins(t *testing.T) {
	// Codex-style: usage nested inside a wrapper object, cumulative reports —
	// the last one wins.
	log := `{"type":"turn.completed","info":{"usage":{"input_tokens":100,"output_tokens":50}}}
{"type":"turn.completed","info":{"usage":{"input_tokens":300,"output_tokens":120}}}
`
	got := ScanUsageFromLog(writeLog(t, log))
	if got.TokensIn != 300 || got.TokensOut != 120 {
		t.Errorf("tokens = %d/%d, want last-reported 300/120", got.TokensIn, got.TokensOut)
	}
}

func TestScanUsageFromLog_PlainTextLogYieldsZero(t *testing.T) {
	log := "worker started\nrunning go test ./...\nok\n"
	got := ScanUsageFromLog(writeLog(t, log))
	if got != (LogUsage{}) {
		t.Errorf("expected zero usage for plain text log, got %+v", got)
	}
}

func TestScanUsageFromLog_MissingFileYieldsZero(t *testing.T) {
	got := ScanUsageFromLog(filepath.Join(t.TempDir(), "nope.log"))
	if got != (LogUsage{}) {
		t.Errorf("expected zero usage for missing file, got %+v", got)
	}
}

func TestScanUsageFromLog_MalformedJSONIgnored(t *testing.T) {
	log := `{not json at all
{"type":"result","total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":5}}
`
	got := ScanUsageFromLog(writeLog(t, log))
	if got.CostUSD != 0.5 || got.TokensIn != 10 {
		t.Errorf("expected malformed lines skipped, got %+v", got)
	}
}

// Codex's turn.completed carries its usage; an attempt reads only what it
// appended to its log, and a dispatch's attempts add up.
func TestScanUsageFromLogSince_AnAttemptsOwnLines(t *testing.T) {
	earlier := `{"type":"turn.completed","usage":{"input_tokens":900,"cached_input_tokens":800,"output_tokens":90}}` + "\n"
	path := writeLog(t, earlier)
	from := logSize(path)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"thread.started"}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":613166,"cached_input_tokens":560768,"output_tokens":2447,"reasoning_output_tokens":236}}` + "\n")
	f.Close()
	got := ScanUsageFromLogSince(path, from)
	if got.TokensIn != 613166 || got.TokensOut != 2447 || got.CostUSD != 0 {
		t.Errorf("this attempt's usage: %+v", got)
	}
	// An attempt that wrote no report reads none, not the one before it.
	if got := ScanUsageFromLogSince(path, logSize(path)); got != (LogUsage{}) {
		t.Errorf("an attempt with no report: %+v", got)
	}
	if got := ScanUsageFromLog(path); got.TokensIn != 613166 {
		t.Errorf("the whole log, the last report: %+v", got)
	}
	if logSize(filepath.Join(t.TempDir(), "none.log")) != 0 {
		t.Error("a log that is not there has a size")
	}
	total := LogUsage{TokensIn: 1, TokensOut: 2, CostUSD: 0.5}
	total.Add(LogUsage{TokensIn: 10, TokensOut: 20, CostUSD: 0.25})
	if total != (LogUsage{TokensIn: 11, TokensOut: 22, CostUSD: 0.75}) {
		t.Errorf("added: %+v", total)
	}
}

// The result keeps what the backend's attempts reported; with none, what the
// worker log has.
func TestWriteIssueResult_TheUsage(t *testing.T) {
	root := t.TempDir()
	reported := LogUsage{TokensIn: 613166, TokensOut: 2447}
	if err := writeIssueResult(t.Context(), root, issueResultContext{IssueID: 7, Status: "success", Usage: reported}); err != nil {
		t.Fatal(err)
	}
	r, err := LoadResult(root, 7)
	if err != nil || r.Metrics.TokensIn != 613166 || r.Metrics.TokensOut != 2447 || r.Metrics.CostUSD != 0 {
		t.Fatalf("result: %+v, %v", r, err)
	}
	logPath := layout.WorkerLog(root, 8)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(logPath, []byte(`{"type":"result","total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":5}}`+"\n"), 0o644)
	if err := writeIssueResult(t.Context(), root, issueResultContext{IssueID: 8, Status: "success"}); err != nil {
		t.Fatal(err)
	}
	if r, _ := LoadResult(root, 8); r.Metrics.CostUSD != 0.5 || r.Metrics.TokensIn != 10 {
		t.Errorf("from the worker log: %+v", r.Metrics)
	}
}
