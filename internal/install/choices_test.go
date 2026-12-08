package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestDefaultWorker(t *testing.T) {
	for _, c := range []struct {
		have []string
		want string
	}{
		{[]string{"codex", "claude"}, WorkerCodex},
		{[]string{"claude"}, WorkerClaudeCode},
		{nil, WorkerCodex},
	} {
		look := func(p string) (string, error) {
			if slices.Contains(c.have, p) {
				return p, nil
			}
			return "", exec.ErrNotFound
		}
		if got := DefaultWorker(look); got != c.want {
			t.Errorf("with %v: %s, want %s", c.have, got, c.want)
		}
	}
}

func TestSkeletonFits(t *testing.T) {
	empty, taken := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(taken, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !SkeletonFits(empty, PresetGodotGo) || SkeletonFits(taken, PresetGodotGo) || SkeletonFits(empty, PresetGeneric) {
		t.Error("an empty godot-go project has room; one with a backend folder, and a generic one, have not")
	}
}

func TestCheckDecided(t *testing.T) {
	if err := CheckDecided(PresetGodotGo, map[string]string{"backend": "x", "frontend": "y"}); err != nil {
		t.Errorf("the preset's repos: %v", err)
	}
	err := CheckDecided(PresetGodotGo, map[string]string{"server": "x", "backend": "y"})
	var unknown *UnknownRepoError
	if !errors.As(err, &unknown) || unknown.Repo != "server" || unknown.Preset != PresetGodotGo || !slices.Equal(unknown.Has, []string{"backend", "frontend"}) {
		t.Errorf("a repo the preset has not: %v", err)
	}
}

func TestCheckPresetAndName(t *testing.T) {
	if CheckPreset(PresetGeneric) != nil || CheckPreset(PresetGodotGo) != nil || CheckPreset("unity") == nil || CheckPreset("") == nil {
		t.Error("CheckPreset")
	}
	for name, ok := range map[string]bool{"Tennis Arena": true, "網球": true, "": false, "  ": false, "a/b": false, "a$b": false, "a`b": false, "a;b": false} {
		if err := CheckProjectName(name); (err == nil) != ok {
			t.Errorf("CheckProjectName(%q) = %v", name, err)
		}
	}
}

func TestCheckBranch(t *testing.T) {
	for name, ok := range map[string]bool{
		"main": true, "develop": true, "release/1.0": true, "feat/a_b-c": true,
		"": false, "-f": false, "a..b": false, "a//b": false, "a/": false, "a.": false, "a.lock": false, "a/.b": false, "a b": false, "a~1": false, "a:b": false, ".a": false,
	} {
		if err := CheckBranch(name); (err == nil) != ok {
			t.Errorf("CheckBranch(%q) = %v", name, err)
		}
	}
}
