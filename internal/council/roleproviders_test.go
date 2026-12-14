package council

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Each role may be answered by another provider
// (docs/developer/specs/council-role-providers). A role on the roster's
// speaks as the roster does where it says nothing; one on another speaks as
// that one does: the roster's model and effort are another vendor's words.
func TestParseRoster_EachRoleItsOwnProvider(t *testing.T) {
	roster, err := ParseRoster([]byte(`model: opus
effort: high
roles:
  - {id: architect, decides: true, stance: s}
  - {id: owner, provider: claude, stance: s}
  - {id: security, provider: codex, effort: ultra, stance: s}
  - {id: business, provider: agy, stance: s}
  - {id: analyst, provider: cheap, plans: true, stance: s}
  - {id: writer, provider: " codex ", model: gpt-5.5, stance: s}
`))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Voice{
		"architect": {Provider: "claude", Model: "opus", Effort: "high"},
		"owner":     {Provider: "claude", Model: "opus", Effort: "high"},
		"security":  {Provider: "codex", Effort: "ultra"},
		"business":  {Provider: "agy"},
		"analyst":   {Provider: "cheap"},
		"writer":    {Provider: "codex", Model: "gpt-5.5"},
	} {
		want.Who = id
		if got := roster.Role(id).Voice(); got != want {
			t.Errorf("%s speaks with %+v, want %+v", id, got, want)
		}
	}
	if got := roster.Voice(); got != (Voice{Who: Moderator, Provider: "claude", Model: "opus", Effort: "high"}) {
		t.Errorf("the moderator speaks with %+v", got)
	}
	if got := roster.Providers(); !reflect.DeepEqual(got, []string{"claude", "codex", "agy", "cheap"}) {
		t.Errorf("providers %q", got)
	}
	who := roster.Who()
	if !reflect.DeepEqual(who["claude"], []string{"the moderator", "architect", "owner"}) || !reflect.DeepEqual(who["codex"], []string{"security", "writer"}) {
		t.Errorf("who: %v", who)
	}

	// The roster on another: a role on the Claude CLI that names no model
	// is on the CLI's default, not on the roster's.
	onCodex, err := ParseRoster([]byte("provider: codex\nmodel: gpt-5.5\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, provider: claude, plans: true, stance: s}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := onCodex.Role("a").Voice(), onCodex.Role("b").Voice(); a != (Voice{Who: "a", Provider: "codex", Model: "gpt-5.5"}) || b != (Voice{Who: "b", Provider: "claude", Model: DefaultModel}) {
		t.Errorf("on codex: a %+v, b %+v", a, b)
	}
	if onCodex.OnClaudeCLI() {
		t.Error("a roster on codex is on the Claude CLI")
	}

	// What a role names is checked against its own provider.
	const head = "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	for text, want := range map[string]string{
		head + "  - {id: c, provider: Not A Name, stance: s}\n":                                  `role "c": provider "Not A Name": name one of the providers`,
		head + "  - {id: c, effort: ultra, stance: s}\n":                                         `role "c": effort "ultra": use low, medium, high, xhigh or max`,
		head + "  - {id: c, provider: agy, effort: ultra, stance: s}\n":                          `role "c": effort "ultra": use low, medium, high, xhigh or max`,
		"provider: codex\n" + head + "  - {id: c, provider: claude, effort: ultra, stance: s}\n": `role "c": effort "ultra"`,
		head + "  - {id: c, provider: codex, effort: huge, stance: s}\n":                         `role "c": effort "huge": use minimal`,
	} {
		if _, err := ParseRoster([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
	// An effort another vendor takes is that vendor's to say.
	if _, err := ParseRoster([]byte(head + "  - {id: c, provider: cheap, effort: whatever, stance: s}\n")); err != nil {
		t.Errorf("an effort on a provider: %v", err)
	}
}

// The moderator and the reader sit at every table, and the record of a
// meeting names them so: no role takes their names.
func TestParseRoster_TheNamesOfTheModeratorAndTheReader(t *testing.T) {
	for _, id := range []string{Moderator, Reader} {
		text := "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: " + id + ", plans: true, stance: s}\n"
		if _, err := ParseRoster([]byte(text)); err == nil || !strings.Contains(err.Error(), `role id "`+id+`": the `+id+` sits at every table`) {
			t.Errorf("a role named %s: %v", id, err)
		}
	}
	roster := mustRoster(t, "roles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n")
	if roster.Voice().Who != Moderator || roster.ReaderVoice().Who != Reader || roster.Role("b").Voice().Who != "b" {
		t.Errorf("who speaks: %+v, %+v, %+v", roster.Voice(), roster.ReaderVoice(), roster.Role("b").Voice())
	}
	if v := roster.ReaderVoice(); v.Provider != roster.Voice().Provider || v.Model != roster.Voice().Model {
		t.Errorf("the reader speaks with the roster's voice: %+v", v)
	}
}

// Every voice on a provider of the configuration is held to it: the
// provider is there, and the voice has a model, its own or the provider's,
// which it then asks on. A voice on an agent CLI is the CLI's.
func TestCheckProvider_EachVoice(t *testing.T) {
	roster := mustRoster(t, `roles:
  - {id: a, decides: true, stance: s}
  - {id: b, provider: cheap, stance: s}
  - {id: c, provider: bare, model: gpt-own, plans: true, stance: s}
  - {id: d, provider: bare, stance: s}
  - {id: e, provider: agy, stance: s}
`)
	providers := map[string]config.Provider{"cheap": {Model: "gpt-small"}, "bare": {}}
	if err := roster.CheckProvider(providers); err == nil || err.Error() != "provider bare names no model, and the roster names none for d: give them a model in the roster, or set providers.bare.model in .ai/config.yaml" {
		t.Errorf("a role with no model on a provider with none: %v", err)
	}
	if err := roster.CheckProvider(map[string]config.Provider{"bare": {Model: "gpt-bare"}}); err == nil || err.Error() != "provider cheap: the configuration has no provider by that name (providers in .ai/config.yaml), and b is on it" {
		t.Errorf("a role on a provider there is none of: %v", err)
	}
	providers["bare"] = config.Provider{Model: "gpt-bare"}
	if err := roster.CheckProvider(providers); err != nil {
		t.Errorf("every voice with a model: %v", err)
	}
	roster.UseModels(providers)
	for id, want := range map[string]string{"a": DefaultModel, "b": "gpt-small", "c": "gpt-own", "d": "gpt-bare", "e": ""} {
		if got := roster.Role(id).Model; got != want {
			t.Errorf("%s asks on %q, want %q", id, got, want)
		}
	}
	if roster.Model != DefaultModel {
		t.Errorf("the moderator asks on %q", roster.Model)
	}
}

// What a meeting's record says of a voice: the model, on whom when it is
// not the Claude CLI, and the effort.
func TestVoice_StringSaysWhoAnswers(t *testing.T) {
	for voice, want := range map[Voice]string{
		{Model: "opus", Effort: "max"}:                        "opus, effort max",
		{Provider: "claude", Model: "sonnet"}:                 "sonnet",
		{Provider: "codex", Model: "gpt-5.5", Effort: "high"}: "gpt-5.5 on codex, effort high",
		{Provider: "codex"}:                                   "codex's own model",
		{Provider: "agy", Effort: "low"}:                      "agy's own model, effort low",
		{Provider: "cheap", Model: "gpt-small"}:               "gpt-small on cheap",
	} {
		if got := voice.String(); got != want {
			t.Errorf("%+v reads %q, want %q", voice, got, want)
		}
	}
}

// A plan that goes on: a role the project's roster has speaks with the
// provider, model and effort it gives it now, the three together; one it no
// longer has keeps its own voice when it named its provider, and when it
// followed the roster's, which is another now, speaks with the new one's.
func TestPlanRoster_EachRoleItsOwn(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".ai/state/council/p1/"+KeptRosterFile, `model: opus
roles:
  - {id: owner, decides: true, stance: s}
  - {id: security, provider: codex, model: gpt-5.5, effort: high, stance: s}
  - {id: writer, model: sonnet, effort: max, stance: s}
  - {id: builder, plans: true, stance: s}
`)
	write(layout.RosterFile, `provider: agy
roles:
  - {id: owner, decides: true, stance: s}
  - {id: builder, provider: claude, model: haiku, plans: true, stance: s}
`)
	roster, kept, err := PlanRoster(root, "p1")
	if err != nil || !kept {
		t.Fatalf("kept %v, %v", kept, err)
	}
	for id, want := range map[string]Voice{
		// On the roster's provider now, as the project's roster says.
		"owner": {Provider: "agy"},
		// Its own provider now, with its model.
		"builder": {Provider: "claude", Model: "haiku"},
		// Gone from the project's roster, on a provider it named itself.
		"security": {Provider: "codex", Model: "gpt-5.5", Effort: "high"},
		// Gone, and it followed the roster's provider: Claude's words do
		// not go to agy.
		"writer": {Provider: "agy"},
	} {
		want.Who = id
		if got := roster.Role(id).Voice(); got != want {
			t.Errorf("%s speaks with %+v, want %+v", id, got, want)
		}
	}
}

// A meeting asks each role through its own provider, and the moderator
// through the roster's; the record of each call says on whom.
func TestRun_EachRoleAskedThroughItsOwn(t *testing.T) {
	root := t.TempDir()
	text := strings.Replace(testRoster, "    title: Skeptic\n", "    title: Skeptic\n    provider: codex\n    effort: high\n", 1)
	text = strings.Replace(text, "    title: Designer\n", "    title: Designer\n    provider: agy\n    model: gemini-3-pro\n", 1)
	roster := mustRoster(t, "model: opus\n"+text)
	var mu sync.Mutex
	// Who spoke, as the voice says it, and with what.
	played := map[string]map[Voice]bool{}
	base := agreeable(roster)
	model := modelFunc(func(ctx context.Context, voice Voice, prompt string) (string, error) {
		c := readCall(prompt)
		mu.Lock()
		if played[voice.Who] == nil {
			played[voice.Who] = map[Voice]bool{}
		}
		played[voice.Who][voice] = true
		mu.Unlock()
		return base(c)
	})
	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	claude := Voice{Provider: "claude", Model: "opus"}
	want := map[string]Voice{
		Moderator: claude, "owner": claude, "builder": claude,
		"skeptic":  {Provider: "codex", Effort: "high"},
		"designer": {Provider: "agy", Model: "gemini-3-pro"},
	}
	for who, voices := range played {
		w, ok := want[who]
		w.Who = who
		if !ok || len(voices) != 1 || !voices[w] {
			t.Errorf("%s spoke with %v, want %v", who, voices, w)
		}
	}
	if len(played) != len(want) {
		t.Errorf("played: %v", played)
	}
	calls := filepath.Join(root, ".ai", "state", "council", plan.ID, "calls")
	for pattern, want := range map[string]string{"*-skeptic-*.md": "(codex's own model, effort high)", "*-designer-*.md": "(gemini-3-pro on agy)", "*-moderator-sums-up.md": "(opus)"} {
		records, _ := filepath.Glob(filepath.Join(calls, pattern))
		if len(records) == 0 {
			t.Fatalf("no record of %s", pattern)
		}
		if head := strings.SplitN(readFile(t, calls, filepath.Base(records[0])), "\n", 2)[0]; !strings.Contains(head, want) {
			t.Errorf("the record of %s should say %s: %s", filepath.Base(records[0]), want, head)
		}
	}
}
