import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { describe, expect, it } from "vitest";
import type { AgentRole, Config, Defaults, GuardrailSettings, Roster } from "@/lib/settings";
import { ACTIONS, CLASSIFIERS, guardrailProblems, guardrailsOf, hostProblem, NO_GUARDRAILS, READERS, REMOVED } from "./model";
import { AGENT_ROLES, agentDefaults, agentProfile, configProblems, HELPER_ROLES, helperProfile, judgeProfile, LIMITED_ROLES, POLICIES, rolesOn, sameAsImplementer, written, decimalOf, editable, FOLLOWING_ROLES, freeID, globProblem, implementerOf, numberOf, riskPaths, rosterProblems, same, sendable, SET_ROLES, withLimit } from "./model";

const roster = (): Roster => ({
  language: "",
  model: "",
  effort: "",
  limits: { topics: null, disputes: null, dispute_rounds: null, calls: 60, parallel: null, timeout_seconds: null, writing_timeout_seconds: null },
  roles: [
    { id: "owner", title: "Owner", model: "", effort: "", stance: "Outcome.", owns: ["docs/product/"], decides: true, plans: false },
    { id: "builder", title: "Builder", model: "", effort: "", stance: "How.", owns: ["docs/tech/"], decides: false, plans: true },
  ],
});

const config = (): Config => ({
  name: "game",
  description: "",
  integration_branch: "develop",
  release_branch: "main",
  repos: [{ name: "root", path: "./", language: "go", setup: "", build: "", test: "" }],
  agents: { implementer: role({ backend: "codex" }), reviewer: role(), resolver: role(), tester: role(), judge: role(), triage: role(), interpreter: role() },
  review: { score_threshold: 7, merge_strategy: "squash", jittest: { enabled: false, max_tests: null, failure_policy: "", max_redo: null } },
  retries: { review_attempts: null, worker: null },
  verify_minutes: null,
  engine: { max_parallel: null, max_per_backend: {} },
  high_risk: { paths: [], delete_threshold: null },
});

function role(set: Partial<AgentRole> = {}): AgentRole {
  return { backend: "", model: "", effort: "", minutes: null, usd: null, ...set };
}

/** The defaults the server gives, as DefaultsOfConfig has them. */
const defaults: Defaults["config"] = {
  backend: "codex",
  model: "sonnet",
  score_threshold: 7,
  merge_strategy: "squash",
  review_attempts: 3,
  worker_retries: 2,
  verify_minutes: 10,
  max_parallel: 1,
  delete_threshold: 20,
  anomalies: { rounds: 3, spike: 3, repeated: 3 },
  backends: ["codex", "claude-code"],
  strategies: ["squash", "merge", "rebase"],
  efforts: ["low", "medium", "high", "xhigh", "max"],
  agents: {
    minutes: { implementer: 30, reviewer: 20, resolver: 20, tester: 15, judge: 2, triage: 2, interpreter: 2 },
    max_minutes: { implementer: 240, reviewer: 120, resolver: 120, tester: 60, judge: 15, triage: 15, interpreter: 15 },
    codex_efforts: ["minimal", "low", "medium", "high", "xhigh"],
  },
  jittest: { failure_policy: "warn", max_redo: 1, max_redo_limit: 5, policies: ["warn", "block"] },
  guardrails: {
    classifier: "judge",
    classifiers: ["judge", "off"],
    removed: { "prompt-guard-2-86m": "it was measured", "some-gone-model": "it was taken out" },
    threshold: 0.8,
    action: "flag",
    actions: ["flag", "block"],
    max_policy: 4000,
    reader: "judge",
    readers: ["judge", "off"],
  },
  providers: { apis: ["openai"], reserved: ["claude", "claude-code", "codex"], claude: "claude" },
  distiller_model: "sonnet",
};

interface Shown {
  backend: string;
  model: string;
  effort: string;
  minutes: number;
  usd?: number;
}

