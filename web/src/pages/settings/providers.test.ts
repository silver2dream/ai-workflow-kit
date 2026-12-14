import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { describe, expect, it } from "vitest";
import type { AgentRole, Config, Defaults, ProviderSettings, Roster } from "@/lib/settings";
import {
  baseURLProblem,
  configProblems,
  distillerOf,
  editableConfig,
  ENV_NAME,
  freeProviderName,
  helperOf,
  judgeOf,
  newProvider,
  NO_ROLE,
  onClaudeCLI,
  PROVIDER_NAME,
  providerNamed,
  providerProblems,
  renameProvider,
  rosterProblems,
} from "./model";

// The other vendors' APIs (design.md §5.5, 5.1) as the settings page edits them: held to the configuration's check, the
// judge and the distiller that name one, and the roster read with the configuration.

function repoRoot(): string {
  for (let dir = process.cwd(); ; dir = dirname(dir)) {
    if (existsSync(join(dir, "go.mod"))) return dir;
    if (dirname(dir) === dir) throw new Error(`no go.mod above ${process.cwd()}`);
  }
}

const role = (set: Partial<AgentRole> = {}): AgentRole => ({ ...NO_ROLE, ...set });

const provider = (set: Partial<ProviderSettings> = {}): ProviderSettings => ({
  name: "cheap",
  api: "openai",
  base_url: "https://api.example.com/v1",
  key_env: "EXAMPLE_KEY",
  model: "gpt-small",
  input_usd: null,
  output_usd: null,
  cached_usd: null,
  ...set,
});

const config = (set: Partial<Config> = {}): Config => ({
  name: "game",
  description: "",
  integration_branch: "develop",
  release_branch: "main",
  repos: [],
  agents: { implementer: role({ backend: "codex" }), reviewer: role(), resolver: role(), tester: role(), judge: role(), triage: role(), interpreter: role() },
  review: { score_threshold: null, merge_strategy: "", jittest: { enabled: false, max_tests: null, failure_policy: "", max_redo: null } },
  retries: { review_attempts: null, worker: null },
  verify_minutes: null,
  engine: { max_parallel: null, max_per_backend: {} },
  high_risk: { paths: [], delete_threshold: null },
  ...set,
});

const defaults = {
  backends: ["codex", "claude-code"],
  efforts: ["low", "medium", "high", "xhigh", "max"],
  agents: {
    minutes: { implementer: 30, reviewer: 20, resolver: 20, tester: 15, judge: 2, triage: 2, interpreter: 2 },
    max_minutes: { implementer: 240, reviewer: 120, resolver: 120, tester: 60, judge: 15, triage: 15, interpreter: 15 },
    codex_efforts: ["minimal", "low", "medium", "high", "xhigh"],
  },
  backend: "codex",
  model: "sonnet",
  providers: { apis: ["openai"], reserved: ["claude", "claude-code", "codex"], claude: "claude" },
  distiller_model: "sonnet",
} as unknown as Defaults["config"];

const roster = (set: Partial<Roster> = {}): Roster => ({
  language: "",
  model: "",
  effort: "",
  provider: "",
  limits: { topics: null, disputes: null, dispute_rounds: null, calls: null, parallel: null, timeout_seconds: null, writing_timeout_seconds: null },
  roles: [
    { id: "owner", title: "", model: "", effort: "", stance: "s", owns: [], decides: true, plans: false },
    { id: "builder", title: "", model: "", effort: "", stance: "s", owns: [], decides: false, plans: true },
  ],
  ...set,
});

