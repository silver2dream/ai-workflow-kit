package status

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// ---------------------------------------------------------------------------
// readIntFile (status.go)
// ---------------------------------------------------------------------------

func TestReadIntFile_Valid(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "count.txt")
	os.WriteFile(f, []byte("42"), 0644)

	val, err := readIntFile(f)
	if err != nil {
		t.Fatalf("readIntFile: %v", err)
	}
	if val != 42 {
		t.Errorf("readIntFile = %d, want 42", val)
	}
}

func TestReadIntFile_NotFound(t *testing.T) {
	_, err := readIntFile("/nonexistent/count.txt")
	if err == nil {
		t.Error("readIntFile for missing file should return error")
	}
}

func TestReadIntFile_Empty(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "empty.txt")
	os.WriteFile(f, []byte(""), 0644)

	_, err := readIntFile(f)
	if err == nil {
		t.Error("readIntFile for empty file should return error")
	}
}

func TestReadIntFile_Invalid(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "bad.txt")
	os.WriteFile(f, []byte("notanumber"), 0644)

	_, err := readIntFile(f)
	if err == nil {
		t.Error("readIntFile for non-numeric file should return error")
	}
}

// ---------------------------------------------------------------------------
// parseIssueIDFromFilename (status.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// readSessionLog (status.go)
// ---------------------------------------------------------------------------

func TestReadSessionLog_Valid(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "session.log.json")

	log := rawSessionLog{
		SessionID: "session-123",
		Actions:   []SessionAction{{Type: "message"}},
	}
	data, _ := json.Marshal(log)
	os.WriteFile(f, data, 0644)

	result, err := readSessionLog(f)
	if err != nil {
		t.Fatalf("readSessionLog: %v", err)
	}
	if result.SessionID != "session-123" {
		t.Errorf("SessionID = %q, want 'session-123'", result.SessionID)
	}
	if len(result.Actions) != 1 {
		t.Errorf("Actions count = %d, want 1", len(result.Actions))
	}
}

func TestReadSessionLog_NotFound(t *testing.T) {
	_, err := readSessionLog("/nonexistent/session.json")
	if err == nil {
		t.Error("readSessionLog for missing file should return error")
	}
}

func TestReadSessionLog_NilActions_Initialized(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "session.json")
	// No Actions field in the JSON
	os.WriteFile(f, []byte(`{"session_id":"s1"}`), 0644)

	result, err := readSessionLog(f)
	if err != nil {
		t.Fatalf("readSessionLog: %v", err)
	}
	if result.Actions == nil {
		t.Error("Actions should be initialized to empty slice when nil in JSON")
	}
}

// ---------------------------------------------------------------------------
// collectConfigInfo (status.go)
// ---------------------------------------------------------------------------

func TestCollectConfigInfo_NoFile(t *testing.T) {
	dir := t.TempDir()
	info := collectConfigInfo(dir)
	// Should return empty ConfigInfo without error
	if len(info.RulesKit) != 0 || len(info.RulesCustom) != 0 {
		t.Errorf("collectConfigInfo(no file) should return empty info, got: %+v", info)
	}
}

func TestCollectConfigInfo_ValidYaml(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Dir(layout.Config(dir))
	os.MkdirAll(configDir, 0755)
	yaml := `rules:
  kit:
    - git-workflow
  custom:
    - backend-go
`
	os.WriteFile(layout.Config(dir), []byte(yaml), 0644)

	info := collectConfigInfo(dir)
	if len(info.RulesKit) != 1 || info.RulesKit[0] != "git-workflow" {
		t.Errorf("RulesKit = %v, want [git-workflow]", info.RulesKit)
	}
	if len(info.RulesCustom) != 1 || info.RulesCustom[0] != "backend-go" {
		t.Errorf("RulesCustom = %v, want [backend-go]", info.RulesCustom)
	}
}

func TestCollectConfigInfo_InvalidYaml(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Dir(layout.Config(dir))
	os.MkdirAll(configDir, 0755)
	os.WriteFile(layout.Config(dir), []byte("[invalid yaml"), 0644)

	info := collectConfigInfo(dir)
	// Should return empty ConfigInfo on parse error
	if len(info.RulesKit) != 0 {
		t.Errorf("collectConfigInfo(invalid yaml) should return empty info, got: %+v", info)
	}
}

// ---------------------------------------------------------------------------
// fileExists (status.go)
// ---------------------------------------------------------------------------

func TestFileExists_Status_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "test.txt")
	os.WriteFile(f, []byte("content"), 0644)
	if !fileExists(f) {
		t.Error("fileExists should return true for existing file")
	}
}

func TestFileExists_Status_Missing(t *testing.T) {
	if fileExists("/nonexistent/path/file.txt") {
		t.Error("fileExists should return false for missing file")
	}
}

// What is shown is what is in effect: a file that names no rules of the kit
// still gets the kit's.
func TestCollectConfigInfo_ShowsWhatIsInEffect(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Dir(layout.Config(dir))
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "rules:\n  custom: [mine]\n"
	if err := os.WriteFile(layout.Config(dir), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	info := collectConfigInfo(dir)

	want := ConfigInfo{RulesKit: []string{"git-workflow"}, RulesCustom: []string{"mine"}}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("collectConfigInfo = %+v, want %+v", info, want)
	}
}