/** repoRoot is the repository the page is in: the first folder up from here with go.mod. */
function repoRoot(): string {
  for (let dir = process.cwd(); ; dir = dirname(dir)) {
    if (existsSync(join(dir, "go.mod"))) return dir;
    if (dirname(dir) === dir) throw new Error(`no go.mod above ${process.cwd()}`);
  }
}

interface DefaultsCase {
  name: string;
  implementer_set?: Partial<Shown>;
  reviewer_set?: Partial<Shown>;
  resolver_set?: Partial<Shown>;
  tester_set?: Partial<Shown>;
  judge_set?: Partial<Shown>;
  triage_set?: Partial<Shown>;
  interpreter_set?: Partial<Shown>;
  implementer: Shown;
  reviewer: Shown;
  resolver: Shown;
  tester: Shown;
  judge: Shown;
  triage: Shown;
  interpreter: Shown;
  /** The providers the file has, which the judge, the triage and the interpreter may run on. */
  providers?: string[];
}

describe("the agents' defaults", () => {
  // The cases internal/agent reads too: the defaults the page shows are the
  // ones the engine runs with.
  const cases: DefaultsCase[] = JSON.parse(readFileSync(join(repoRoot(), "internal", "agent", "testdata", "defaults.json"), "utf8"));
  const asSet = (set?: Partial<Shown>) => role({ ...set, minutes: set?.minutes ?? null, usd: set?.usd ?? null });

  it("are the engine's, for every case", () => {
    expect(cases.length).toBeGreaterThanOrEqual(5);
    expect(AGENT_ROLES).toEqual(["implementer", "reviewer", "resolver", "tester"]);
    expect(FOLLOWING_ROLES).toEqual(["reviewer", "resolver"]);
    expect(SET_ROLES).toEqual(["reviewer", "resolver", "tester"]);
    for (const c of cases) {
      const implementer = asSet(c.implementer_set);
      for (const name of AGENT_ROLES) {
        const got = agentProfile(name, asSet(c[`${name}_set`]), implementer, defaults);
        expect(got, `${c.name}, the ${name}`).toEqual({ usd: 0, ...c[name] });
      }
      const judge = judgeProfile(asSet(c.judge_set), asSet(c.reviewer_set), implementer, defaults);
      expect(judge, `${c.name}, the judge`).toEqual({ usd: 0, ...c.judge });
      // The triage follows the judge's rules, and is set apart from it.
      const triage = helperProfile("triage", asSet(c.triage_set), asSet(c.reviewer_set), implementer, defaults);
      expect(triage, `${c.name}, the triage`).toEqual({ usd: 0, ...c.triage });
      // So does the interpreter.
      const interpreter = helperProfile("interpreter", asSet(c.interpreter_set), asSet(c.reviewer_set), implementer, defaults);
      expect(interpreter, `${c.name}, the interpreter`).toEqual({ usd: 0, ...c.interpreter });
    }
    expect(cases.some((c) => c.providers?.length && c.judge_set?.backend === c.providers[0])).toBe(true);
    expect(cases.some((c) => c.providers?.length && c.triage_set?.backend === c.providers[0])).toBe(true);
    expect(cases.some((c) => c.triage_set && c.judge_set && c.triage.backend !== c.judge.backend)).toBe(true);
    expect(cases.some((c) => c.providers?.length && c.interpreter_set?.backend === c.providers[0] && c.interpreter.backend !== c.triage.backend)).toBe(true);
    expect(HELPER_ROLES).toEqual(["judge", "triage", "interpreter"]);
    expect(LIMITED_ROLES).toEqual(["implementer", "reviewer", "resolver", "tester", "judge", "triage", "interpreter"]);
  });

  it("read the implementer as the form has it, saved or not", () => {
    const implementer = role({ backend: "claude-code", model: "opus" });
    expect(implementerOf(implementer, defaults)).toEqual({ backend: "claude-code", model: "opus", effort: "" });
    expect(agentDefaults("reviewer", implementer, defaults).model).toBe("sonnet");
    expect(agentDefaults("reviewer", { ...implementer, model: "" }, defaults).model).toBe("opus");
    // Claude Code with no model named is the default one; Codex's model and effort are its own.
    expect(implementerOf(role({ backend: "claude-code" }), defaults)).toEqual({ backend: "claude-code", model: "sonnet", effort: "" });
    expect(implementerOf(role({ model: "gpt-5-codex", effort: "high" }), defaults)).toEqual({ backend: "codex", model: "gpt-5-codex", effort: "high" });
    // The tester is Claude Code's sonnet, whoever writes the tickets and whatever they run on.
    expect(agentDefaults("tester", implementer, defaults)).toEqual({ backend: "claude-code", model: "sonnet", effort: "", minutes: 15, usd: 0 });
    expect(agentDefaults("tester", role({ backend: "codex", model: "gpt-5-codex", effort: "high" }), defaults).model).toBe("sonnet");
    // On another backend it starts from that backend's own model.
    expect(agentProfile("tester", role({ backend: "codex" }), implementer, defaults)).toEqual({ backend: "codex", model: "", effort: "", minutes: 15, usd: 0 });
    // The implementer's own defaults do not follow what the form sets of it.
    expect(agentDefaults("implementer", implementer, defaults)).toEqual({ backend: "codex", model: "", effort: "", minutes: 30, usd: 0 });
  });

  it("names what is wrong with the implementer's limits as with the others'", () => {
    const c = config();
    c.agents.implementer = role({ backend: "codex", minutes: 500, usd: -1 });
    c.agents.reviewer = role({ minutes: 121 });
    const fields = configProblems(c, defaults).fields;
    expect(fields["implementer.minutes"]).toContain("240");
    expect(fields["implementer.usd"]).toBeTruthy();
    expect(fields["reviewer.minutes"]).toContain("120");
    c.agents.implementer = role({ backend: "codex", minutes: 240 });
    expect(configProblems(c, defaults).fields["implementer.minutes"]).toBeUndefined();
  });

  it("keep a number typed as it is, fraction and all", () => {
    expect(decimalOf("1.5")).toBe(1.5);
    expect(decimalOf(" ")).toBeNull();
    expect(decimalOf("x")).toBeNull();
  });
});