describe("a provider's name, address and key variable", () => {
  // The configuration's rules (config.ProviderNamed, baseURLProblem, envName) and the page's read the same cases: a change
  // to either one alone fails one of the two.
  const cases: Record<"names" | "base_urls" | "key_envs", { take: string[]; refuse: string[] }> = JSON.parse(
    readFileSync(join(repoRoot(), "internal", "config", "testdata", "providers.json"), "utf8"),
  );
  const named = (name: string) => PROVIDER_NAME.test(name) && !defaults.providers!.reserved.includes(name);

  it("are taken as the configuration takes them, and refused as it refuses them", () => {
    for (const [what, takes] of [
      ["names", named],
      ["base_urls", (url: string) => baseURLProblem(url) === ""],
      ["key_envs", (key: string) => ENV_NAME.test(key)],
    ] as const) {
      expect(cases[what].take.length, what).toBeGreaterThan(0);
      expect(cases[what].refuse.length, what).toBeGreaterThan(0);
      for (const s of cases[what].take) expect([what, s, takes(s)]).toEqual([what, s, true]);
      for (const s of cases[what].refuse) expect([what, s, takes(s)]).toEqual([what, s, false]);
    }
  });

  it("say what is wrong in the page's words", () => {
    expect(baseURLProblem("")).toContain("要填網址");
    expect(baseURLProblem("api.openai.com/v1")).toContain("不是網址");
    expect(baseURLProblem("https:api.example.com")).toContain("不是網址");
    expect(baseURLProblem("http://api.example.com/v1")).toContain("明碼");
    expect(baseURLProblem("https://api.example.com/v1?key=x")).toContain("帳號密碼、? 或 #");
    expect(baseURLProblem("ftp://api.example.com")).toBe("要從 https:// 寫起。");
  });
});

describe("providerProblems", () => {
  it("passes providers the configuration takes", () => {
    expect(providerProblems([provider(), provider({ name: "local", base_url: "http://localhost:11434/v1", model: "", input_usd: 0, output_usd: 0 })], defaults)).toEqual({});
  });

  it("says what the configuration refuses, by the provider's place and key", () => {
    const fields = providerProblems(
      [
        provider({ name: " " }),
        provider({ name: "codex" }),
        provider({ name: "Big One", api: "anthropic" }),
        provider({ name: "cheap", base_url: "http://api.example.com", key_env: "sk-abc123" }),
        provider({ name: "cheap", key_env: "", input_usd: -1, output_usd: 2, cached_usd: -0.5 }),
        provider({ name: "half", output_usd: 2 }),
        provider({ name: "cache", cached_usd: 0.1 }),
        provider({ name: "noapi", api: "" }),
        provider({ name: "inonly", input_usd: 1 }),
      ],
      defaults,
    );
    expect(fields).toEqual({
      "providers.0.name": "要取個名字，例如 openai。",
      "providers.1.name": "codex 是 AI 工具的名字，請取別的，例如 openai。",
      "providers.2.name": "只能用小寫英文字母、數字和連字號，開頭要是字母，最多 32 個字。",
      "providers.2.api": "沒有 anthropic 這個選項，請改選一個。",
      "providers.3.base_url": "金鑰會用明碼送出：只有這台電腦上的（localhost、127.0.0.1）可以用 http://，其他要用 https://。",
      "providers.3.key_env": "這裡填環境變數的名字（例如 OPENAI_API_KEY），不是金鑰本身：只能有英文字母、數字和底線，開頭不能是數字。",
      "providers.4.name": "和另一家的名字重複了。",
      "providers.4.key_env": "要填放金鑰的環境變數名稱，例如 OPENAI_API_KEY。",
      "providers.4.input_usd": "不能是負的。",
      "providers.4.cached_usd": "不能是負的。",
      "providers.5.input_usd": "輸入和輸出的價錢要一起填，才算得出金額。",
      "providers.6.input_usd": "輸入和輸出的價錢要一起填，才算得出金額。",
      "providers.6.output_usd": "輸入和輸出的價錢要一起填，才算得出金額。",
      "providers.7.api": "要選 API 的種類。",
      "providers.8.output_usd": "輸入和輸出的價錢要一起填，才算得出金額。",
    });
    // The names awkit gives the agent CLIs are refused when the server does not say them either.
    expect(providerProblems([provider({ name: "claude" })])["providers.0.name"]).toContain("AI 工具的名字");
  });
});

