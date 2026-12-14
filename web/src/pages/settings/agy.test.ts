import { describe, expect, it } from "vitest";
import type { AgentRole, Config, Defaults, Roster } from "@/lib/settings";
import { BACKENDS, configProblems, effortsOf, NO_ROLE, onAgy, onCLI, onClaudeCLI, onCodex, rosterProblems } from "./model";

// agy, Google Antigravity's CLI on Gemini's models (design.md §5.5, 5.2), as the settings page sets it: a backend of every
// role, with its own efforts, in containers as on this computer (5.2b); the distiller and the council may name it as this
// computer's CLI.

const role = (set: Partial<AgentRole> = {}): AgentRole => ({ ...NO_ROLE, ...set });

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
  backends: ["codex", "claude-code", "agy"],
  efforts: ["low", "medium", "high", "xhigh", "max"],
  agents: {
    minutes: { implementer: 30, reviewer: 20, resolver: 20, tester: 15, judge: 2, triage: 2, interpreter: 2 },
    max_minutes: { implementer: 240, reviewer: 120, resolver: 120, tester: 60, judge: 15, triage: 15, interpreter: 15 },
    codex_efforts: ["minimal", "low", "medium", "high", "xhigh"],
    agy_efforts: ["low", "medium", "high", "xhigh", "max"],
  },
  backend: "codex",
  model: "sonnet",
  providers: { apis: ["openai"], reserved: ["claude", "claude-code", "codex", "agy"], claude: "claude", agy: "agy" },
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

describe("agy on the settings page", () => {
  it("is a backend with its words and efforts", () => {
    expect(BACKENDS.agy.label).toContain("agy");
    expect(BACKENDS.agy.sub).toContain("Gemini");
    expect(effortsOf("agy", defaults)).toEqual(["low", "medium", "high", "xhigh", "max"]);
    // agy's own, as the server names them, even where they differ from Claude Code's.
    expect(effortsOf("agy", { ...defaults, agents: { ...defaults.agents, agy_efforts: ["low", "high"] } })).toEqual(["low", "high"]);
    expect(effortsOf("codex", defaults)).toEqual(defaults.agents.codex_efforts);
    expect(effortsOf("claude-code", defaults)).toEqual(defaults.efforts);
    // A server that names no efforts of agy's: Claude Code's, which agy takes.
    expect(effortsOf("agy", { ...defaults, agents: { ...defaults.agents, agy_efforts: undefined } })).toEqual(defaults.efforts);
  });

  it("runs a role with tools wherever the agents run", () => {
    // Every role on agy, in containers (the default) and on this computer: nothing to say of it (design.md §5.5, 5.2b).
    const all = { implementer: role({ backend: "agy" }), reviewer: role({ backend: "agy" }), resolver: role({ backend: " agy " }), tester: role({ backend: "agy" }), judge: role({ backend: "agy" }), triage: role({ backend: "agy" }), interpreter: role({ backend: "agy" }) };
    const c = config({ agents: all });
    const problems = configProblems(c, defaults);
    expect(problems.count).toBe(0);
    expect(Object.keys(problems.fields)).toEqual([]);
    expect(BACKENDS.agy.sub).not.toContain("只在你的電腦");
  });

  it("is a CLI the distiller and the council may name, with no provider of the configuration's", () => {
    expect(onAgy("agy") && onAgy(" agy ") && !onAgy("claude")).toBe(true);
    expect(onCLI("agy") && onCLI("") && onCLI("claude") && !onCLI("openai")).toBe(true);
    expect(onClaudeCLI("agy")).toBe(false);
    const c = config({ distiller: { provider: "agy", model: "" } });
    expect(configProblems(c, defaults).count).toBe(0);
    expect(configProblems(config(), defaults, { provider: "agy", model: "" }).count).toBe(0);
    // agy needs no model of the roster's, nor a provider of that name.
    expect(rosterProblems(roster({ provider: "agy" }), []).count).toBe(0);
  });
});

// Codex, OpenAI's CLI, as the council and the distiller name it: this computer's CLI on its login, as agy is, with no
// provider of the configuration's and no model it must be given.
describe("Codex as the council's and the distiller's CLI", () => {
  it("is a CLI, not a provider of the configuration's", () => {
    expect(onCodex("codex") && onCodex(" codex ") && !onCodex("agy") && !onCodex("")).toBe(true);
    expect(onCLI("codex")).toBe(true);
    expect(onClaudeCLI("codex")).toBe(false);
  });

  it("needs no model of the roster's, nor a provider of that name", () => {
    expect(rosterProblems(roster({ provider: "codex" }), []).count).toBe(0);
    expect(rosterProblems(roster({ provider: "codex", effort: "minimal" }), []).count).toBe(0);
    expect(configProblems(config({ distiller: { provider: "codex", model: "" } }), defaults).count).toBe(0);
    expect(configProblems(config(), defaults, { provider: "codex", model: "" }).count).toBe(0);
  });
});