describe("rosterProblems", () => {
  it("passes a roster the council can meet with", () => {
    expect(rosterProblems(roster()).count).toBe(0);
  });

  it("says what keeps the council from meeting", () => {
    const r = roster();
    r.roles[0].decides = false;
    r.roles[1].id = "Builder";
    r.roles[1].stance = "  ";
    r.roles.push({ ...r.roles[0], id: "owner", owns: ["docs/tech/"] });
    const p = rosterProblems(r);
    expect(p.whole.join(" ")).toContain("裁定");
    expect(p.whole.join(" ")).toContain("docs/tech/");
    expect(p.roles[1].id).toContain("小寫");
    expect(p.roles[1].stance).toBeTruthy();
    expect(p.roles[2].id).toContain("重複");
  });

  it("needs two roles", () => {
    const r = roster();
    r.roles = r.roles.slice(0, 1);
    expect(rosterProblems(r).whole.join(" ")).toContain("兩個角色");
  });
});

describe("configProblems", () => {
  it("passes what a run can use", () => {
    expect(configProblems(config()).count).toBe(0);
  });

  it("says what is out of range", () => {
    const c = config();
    c.name = " ";
    c.review.score_threshold = 11;
    c.retries.worker = -1;
    c.verify_minutes = 0;
    const p = configProblems(c);
    expect(Object.keys(p.fields).sort()).toEqual(["minutes", "name", "retries", "score"]);
  });

  it("takes no retries", () => {
    const c = config();
    c.retries.worker = 0;
    expect(configProblems(c).count).toBe(0);
  });

  it("holds the agents to their limits", () => {
    const c = config();
    c.agents.reviewer = role({ minutes: 121, usd: -1 });
    c.agents.resolver = role({ minutes: 0 });
    const p = configProblems(c, defaults);
    expect(p.fields).toEqual({ "reviewer.minutes": "是 1 到 120 分鐘。", "reviewer.usd": "不能是負的；不限就空著。", "resolver.minutes": "是 1 到 120 分鐘。" });
    c.agents.reviewer = role({ minutes: 120, usd: 0.5 });
    c.agents.resolver = role({ minutes: 1 });
    expect(configProblems(c, defaults).count).toBe(0);
  });
});