describe("the judge and the distiller on a provider", () => {
  it("run on the reviewer's tool, haiku on Claude Code, and a provider's own model", () => {
    expect(judgeOf(config(), defaults)).toEqual({ backend: "claude-code", model: "haiku", effort: "", minutes: 2, usd: 0 });
    const onCodex = config({ agents: { ...config().agents, reviewer: role({ backend: "codex" }) } });
    expect(judgeOf(onCodex, defaults)).toEqual({ backend: "codex", model: "", effort: "", minutes: 2, usd: 0 });
    const onProvider = config({ providers: [provider()], agents: { ...config().agents, judge: role({ backend: " cheap ", effort: "minimal", minutes: 5 }) } });
    expect(judgeOf(onProvider, defaults)).toEqual({ backend: "cheap", model: "", effort: "minimal", minutes: 5, usd: 0 });
    expect(providerNamed(onProvider.providers!, judgeOf(onProvider, defaults).backend)?.model).toBe("gpt-small");
  });

  it("name one of the providers, and a model when it names none", () => {
    const c = config({ providers: [provider({ model: "" })] });
    c.agents.judge = role({ backend: "cheap" });
    c.distiller = { provider: "cheap", model: "" };
    expect(configProblems(c, defaults).fields).toEqual({
      "judge.model": "cheap 沒有設預設模型，這裡要填模型。",
      "distiller.model": "cheap 沒有設預設模型，這裡要填模型。",
    });
    c.agents.judge.model = "gpt-mini";
    c.distiller.model = "gpt-big";
    expect(configProblems(c, defaults).count).toBe(0);
    c.agents.judge.backend = "nowhere";
    c.distiller.provider = "elsewhere";
    expect(configProblems(c, defaults).fields).toEqual({
      "judge.backend": "其他廠商裡沒有叫 nowhere 的，請改選一個。",
      "distiller.provider": "其他廠商裡沒有叫 elsewhere 的，請改選一個。",
    });
    // The agent CLIs, and the Claude CLI for the distiller, are no provider's.
    c.agents.judge.backend = "codex";
    c.distiller.provider = "claude";
    expect(configProblems(c, defaults).count).toBe(0);
    expect(onClaudeCLI(" ") && onClaudeCLI("claude") && !onClaudeCLI("cheap")).toBe(true);
    expect(distillerOf(config())).toEqual({ provider: "", model: "" });
  });

  it("hold the judge to its own time limit", () => {
    const c = config();
    c.agents.judge = role({ minutes: 16, usd: -1 });
    expect(configProblems(c, defaults).fields).toEqual({ "judge.minutes": "是 1 到 15 分鐘。", "judge.usd": "不能是負的；不限就空著。" });
  });
});

describe("the triage", () => {
  it("runs on the reviewer's tool, haiku on Claude Code, and a provider's own model, whatever the judge runs on", () => {
    expect(helperOf("triage", config(), defaults)).toEqual({ backend: "claude-code", model: "haiku", effort: "", minutes: 2, usd: 0 });
    const onCodex = config({ agents: { ...config().agents, reviewer: role({ backend: "codex" }), judge: role({ backend: "claude-code" }) } });
    expect(helperOf("triage", onCodex, defaults)).toEqual({ backend: "codex", model: "", effort: "", minutes: 2, usd: 0 });
    const onProvider = config({ providers: [provider()], agents: { ...config().agents, triage: role({ backend: " cheap ", model: " gpt-mini ", minutes: 4, usd: 0.2 }) } });
    expect(helperOf("triage", onProvider, defaults)).toEqual({ backend: "cheap", model: "gpt-mini", effort: "", minutes: 4, usd: 0.2 });
    expect(judgeOf(onProvider, defaults).backend).toBe("claude-code");
    // A file an earlier awkit wrote has no triage: the role's defaults.
    const earlier = config();
    delete (earlier.agents as Partial<typeof earlier.agents>).triage;
    expect(helperOf("triage", earlier, defaults).model).toBe("haiku");
    expect(configProblems(earlier, defaults).count).toBe(0);
  });

  it("names one of the providers, a model when it names none, and keeps to its limits", () => {
    const c = config({ providers: [provider({ model: "" })] });
    c.agents.triage = role({ backend: "cheap" });
    expect(configProblems(c, defaults).fields).toEqual({ "triage.model": "cheap 沒有設預設模型，這裡要填模型。" });
    c.agents.triage.model = "gpt-mini";
    expect(configProblems(c, defaults).count).toBe(0);
    c.agents.triage.backend = "nowhere";
    expect(configProblems(c, defaults).fields).toEqual({ "triage.backend": "其他廠商裡沒有叫 nowhere 的，請改選一個。" });
    c.agents.triage = role({ backend: "codex", minutes: 16, usd: -1 });
    expect(configProblems(c, defaults).fields).toEqual({ "triage.minutes": "是 1 到 15 分鐘。", "triage.usd": "不能是負的；不限就空著。" });
    c.agents.triage = role({ minutes: 15, usd: 0 });
    expect(configProblems(c, defaults).count).toBe(0);
  });

  it("is asked as often as the page says, from none to the most a ticket may be", () => {
    const c = config();
    expect(configProblems(c, defaults).count).toBe(0);
    for (const ok of [null, 0, 1, 10]) {
      c.engine = { ...c.engine, triages: ok };
      expect(configProblems(c, defaults).fields, `${ok}`).toEqual({});
    }
    for (const bad of [-1, 11, 1.5]) {
      c.engine = { ...c.engine, triages: bad };
      expect(configProblems(c, defaults).fields, `${bad}`).toEqual({ "engine.triages": "是 0 到 10 次；0 是不問分診，用預設就空著。" });
    }
    // The most is the server's.
    c.engine = { ...c.engine, triages: 5 };
    expect(configProblems(c, { ...defaults, max_triages: 4 }).fields).toEqual({ "engine.triages": "是 0 到 4 次；0 是不問分診，用預設就空著。" });
  });

  it("goes along with a provider that is renamed", () => {
    const c = editableConfig(config({ providers: [provider(), provider({ name: "other" })] }));
    c.agents.judge = role({ backend: "other" });
    c.agents.triage = role({ backend: "cheap", model: "x" });
    const renamed = renameProvider(c, 0, "cheaper");
    expect(renamed.agents.triage).toEqual(role({ backend: "cheaper", model: "x" }));
    expect(renamed.agents.judge.backend).toBe("other");
    // Both on the one that is renamed: both go along.
    c.agents.judge = role({ backend: "cheap" });
    const both = renameProvider(c, 0, "cheaper");
    expect([both.agents.judge.backend, both.agents.triage.backend]).toEqual(["cheaper", "cheaper"]);
  });
});

