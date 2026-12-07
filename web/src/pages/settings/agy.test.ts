import { describe, expect, it } from "vitest";
import type { AgentRole, Config, Defaults, Roster } from "@/lib/settings";
import { BACKENDS, configProblems, effortsOf, inContainers, NO_ROLE, onAgy, onCLI, onClaudeCLI, rosterProblems } from "./model";

// agy, Google Antigravity's CLI on Gemini's models (design.md §5.5, 5.2), as the settings page sets it: a backend of every
// role, with its own efforts; a role with tools on it in containers is said to need this computer; the distiller and the
// council may name it as this computer's CLI.

const role = (set: Partial<AgentRole> = {}): AgentRole => ({ ...NO_ROLE, ...set });

const config = (set: Partial<Config> = {}): Config => ({
  name: "game",
  description: "",
  integration_branch: "develop",
  release_branch: "main",
  repos: [],
  agents: { implementer: role({ backend: "codex" }), reviewer: role(), resolver: role(), tester: role(), judge: role() },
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
    minutes: { implementer: 30, reviewer: 20, resolver: 20, tester: 15, judge: 2 },
    max_minutes: { implementer: 240, reviewer: 120, resolver: 120, tester: 60, judge: 15 },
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
  limits: { topics: null, disputes: null, dispute_rounds: null, calls: null, parallel: null, timeout_seconds: null },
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

  it("runs a role with tools on this computer only, for now", () => {
    const c = config({ agents: { ...config().agents, implementer: role({ backend: "agy" }), tester: role({ backend: " agy " }), judge: role({ backend: "agy" }) } });
    expect(inContainers(c)).toBe(true);
    const fields = configProblems(c, defaults).fields;
    expect(Object.keys(fields).sort()).toEqual(["implementer.backend", "tester.backend"]);
    expect(fields["implementer.backend"]).toContain("isolation 改成 host");
    // On this computer: nothing to say; the judge never had anything.
    for (const isolation of ["host", " host "]) expect(configProblems({ ...c, isolation }, defaults).count).toBe(0);
    expect(inContainers({ ...c, isolation: "container" })).toBe(true);
    // The reviewer and the resolver as they are named.
    const named = config({ agents: { ...config().agents, reviewer: role({ backend: "agy" }), resolver: role({ backend: "agy" }) } });
    expect(Object.keys(configProblems(named, defaults).fields).sort()).toEqual(["resolver.backend", "reviewer.backend"]);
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