describe("the high-risk settings", () => {
  // The engine's rule (ticket.CheckGlob) and the page's read the same cases:
  // a change to either one alone fails one of the two.
  const cases: { take: string[]; refuse: string[] } = JSON.parse(readFileSync(join(repoRoot(), "internal", "ticket", "testdata", "globs.json"), "utf8"));

  it("take a path as the engine takes it, and refuse one it refuses", () => {
    expect(cases.take.length).toBeGreaterThan(0);
    expect(cases.refuse.length).toBeGreaterThan(0);
    for (const glob of cases.take) expect([glob, globProblem(glob)]).toEqual([glob, ""]);
    for (const glob of cases.refuse) expect(globProblem(glob), glob).not.toBe("");
  });

  it("say what is wrong with a path, in words", () => {
    expect(globProblem("/billing/**")).toBe("開頭是 /：從專案根目錄寫起，不要 /。");
    expect(globProblem("billing/")).toBe("結尾是 /：要寫檔案；資料夾裡的全部是 billing/**。");
    expect(globProblem("billing\\x.go")).toBe("有 \\：資料夾用 / 隔開。");
    expect(globProblem("billing/{a,b}.go")).toBe("有 {：只能用 *、? 和 **（名字會變的地方寫 * 或 ?）。");
    expect(globProblem("../x/**")).toBe("有 ..：從專案根目錄寫起，不要 . 或 ..。");
  });

  it("check the paths a line each, the empty lines and the spaces around them aside, and say the first wrong line", () => {
    const c = config();
    c.high_risk = { paths: ["billing/**", "", "  infra/*.tf  "], delete_threshold: null };
    expect(configProblems(c).count).toBe(0);
    c.high_risk.paths = ["billing/**", "", "infra/[a].tf", "/x"];
    expect(configProblems(c).fields).toEqual({ "high_risk.paths": "第 3 行有 [：只能用 *、? 和 **（名字會變的地方寫 * 或 ?）。" });
  });

  it("hold the threshold to one or more; empty is the default", () => {
    const c = config();
    c.high_risk = { paths: [], delete_threshold: 0 };
    expect(configProblems(c).fields).toEqual({ "high_risk.delete_threshold": "至少是 1；用預設就空著。" });
    c.high_risk.delete_threshold = 1;
    expect(configProblems(c).count).toBe(0);
  });

  it("keep the paths as the server does: trimmed, without the empty or the repeated", () => {
    expect(riskPaths([" billing/** ", "", "infra/*.tf", "billing/**", "   "])).toEqual(["billing/**", "infra/*.tf"]);
  });
});

describe("the budget and the anomaly rules", () => {
  it("takes a bound above 0 or none; a rule of 0 or more, a spike of 0 or 1 times and more", () => {
    const c = config();
    c.engine = {
      max_parallel: null,
      max_per_backend: {},
      budget: { lane_usd: 0, lane_minutes: -5, run_usd: 2.5, run_minutes: null },
      anomalies: { rounds: -1, spike: 0.5, repeated: 0 },
    };
    expect(configProblems(c).fields).toEqual({
      "budget.lane_usd": "要大於 0；不限就空著。",
      "budget.lane_minutes": "要大於 0；不限就空著。",
      "anomalies.rounds": "不能是負的；0 是不檢查，用預設就空著。",
      "anomalies.spike": "0 是不檢查；要檢查的話至少是 1 倍。",
    });
    c.engine.budget = { lane_usd: 1, lane_minutes: 30, run_usd: null, run_minutes: 90 };
    c.engine.anomalies = { rounds: 0, spike: 0, repeated: null };
    expect(configProblems(c).count).toBe(0);
    c.engine.anomalies = { rounds: null, spike: 1, repeated: 5 };
    expect(configProblems(c).count).toBe(0);
    // A file without them: none to check.
    c.engine = { max_parallel: null, max_per_backend: {} };
    expect(configProblems(c).count).toBe(0);
  });
});