describe("the interpreter", () => {
  it("runs on the reviewer's tool, haiku on Claude Code, and a provider's own model, whatever the other helpers run on", () => {
    expect(helperOf("interpreter", config(), defaults)).toEqual({ backend: "claude-code", model: "haiku", effort: "", minutes: 2, usd: 0 });
    const onCodex = config({ agents: { ...config().agents, reviewer: role({ backend: "codex" }), judge: role({ backend: "claude-code" }), triage: role({ backend: "agy" }) } });
    expect(helperOf("interpreter", onCodex, defaults)).toEqual({ backend: "codex", model: "", effort: "", minutes: 2, usd: 0 });
    const onProvider = config({ providers: [provider()], agents: { ...config().agents, interpreter: role({ backend: " cheap ", model: " gpt-mini ", minutes: 4, usd: 0.2 }) } });
    expect(helperOf("interpreter", onProvider, defaults)).toEqual({ backend: "cheap", model: "gpt-mini", effort: "", minutes: 4, usd: 0.2 });
    expect(helperOf("triage", onProvider, defaults).backend).toBe("claude-code");
    // A file an earlier awkit wrote has no interpreter: the role's defaults.
    const earlier = config();
    delete (earlier.agents as Partial<typeof earlier.agents>).interpreter;
    expect(helperOf("interpreter", earlier, defaults).model).toBe("haiku");
    expect(configProblems(earlier, defaults).count).toBe(0);
  });

  it("names one of the providers, a model when it names none, and keeps to its limits", () => {
    const c = config({ providers: [provider({ model: "" })] });
    c.agents.interpreter = role({ backend: "cheap" });
    expect(configProblems(c, defaults).fields).toEqual({ "interpreter.model": "cheap 沒有設預設模型，這裡要填模型。" });
    c.agents.interpreter.model = "gpt-mini";
    expect(configProblems(c, defaults).count).toBe(0);
    c.agents.interpreter.backend = "nowhere";
    expect(configProblems(c, defaults).fields).toEqual({ "interpreter.backend": "其他廠商裡沒有叫 nowhere 的，請改選一個。" });
    c.agents.interpreter = role({ backend: "codex", minutes: 16, usd: -1 });
    expect(configProblems(c, defaults).fields).toEqual({ "interpreter.minutes": "是 1 到 15 分鐘。", "interpreter.usd": "不能是負的；不限就空著。" });
    c.agents.interpreter = role({ minutes: 15, usd: 0 });
    expect(configProblems(c, defaults).count).toBe(0);
  });

  it("goes along with a provider that is renamed", () => {
    const c = editableConfig(config({ providers: [provider(), provider({ name: "other" })] }));
    c.agents.triage = role({ backend: "other" });
    c.agents.interpreter = role({ backend: "cheap", model: "x" });
    const renamed = renameProvider(c, 0, "cheaper");
    expect(renamed.agents.interpreter).toEqual(role({ backend: "cheaper", model: "x" }));
    expect(renamed.agents.triage.backend).toBe("other");
  });
});

