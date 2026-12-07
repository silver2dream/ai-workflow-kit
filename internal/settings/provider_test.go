package settings

import (
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

func usd(n float64) *float64 { return &n }

// The providers, the judge and the distiller (design.md §5.5, 5.1): read as
// the file has them, written in the order of their keys beside what else
// the file has; a provider renamed keeps its place and comments, one left
// out is taken out; a name twice, or none, is refused, and so is what the
// configuration's check refuses.
func TestApplyConfig_Providers(t *testing.T) {
	cfg := readConfig(t, configFile)
	if cfg.Providers == nil || len(cfg.Providers) != 0 || cfg.Agents.Judge != (AgentRole{}) || cfg.Distiller != (Distiller{}) {
		t.Errorf("a file with none: %+v, %+v, %+v", cfg.Providers, cfg.Agents.Judge, cfg.Distiller)
	}
	cfg.Providers = []ProviderSettings{
		{Name: " openai ", API: "openai", BaseURL: " https://api.openai.com/v1 ", KeyEnv: "OPENAI_API_KEY", Model: "gpt-5-mini", InputUSD: usd(0.25), OutputUSD: usd(2)},
		{Name: "local", API: "openai", BaseURL: "http://localhost:11434/v1", KeyEnv: "OLLAMA_KEY"},
	}
	cfg.Agents.Judge = AgentRole{Backend: "local", Model: "qwen3:8b"}
	cfg.Distiller = Distiller{Provider: "openai", Model: "gpt-5"}
	out, err := ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  judge:\n    backend: local\n    model: qwen3:8b\n",
		"lessons:\n  distiller:\n    model: gpt-5\n    provider: openai\n",
		"providers:\n  openai:\n    api: openai\n    base_url: https://api.openai.com/v1\n    key_env: OPENAI_API_KEY\n    model: gpt-5-mini\n    usd_per_million:\n      input: 0.25\n      output: 2\n  local:\n    api: openai\n    base_url: http://localhost:11434/v1\n    key_env: OLLAMA_KEY\n",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the file has no\n%s\nin\n%s", want, out)
		}
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil {
		t.Fatal(err)
	}
	if p := loaded.Providers["openai"]; p.BaseURL != "https://api.openai.com/v1" || p.USDPerMillion == nil || p.USDPerMillion.Input != 0.25 || loaded.Agents.Judge.Backend != "local" || loaded.Lessons.Distiller.Provider != "openai" {
		t.Errorf("the engine reads %+v, %+v, %+v", p, loaded.Agents.Judge, loaded.Lessons.Distiller)
	}
	back := readConfig(t, string(out))
	if len(back.Providers) != 2 || back.Providers[0].Name != "local" || back.Providers[1].Name != "openai" || *back.Providers[1].OutputUSD != 2 || back.Providers[1].CachedUSD != nil {
		t.Errorf("read back: %+v", back.Providers)
	}
	if again, err := ApplyConfig(out, *back); err != nil || string(again) != string(out) {
		t.Errorf("what was read writes the same file: %v\n%s", err, again)
	}

	// Renamed, with a comment of its own; the other left out; a price
	// taken back. The judge and the distiller go back to their defaults.
	file := strings.Replace(string(out), "  openai:\n", "  # The company's account.\n  openai:\n", 1)
	back = readConfig(t, file)
	for i := range back.Providers {
		if back.Providers[i].Name == "openai" {
			p := back.Providers[i]
			p.From, p.Name, p.InputUSD = "openai", "company", nil
			back.Providers = []ProviderSettings{p}
			break
		}
	}
	back.Agents.Judge, back.Distiller = AgentRole{}, Distiller{}
	out, err = ApplyConfig([]byte(file), *back)
	if err != nil {
		t.Fatal(err)
	}
	if want := "providers:\n  # The company's account.\n  company:\n    api: openai\n    base_url: https://api.openai.com/v1\n    key_env: OPENAI_API_KEY\n    model: gpt-5-mini\n    usd_per_million:\n      output: 2\n"; !strings.Contains(string(out), want) || strings.Contains(string(out), "local:") || strings.Contains(string(out), "judge:") || strings.Contains(string(out), "distiller") {
		t.Errorf("renamed and taken out:\n%s", out)
	}
	// None left: providers goes.
	back = readConfig(t, string(out))
	back.Providers = nil
	if out, err = ApplyConfig(out, *back); err != nil || strings.Contains(string(out), "providers") {
		t.Errorf("none left: %v\n%s", err, out)
	}

	for name, c := range map[string]struct {
		set  func(*Config)
		says string
	}{
		"a name twice":               {func(c *Config) { c.Providers = []ProviderSettings{goodSetting("a"), goodSetting("a")} }, "two providers are named a"},
		"no name":                    {func(c *Config) { c.Providers = []ProviderSettings{goodSetting(" ")} }, "a provider needs a name"},
		"a key in place of its name": {func(c *Config) { p := goodSetting("a"); p.KeyEnv = "sk-123"; c.Providers = []ProviderSettings{p} }, "providers.a.key_env"},
		"an address in the clear": {func(c *Config) {
			p := goodSetting("a")
			p.BaseURL = "http://api.example.com"
			c.Providers = []ProviderSettings{p}
		}, "providers.a.base_url"},
		"a judge on none":             {func(c *Config) { c.Agents.Judge.Backend = "nowhere" }, "agents.judge"},
		"a distiller on none":         {func(c *Config) { c.Distiller.Provider = "nowhere" }, "lessons.distiller.provider"},
		"a reviewer on a provider":    {func(c *Config) { c.Providers = []ProviderSettings{goodSetting("a")}; c.Agents.Reviewer.Backend = "a" }, "a provider answers a text, and has no tools"},
		"a provider named as the CLI": {func(c *Config) { c.Providers = []ProviderSettings{goodSetting("claude")} }, "providers.claude"},
	} {
		cfg := readConfig(t, configFile)
		c.set(cfg)
		if _, err := ApplyConfig([]byte(configFile), *cfg); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := DefaultsOfConfig()
	if strings.Join(d.Providers.APIs, ",") != "openai" || strings.Join(d.Providers.Reserved, ",") != "claude,claude-code,codex,agy" || d.Providers.Claude != "claude" || d.Providers.Agy != "agy" || d.DistillerModel != "sonnet" {
		t.Errorf("the defaults: %+v, %q", d.Providers, d.DistillerModel)
	}
}

func goodSetting(name string) ProviderSettings {
	return ProviderSettings{Name: name, API: "openai", BaseURL: "https://api.example.com/v1", KeyEnv: "EXAMPLE_KEY"}
}

// The providers are one setting in a three-way merge; the judge and the
// distiller are merged setting by setting.
func TestMergeConfig_Providers(t *testing.T) {
	was := readConfig(t, configFile)
	was.Providers = []ProviderSettings{goodSetting("a")}
	mine := readConfig(t, configFile)
	mine.Providers = []ProviderSettings{goodSetting("a"), goodSetting("b")}
	mine.Agents.Judge.Backend = "b"
	theirs := readConfig(t, configFile)
	theirs.Providers = []ProviderSettings{goodSetting("c")}
	theirs.Distiller = Distiller{Provider: "c", Model: "m"}
	merged, err := mergeConfig(was, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Providers) != 2 || merged.Providers[1].Name != "b" || merged.Agents.Judge.Backend != "b" || merged.Distiller.Provider != "c" || merged.Distiller.Model != "m" {
		t.Errorf("merged: %+v, %+v, %+v", merged.Providers, merged.Agents.Judge, merged.Distiller)
	}
	// Mine wrote them another way only: theirs stay.
	mine = readConfig(t, configFile)
	spaced := goodSetting(" a ")
	spaced.From = "a"
	mine.Providers = []ProviderSettings{spaced}
	if merged, _ := mergeConfig(was, mine, theirs); len(merged.Providers) != 1 || merged.Providers[0].Name != "c" {
		t.Errorf("written another way: %+v", merged.Providers)
	}
}

// The roster's provider: read, written (quoted where a word reads as true or
// false), taken out at the default, merged; one that is no name is refused.
func TestRoster_Provider(t *testing.T) {
	roster := readRoster(t, rosterFile)
	if roster.Provider != "" {
		t.Errorf("a roster with none: %q", roster.Provider)
	}
	roster.Provider = "openai"
	out, err := ApplyRoster([]byte(rosterFile), *roster)
	if err != nil || !strings.Contains(string(out), "model: sonnet # the default for every role\n\nprovider: openai\n") {
		t.Fatalf("written: %v\n%s", err, out)
	}
	if back := readRoster(t, string(out)); back.Provider != "openai" {
		t.Errorf("read back %q", back.Provider)
	}
	roster.Provider = ""
	if out, err = ApplyRoster(out, *roster); err != nil || strings.Contains(string(out), "provider") {
		t.Errorf("at the default: %v\n%s", err, out)
	}
	roster.Provider = "Not A Name"
	if _, err := ApplyRoster([]byte(rosterFile), *roster); err == nil || !strings.Contains(err.Error(), `provider "Not A Name"`) {
		t.Errorf("no name: %v", err)
	}
	was := readRoster(t, rosterFile)
	mine := readRoster(t, rosterFile)
	mine.Provider = "openai"
	theirs := readRoster(t, rosterFile)
	if merged, err := mergeRoster(was, mine, theirs); err != nil || merged.Provider != "openai" {
		t.Errorf("merged: %+v, %v", merged, err)
	}
}

// A change of the settings reads the roster with the configuration as each
// will be: the roster's provider is one of the configuration's, and every
// voice has a model there; a change of either file that breaks that is
// refused.
func TestChange_RosterOnAProvider(t *testing.T) {
	withProvider := func(model string) []byte {
		cfg := readConfig(t, configFile)
		p := goodSetting("cheap")
		p.Model = model
		cfg.Providers = []ProviderSettings{p}
		out, err := ApplyConfig([]byte(configFile), *cfg)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	onProvider := func(model string) *Roster {
		r := readRoster(t, rosterFile)
		r.Provider, r.Model = "cheap", model
		for i := range r.Roles {
			r.Roles[i].Model = ""
		}
		return r
	}
	files := &Files{Roster: []byte(rosterFile), Config: withProvider("gpt-small")}
	if _, _, err := (Request{Roster: onProvider("")}).Change(files); err != nil {
		t.Errorf("on a provider with a model: %v", err)
	}
	files.Config = withProvider("")
	if _, _, err := (Request{Roster: onProvider("gpt-big")}).Change(files); err != nil {
		t.Errorf("the roster's model: %v", err)
	}
	if _, _, err := (Request{Roster: onProvider("")}).Change(files); err == nil || !strings.Contains(err.Error(), "the roster: provider cheap names no model, and the roster names none for the moderator, ") {
		t.Errorf("no model anywhere: %v", err)
	}
	// The configuration changed under a roster that names its provider.
	roster, _, err := (Request{Roster: onProvider("")}).Change(&Files{Roster: []byte(rosterFile), Config: withProvider("gpt-small")})
	if err != nil {
		t.Fatal(err)
	}
	none := readConfig(t, string(withProvider("gpt-small")))
	none.Providers = nil
	if _, _, err := (Request{Config: none}).Change(&Files{Roster: roster, Config: withProvider("gpt-small")}); err == nil || err.Error() != "the roster: provider cheap: the configuration has no provider by that name (providers in .ai/config.yaml)" {
		t.Errorf("the provider taken out: %v", err)
	}
	// On the Claude CLI, or with files that cannot be read, there is nothing
	// of this to say.
	for _, f := range []*Files{{Roster: []byte(rosterFile), Config: []byte(configFile)}, {Roster: nil, Config: []byte(configFile)}, {Roster: roster, Config: []byte(":")}} {
		if err := rosterOnProvider(f.Roster, f.Config); err != nil {
			t.Errorf("%q: %v", f.Roster, err)
		}
	}
}

// agy on the settings page (design.md §5.5, 5.2): one of the backends, with
// its efforts and its name as a CLI provider; the isolation is shown as the
// file has it, and a save leaves it as it was.
func TestConfig_Agy(t *testing.T) {
	d := DefaultsOfConfig()
	if strings.Join(d.Backends, ",") != "codex,claude-code,agy" || strings.Join(d.Agents.AgyEfforts, ",") != "low,medium,high,xhigh,max" || d.Providers.Agy != "agy" {
		t.Errorf("the defaults: %v, %v, %+v", d.Backends, d.Agents.AgyEfforts, d.Providers)
	}
	cfg := readConfig(t, configFile)
	if cfg.Isolation != "" {
		t.Errorf("a file that names none: %q", cfg.Isolation)
	}
	file := configFile + "isolation: host\n"
	cfg = readConfig(t, file)
	if cfg.Isolation != "host" {
		t.Errorf("isolation: %q", cfg.Isolation)
	}
	cfg.Agents.Implementer.Backend, cfg.Agents.Judge.Backend, cfg.Distiller.Provider = "agy", "agy", "agy"
	cfg.Isolation = "container"
	out, err := ApplyConfig([]byte(file), *cfg)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Parse("config.yaml", out)
	if err != nil || loaded.Isolation != "host" || loaded.Implementer().Backend != "agy" || loaded.Agents.Judge.Backend != "agy" || loaded.Lessons.Distiller.Provider != "agy" {
		t.Errorf("read back: %v\n%s", err, out)
	}
	// In containers too, a role with tools may be on agy (design.md §5.5,
	// 5.2b).
	cfg = readConfig(t, configFile)
	cfg.Agents.Reviewer.Backend = "agy"
	out, err = ApplyConfig([]byte(configFile), *cfg)
	if err != nil {
		t.Fatalf("a reviewer on agy in containers: %v", err)
	}
	if loaded, err := config.Parse("config.yaml", out); err != nil || loaded.Agents.Reviewer.Backend != "agy" || !loaded.InContainers() || !loaded.AgyWithTools() {
		t.Errorf("read back: %v\n%s", err, out)
	}
}