describe("the engine's limits", () => {
  it("holds them to one step or more; a backend's is none when empty", () => {
    const c = config();
    c.engine = { max_parallel: 0, max_per_backend: { codex: 0, "claude-code": 2 } };
    expect(configProblems(c).fields).toEqual({ "engine.max_parallel": "至少是 1。", "engine.codex": "至少是 1；不限就空著。" });
    c.engine = { max_parallel: 3, max_per_backend: { codex: 1 } };
    expect(configProblems(c).count).toBe(0);
    c.engine = { max_parallel: null, max_per_backend: {} };
    expect(configProblems(c).count).toBe(0);
  });

  it("sets a backend's limit, takes it out, and keeps the order the file has", () => {
    const one = withLimit({}, "codex", 2);
    expect(one).toEqual({ codex: 2 });
    const two = withLimit(one, "claude-code", 1);
    expect(Object.keys(two)).toEqual(["claude-code", "codex"]);
    expect(withLimit(two, "codex", null)).toEqual({ "claude-code": 1 });
    expect(two).toEqual({ "claude-code": 1, codex: 2 });
    // Taken out and set again, it reads as the file has it.
    expect(same(withLimit(withLimit(two, "claude-code", null), "claude-code", 1), { "claude-code": 1, codex: 2 })).toBe(true);
  });
});

describe("drafts", () => {
  it("keeps the id the file has, and sends no keys", () => {
    const draft = editable(roster());
    expect(draft.roles[0].from).toBe("owner");
    expect(draft.roles[0].key).toBeTruthy();
    draft.roles[0].id = "producer";
    const sent = sendable(draft);
    expect(sent.roles[0]).not.toHaveProperty("key");
    expect(sent.roles[0].from).toBe("owner");
    // Made editable twice, a roster reads the same.
    expect(same(sendable(editable(roster())), sendable(editable(roster())))).toBe(true);
  });

  it("names a new role with a free id", () => {
    const r = roster();
    r.roles.push({ ...r.roles[0], id: "role-3" });
    expect(freeID(r)).toBe("role-4");
  });

  it("reads a number field", () => {
    expect(numberOf("")).toBeNull();
    expect(numberOf(" 12 ")).toBe(12);
    expect(numberOf("7.8")).toBe(7);
  });
});