describe("a provider renamed, added, taken out", () => {
  it("takes the judge and the distiller that named it along, and keeps the name the file has", () => {
    const c = editableConfig(config({ providers: [provider(), provider({ name: "other" })], distiller: { provider: "cheap", model: "m" } }));
    c.agents.judge = role({ backend: "cheap", model: "x" });
    expect(c.providers!.map((p) => p.from)).toEqual(["cheap", "other"]);
    const renamed = renameProvider(c, 0, "cheaper");
    expect(renamed.providers![0]).toMatchObject({ name: "cheaper", from: "cheap" });
    expect(renamed.agents.judge).toEqual(role({ backend: "cheaper", model: "x" }));
    expect(renamed.distiller).toEqual({ provider: "cheaper", model: "m" });
    // The other provider's name is not the roles'.
    expect(renameProvider(c, 1, "else").agents.judge.backend).toBe("cheap");
    // While two have the name, the roles keep it: the other one is theirs.
    const twice = config({ providers: [provider(), provider()] });
    twice.agents.judge = role({ backend: "cheap" });
    expect(renameProvider(twice, 0, "b").agents.judge.backend).toBe("cheap");
    // A configuration with no providers is left as it is.
    expect(editableConfig(config())).toEqual(config());
  });

  it("starts from OpenAI's own address and key variable, and a name that is free", () => {
    expect(newProvider([])).toEqual({ name: "openai", api: "openai", base_url: "https://api.openai.com/v1", key_env: "OPENAI_API_KEY", model: "", input_usd: null, output_usd: null, cached_usd: null });
    expect(freeProviderName([provider({ name: "openai" })])).toBe("provider-2");
    expect(freeProviderName([provider({ name: " openai " }), provider({ name: "provider-2" })])).toBe("provider-3");
    expect(newProvider([provider({ name: "openai" })])).toMatchObject({ name: "provider-2", base_url: "", key_env: "" });
  });
});

describe("the roster read with the configuration", () => {
  it("names one of the providers, and has a model to ask on", () => {
    const providers = [provider(), provider({ name: "bare", model: "" })];
    expect(rosterProblems(roster({ provider: "cheap" }), providers).count).toBe(0);
    expect(rosterProblems(roster({ provider: "bare", model: "gpt-mid" }), providers).count).toBe(0);
    expect(rosterProblems(roster({ provider: "bare" }), providers).meeting).toEqual(["「bare」在專案設定裡沒有設預設模型：這裡的「模型」要填。"]);
    expect(rosterProblems(roster({ provider: "gone" }), providers).meeting).toEqual(["「gone」不在專案設定的其他廠商裡：到「專案設定」加上它，或改回 Claude CLI。"]);
    expect(rosterProblems(roster({ provider: "gone" }), providers).count).toBe(1);
    // On the Claude CLI, or with a configuration that cannot be read, there is nothing of this to say.
    for (const r of [roster(), roster({ provider: "claude" })]) expect(rosterProblems(r, []).count).toBe(0);
    expect(rosterProblems(roster({ provider: "gone" })).count).toBe(0);
  });

  it("keeps the configuration from taking the council's provider away", () => {
    const c = config({ providers: [provider({ model: "" })] });
    expect(configProblems(c, defaults, { provider: "cheap", model: "gpt-mid" }).count).toBe(0);
    expect(configProblems(c, defaults, { provider: "cheap", model: "" }).fields).toEqual({ "providers.0.model": "議會名單用它，名單又沒寫模型：這裡要填。" });
    expect(configProblems(config(), defaults, { provider: "cheap", model: "" }).fields).toEqual({
      "providers.roster": "議會名單用的「cheap」不在這裡了：把它加回來（或改回原來的名字），或先到「議會名單」改用別家。",
    });
    expect(configProblems(config(), defaults, { provider: "", model: "" }).count).toBe(0);
  });
});