describe("the written tests", () => {
  const on = (set: Partial<Config["review"]["jittest"]> = {}): Config => {
    const c = config();
    c.review.jittest = { ...c.review.jittest, enabled: true, ...set };
    return c;
  };

  it("are off unless the file turns them on", () => {
    expect(written(config())).toBe(false);
    expect(written(on())).toBe(true);
  });

  it("take any number of test files, one or more, and none for no limit", () => {
    expect(configProblems(on(), defaults).count).toBe(0);
    expect(configProblems(on({ max_tests: 1 }), defaults).count).toBe(0);
    expect(configProblems(on({ max_tests: 500 }), defaults).count).toBe(0);
    expect(configProblems(on({ max_tests: 0 }), defaults).fields).toEqual({ "jittest.max_tests": "至少是 1；不限就空著。" });
    expect(configProblems(on({ max_tests: -2 }), defaults).fields["jittest.max_tests"]).toBeDefined();
  });

  it("hold the redos to their limit, on or off: empty is the default, and no redo is 0", () => {
    expect(configProblems(on({ max_redo: 5 }), defaults).count).toBe(0);
    expect(configProblems(on({ max_redo: 0 }), defaults).count).toBe(0);
    expect(configProblems(on({ max_redo: 6 }), defaults).fields).toEqual({ "jittest.max_redo": "是 0 到 5 次；0 是不打回，用預設就空著。" });
    expect(configProblems(on({ max_redo: -1 }), defaults).count).toBe(1);
    // Off, a value out of range still keeps the save: the server refuses the file either way.
    const off = config();
    off.review.jittest.max_redo = 99;
    expect(configProblems(off, defaults).fields["jittest.max_redo"]).toBeDefined();
  });

  it("have a word for each policy the server gives", () => {
    for (const policy of defaults.jittest.policies) {
      expect(POLICIES[policy]?.label, policy).toBeTruthy();
      expect(POLICIES[policy]?.sub, policy).toBeTruthy();
    }
  });

  it("count the tester for its backend only while they are on", () => {
    const names = (c: Config, backend: string) =>
      rolesOn(c, defaults)
        .filter(([, b]) => b === backend)
        .map(([role]) => role);
    expect(names(config(), "claude-code")).toEqual(["審查者"]);
    expect(names(config(), "codex")).toEqual(["執行者", "解衝突者"]);
    expect(names(on(), "claude-code")).toEqual(["審查者", "測試者"]);
    const codex = on();
    codex.agents.tester = role({ backend: "codex" });
    expect(names(codex, "codex")).toEqual(["執行者", "解衝突者", "測試者"]);
    expect(names(codex, "claude-code")).toEqual(["審查者"]);
  });

  it("say when the tester is the implementer's own model, while they are on", () => {
    const c = on();
    c.agents.implementer = role({ backend: "claude-code", model: "sonnet" });
    expect(sameAsImplementer("tester", c, defaults)).toBe(true);
    c.review.jittest.enabled = false;
    expect(sameAsImplementer("tester", c, defaults)).toBe(false);
    c.review.jittest.enabled = true;
    c.agents.tester = role({ model: "opus" });
    expect(sameAsImplementer("tester", c, defaults)).toBe(false);
    // The reviewer is said of whether tests are written or not; the resolver never.
    const r = config();
    r.agents.implementer = role({ backend: "claude-code", model: "opus" });
    r.agents.reviewer = role({ model: "opus" });
    expect(sameAsImplementer("reviewer", r, defaults)).toBe(true);
    expect(sameAsImplementer("resolver", r, defaults)).toBe(false);
    // Codex's model is its own to pick: two roles on it are not known to be one model.
    expect(sameAsImplementer("reviewer", { ...config(), agents: { ...config().agents, reviewer: role({ backend: "codex" }) } }, defaults)).toBe(false);
  });
});

describe("the guardrails", () => {
  const guarded = (g: Partial<GuardrailSettings>): Config => ({ ...config(), guardrails: { ...NO_GUARDRAILS, ...g } });
  const d = defaults.guardrails;

  it("take a configuration that sets none, and one at its defaults", () => {
    expect(guardrailsOf(config())).toEqual(NO_GUARDRAILS);
    expect(configProblems(config(), defaults).count).toBe(0);
    expect(configProblems(guarded({}), defaults).count).toBe(0);
  });

  it("take each choice the server gives, and name one that is none or was taken out", () => {
    for (const classifier of ["", ...d.classifiers]) expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier, threshold: null } }, d)).toEqual({});
    expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier: "prompt-guard-2-86m", threshold: null } }, d)["injection.classifier"]).toBe(
      "prompt-guard-2-86m 已經從 awkit 拿掉了（量過，awkit 的攻擊只擋到 3%，InjecAgent 的一個都沒擋到），請改選一個。",
    );
    // One the page has no words for keeps the server's.
    expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier: "some-gone-model", threshold: null } }, d)["injection.classifier"]).toBe(
      "some-gone-model 已經從 awkit 拿掉了（it was taken out），請改選一個。",
    );
    expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier: "gpt-guard", threshold: null } }, d)["injection.classifier"]).toBe("沒有 gpt-guard 這個選項，請改選一個。");
    for (const action of ["", ...d.actions]) expect(guardrailProblems({ ...NO_GUARDRAILS, moderation: { paths: [], action, policy: "" } }, d)).toEqual({});
    expect(guardrailProblems({ ...NO_GUARDRAILS, moderation: { paths: [], action: "stop", policy: "" } }, d)["moderation.action"]).toBe("沒有 stop 這個選項，請改選一個。");
    for (const reader of ["", ...d.readers]) expect(guardrailProblems({ ...NO_GUARDRAILS, personal_data: { reader } }, d)).toEqual({});
    expect(guardrailProblems({ ...NO_GUARDRAILS, personal_data: { reader: "judge2" } }, d)["personal_data.reader"]).toBe("沒有 judge2 這個選項，請改選一個。");
    // Words for each choice the server gives, and each classifier it took out that the page knows.
    for (const c of d.classifiers) expect(CLASSIFIERS[c]?.label, c).toBeTruthy();
    for (const a of d.actions) expect(ACTIONS[a]?.label, a).toBeTruthy();
    for (const r of d.readers) expect(READERS[r]?.label, r).toBeTruthy();
    expect(REMOVED["prompt-guard-2-86m"]).toBeTruthy();
    expect(REMOVED["qwen3guard-0.6b"]).toBeTruthy();
  });

  it("hold the threshold above 0 and at most 1, as the server does", () => {
    for (const threshold of [0.05, 0.5, 0.8, 1]) expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier: "", threshold } }, d)).toEqual({});
    for (const threshold of [0, -0.1, 1.01, 5]) {
      expect(guardrailProblems({ ...NO_GUARDRAILS, injection: { classifier: "", threshold } }, d)["injection.threshold"], String(threshold)).toBe("是大於 0、最多 1 的分數；用預設就空著。");
    }
  });

  it("check the moderated paths and the hosts a line each, and say the first wrong line", () => {
    const p = guardrailProblems(
      { ...NO_GUARDRAILS, moderation: { paths: ["text/**", "", " /abs "], action: "", policy: "" }, egress: { sources: ["npm.example.com", "https://pypi.example.com"], module_hosts: ["  ", "*.example.com"] } },
      d,
    );
    expect(p).toEqual({
      "moderation.paths": "第 3 行開頭是 /：從專案根目錄寫起，不要 /。",
      "egress.sources": "第 2 行不要寫 https://，只寫主機名稱，例如 npm.example.com。",
      "egress.module_hosts": "第 2 行不能用 *：每個主機各寫一行。",
    });
    expect(configProblems(guarded({ egress: { sources: ["a.example.com:8080"], module_hosts: [] } }), defaults).fields["egress.sources"]).toBe("第 1 行不要寫埠號，只寫主機名稱。");
  });

  it("count the policy's characters as the server does: its line ends plain, trimmed", () => {
    const at = (policy: string) => guardrailProblems({ ...NO_GUARDRAILS, moderation: { paths: [], action: "", policy } }, d)["moderation.policy"];
    expect(at("字".repeat(4000))).toBeUndefined();
    expect(at(`  ${"字".repeat(4000)}\r\n\r\n`)).toBeUndefined();
    // A line end the browser writes as CRLF is one character, as the file has it.
    expect(at(`${"字".repeat(2000)}\r\n${"字".repeat(1999)}`)).toBeUndefined();
    expect(at(`${"字".repeat(2000)}\r\n${"字".repeat(2000)}`)).toBe("最多 4000 個字，現在 4001 個。");
    expect(at("字".repeat(4001))).toBe("最多 4000 個字，現在 4001 個。");
    // A character beyond the basic plane is one, as a rune is.
    expect(at("😀".repeat(4000))).toBeUndefined();
  });

  // The engine's rule (config.IsHostName) and the page's read the same cases:
  // a change to either one alone fails one of the two.
  const hosts: { take: string[]; refuse: string[] } = JSON.parse(readFileSync(join(repoRoot(), "internal", "config", "testdata", "hosts.json"), "utf8"));
  it("take a host as the engine takes it, and refuse one it refuses", () => {
    expect(hosts.take.length).toBeGreaterThan(0);
    expect(hosts.refuse.length).toBeGreaterThan(0);
    for (const host of hosts.take) expect([host, hostProblem(host)]).toEqual([host, ""]);
    // An empty line is no host: the server leaves it out, and the page does not check it.
    for (const host of hosts.refuse.filter((h) => h !== "")) expect(hostProblem(host), host).not.toBe("");
  });
});
