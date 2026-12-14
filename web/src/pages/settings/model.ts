import type { AgentRole, AgentRoleName, Config, Defaults, GuardrailSettings, HelperRoleName, ProviderSettings, Role, Roster } from "@/lib/settings";

/** A role's id, as the council takes it. */
export const ROLE_ID = /^[a-z][a-z0-9]*(-[a-z0-9]+)*$/;

/** The models offered, with what each is for. Another one the file names is kept and shown as it is. */
export const MODELS: { id: string; label: string }[] = [
  { id: "sonnet", label: "Sonnet（均衡）" },
  { id: "opus", label: "Opus（最仔細，較貴）" },
  { id: "haiku", label: "Haiku（最快，最便宜）" },
];

export const EFFORT_WORDS: Record<string, string> = {
  minimal: "最低",
  low: "低",
  medium: "中",
  high: "高",
  xhigh: "很高",
  max: "最高",
  ultra: "極高",
  persistent: "持續",
};

export const modelLabel = (id: string) => MODELS.find((m) => m.id === id)?.label ?? id;
export const effortLabel = (id: string) => (id ? `${EFFORT_WORDS[id] ?? id}（${id}）` : "");

export const STRATEGIES: Record<string, string> = {
  squash: "壓成一個 commit（squash）",
  merge: "保留每個 commit（merge）",
  rebase: "接在後面（rebase）",
};

/** BACKENDS are the agent CLIs: label in a list of them, name in a sentence. */
export const BACKENDS: Record<string, { label: string; name: string; sub: string }> = {
  codex: { label: "Codex", name: "Codex", sub: "OpenAI 的 Codex CLI，要先裝好並登入。" },
  "claude-code": { label: "Claude Code", name: "Claude Code", sub: "Anthropic 的 Claude Code，要先裝好並登入。" },
  agy: { label: "agy（Gemini）", name: "agy", sub: "Google Antigravity 的 CLI，用 Gemini 的模型。要先裝好，在終端機跑一次 agy 登入。" },
};

/** effortsOf are the efforts a backend takes: Claude Code's, codex's, agy's. */
export function effortsOf(backend: string, d: Defaults["config"]): string[] {
  if (backend === "codex") return d.agents.codex_efforts;
  if (backend === "agy") return d.agents.agy_efforts ?? d.efforts;
  return d.efforts;
}


/** What is wrong with a roster, for the page: of the whole, and of each role by its place. */
export interface RosterProblems {
  /** Of the meeting's own settings: who answers, on what model. */
  meeting?: string[];
  whole: string[];
  roles: Record<number, { id?: string; stance?: string; provider?: string; model?: string }>;
  count: number;
}

/** cliName is a provider by its name: none is the Claude CLI's (council.cliName). */
export const cliName = (provider?: string) => (provider ?? "").trim() || "claude";

/** roleProvider is who answers for a role, by name: its own provider, or the meeting's (docs/developer/specs/council-role-providers). */
export const roleProvider = (roster: { provider?: string }, role: { provider?: string }) =>
  (role.provider ?? "").trim() ? cliName(role.provider) : cliName(roster.provider);

/** followsMeeting says whether a role is on the meeting's provider: what it leaves out is the meeting's. */
export const followsMeeting = (roster: { provider?: string }, role: { provider?: string }) => roleProvider(roster, role) === cliName(roster.provider);

/**
 * switchMeeting gives the meeting another provider. Its model and effort, and those of the roles that follow it, were
 * the other vendor's words, and are cleared; a role on a provider of its own keeps its voice.
 */
export function switchMeeting<R extends { provider?: string; model: string; effort: string; roles: { provider?: string; model: string; effort: string }[] }>(roster: R, next: string): R {
  return {
    ...roster,
    provider: next,
    model: "",
    effort: "",
    roles: roster.roles.map((r) => ((r.provider ?? "").trim() ? r : { ...r, model: "", effort: "" })),
  };
}

/** switchRole gives a role another provider ("" for the meeting's): its model and effort were the other's words, and are cleared. */
export function switchRole<T extends { provider?: string; model: string; effort: string }>(role: T, next: string): T {
  return { ...role, provider: next, model: "", effort: "" };
}

/**
 * rosterProblems says what is wrong with a roster. providers are the configuration's, as the form has them, when it can
 * be read: a roster that names a provider is held to them (settings.rosterOnProvider).
 */
export function rosterProblems(roster: Roster, providers?: ProviderSettings[]): RosterProblems {
  const whole: string[] = [];
  const roles: RosterProblems["roles"] = {};
  const say = (i: number, key: "id" | "stance" | "provider" | "model", text: string) => {
    roles[i] = { ...roles[i], [key]: text };
  };
  const meeting: string[] = [];
  const provider = (roster.provider ?? "").trim();
  if (providers && !onCLI(provider)) {
    const p = providers.find((x) => x.name.trim() === provider);
    if (!p) meeting.push(`「${provider}」不在專案設定的其他廠商裡：到「專案設定」加上它，或改回 Claude CLI。`);
    else if (!p.model.trim() && !roster.model.trim()) meeting.push(`「${provider}」在專案設定裡沒有設預設模型：這裡的「模型」要填。`);
  }
  if (roster.roles.length < 2) whole.push("議會至少要兩個角色，才談得起來。");
  const deciders = roster.roles.filter((r) => r.decides).length;
  const planners = roster.roles.filter((r) => r.plans).length;
  if (roster.roles.length > 0 && deciders !== 1) whole.push("要選一個角色負責裁定談不攏的事。");
  if (roster.roles.length > 0 && planners !== 1) whole.push("要選一個角色負責排工單。");
  const seen = new Map<string, number>();
  roster.roles.forEach((role, i) => {
    const id = role.id.trim();
    if (!id) say(i, "id", "代號要填。");
    else if (!ROLE_ID.test(id)) say(i, "id", "代號只能用小寫英文字母、數字和連字號，開頭要是字母，例如 game-designer。");
    else if (seen.has(id)) say(i, "id", "這個代號和別的角色重複了。");
    if (id) seen.set(id, i);
    if (!role.stance.trim()) say(i, "stance", "要寫這個角色的立場：它在意什麼、會替什麼爭取。");
    // A role on a provider of its own is held to it, as the meeting is to its own.
    const own = (role.provider ?? "").trim();
    if (providers && own && !onCLI(own)) {
      const p = providers.find((x) => x.name.trim() === own);
      const follows = followsMeeting(roster, role);
      // On the meeting's provider, what is missing of it is said of the meeting.
      if (!p) {
        if (!follows) say(i, "provider", `「${own}」不在專案設定的其他廠商裡：到「專案設定」加上它，或選別家。`);
      } else if (!p.model.trim() && !role.model.trim() && !(follows && roster.model.trim())) {
        say(i, "model", `「${own}」在專案設定裡沒有設預設模型：這個角色的「模型」要填。`);
      }
    }
  });
  const owners = new Map<string, string>();
  roster.roles.forEach((role) => {
    for (const entry of role.owns.map((o) => o.trim().toLowerCase()).filter(Boolean)) {
      const other = owners.get(entry);
      if (other !== undefined && other !== role.id) whole.push(`${entry} 同時列在兩個角色底下；一份文件只能有一個負責的角色。`);
      owners.set(entry, role.id);
    }
  });
  const count = meeting.length + whole.length + Object.values(roles).reduce((n, r) => n + Object.keys(r).length, 0);
  return { meeting, whole, roles, count };
}

/** The settings a role of the engine runs with. */
export interface AgentProfile {
  backend: string;
  model: string;
  effort: string;
  minutes: number;
  usd: number;
}

/** FOLLOWING_ROLES are the roles whose defaults follow the implementer: the page sets them together. */
export const FOLLOWING_ROLES: AgentRoleName[] = ["reviewer", "resolver"];

/**
 * SET_ROLES are the roles the page sets beside the implementer: the ones that follow it, and the tester, which writes
 * the tests of a change where the project has them written (review.jittest), has defaults of its own, and is set with
 * the written tests.
 */
export const SET_ROLES: AgentRoleName[] = [...FOLLOWING_ROLES, "tester"];

/** AGENT_ROLES are the roles the page sets. */
export const AGENT_ROLES: AgentRoleName[] = ["implementer", ...SET_ROLES];

/**
 * implementerOf is the implementer as the form has it, as the roles that follow it read it (config.Implementer): its
 * backend, its model (Claude Code's default when it names none; Codex's own is left to Codex) and its effort.
 */
export function implementerOf(set: AgentRole, d: Defaults["config"]): { backend: string; model: string; effort: string } {
  const backend = set.backend || d.backend;
  return { backend, model: set.model || (backend === "claude-code" ? d.model : ""), effort: set.effort };
}

/**
 * agentDefaults are a role's settings before the project's, by the rules of
 * agent.Defaults: the implementer is the default backend; the reviewer is
 * Claude Code's opus, or sonnet when the implementer is opus; the resolver
 * works as the implementer does; the tester is Claude Code's sonnet.
 * internal/agent/testdata/defaults.json holds the cases both read.
 */
export function agentDefaults(role: AgentRoleName, implementer: AgentRole, d: Defaults["config"]): AgentProfile {
  const minutes = d.agents.minutes[role];
  if (role === "implementer") {
    return { ...implementerOf({ backend: "", model: "", effort: "", minutes: null, usd: null }, d), minutes, usd: 0 };
  }
  // The tester is Claude Code's sonnet, whoever writes the tickets.
  if (role === "tester") {
    return { backend: "claude-code", model: "sonnet", effort: "", minutes, usd: 0 };
  }
  const w = implementerOf(implementer, d);
  if (role === "reviewer") {
    return { backend: "claude-code", model: w.backend === "claude-code" && w.model === "opus" ? "sonnet" : "opus", effort: "", minutes, usd: 0 };
  }
  return { backend: w.backend, model: w.model, effort: w.effort, minutes, usd: 0 };
}

/**
 * agentProfile is what a role runs with: its defaults with what the form sets, as agent.Resolve gives them. Another
 * backend starts from its own model and effort; the implementer on Claude Code with no model named is the default one.
 */
export function agentProfile(role: AgentRoleName, set: AgentRole, implementer: AgentRole, d: Defaults["config"]): AgentProfile {
  const p = agentDefaults(role, implementer, d);
  if (set.backend && set.backend !== p.backend) {
    p.backend = set.backend;
    p.model = "";
    p.effort = "";
  }
  if (set.model) p.model = set.model;
  if (set.effort) p.effort = set.effort;
  if (role === "implementer" && p.backend === "claude-code" && !p.model) p.model = d.model;
  if (set.minutes) p.minutes = set.minutes;
  if (set.usd) p.usd = set.usd;
  return p;
}

/** NO_ROLE is a role the file sets nothing of. */
export const NO_ROLE: AgentRole = { backend: "", model: "", effort: "", minutes: null, usd: null };

/** HELPER_ROLES are the roles with no tools the page sets: the judge, the triage and the interpreter. */
export const HELPER_ROLES: HelperRoleName[] = ["judge", "triage", "interpreter"];

/** LIMITED_ROLES are the roles whose time and spend limits the page holds to theirs: the ones it sets, and the roles with no tools. */
export const LIMITED_ROLES: AgentRoleName[] = [...AGENT_ROLES, ...HELPER_ROLES];

/**
 * judgeProfile is what the judge runs with, by the rules of agent.FromConfig: on the reviewer's backend where it names
 * none, as Claude Code's haiku; another backend, and a provider, start from their own model (a provider's is the one
 * its settings name, which providerNamed finds). internal/agent/testdata/defaults.json holds the cases both read.
 */
export function judgeProfile(judge: AgentRole, reviewer: AgentRole, implementer: AgentRole, d: Defaults["config"]): AgentProfile {
  return helperProfile("judge", judge, reviewer, implementer, d);
}

/**
 * helperProfile is what a role with no tools runs with: the judge, and the triage and the interpreter, which follow the
 * same rules (agent.TriageOverride, agent.InterpreterOverride). The cases of defaults.json hold the three.
 */
export function helperProfile(role: HelperRoleName, set: AgentRole, reviewer: AgentRole, implementer: AgentRole, d: Defaults["config"]): AgentProfile {
  const p: AgentProfile = { backend: "claude-code", model: "haiku", effort: "", minutes: d.agents.minutes[role] ?? 2, usd: 0 };
  const backend = set.backend.trim() || agentProfile("reviewer", reviewer, implementer, d).backend;
  if (backend !== p.backend) {
    p.backend = backend;
    p.model = "";
    p.effort = "";
  }
  if (set.model.trim()) p.model = set.model.trim();
  if (set.effort.trim()) p.effort = set.effort.trim();
  if (set.minutes) p.minutes = set.minutes;
  if (set.usd) p.usd = set.usd;
  return p;
}

/** helperOf is what a role with no tools runs with in a configuration, as the form has it. */
export const helperOf = (role: HelperRoleName, config: Config, d: Defaults["config"]): AgentProfile =>
  helperProfile(role, config.agents[role] ?? NO_ROLE, config.agents.reviewer, config.agents.implementer, d);

/** judgeOf is what the judge of a configuration runs with, as the form has it. */
export const judgeOf = (config: Config, d: Defaults["config"]): AgentProfile => helperOf("judge", config, d);

/** A provider's name (config.ProviderNamed, with the names of the agent CLIs refused apart). */
export const PROVIDER_NAME = /^[a-z][a-z0-9-]{0,31}$/;

/** The name of an environment variable, as config's envName takes one. */
export const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;

/** The names a provider may not have when the server does not say: the agent CLIs'. */
const RESERVED = ["claude", "claude-code", "codex"];

/** APIS are the APIs a provider may speak, in the page's words. */
export const APIS: Record<string, string> = {
  openai: "OpenAI 相容（Chat Completions）",
};

/** providersOf are the providers as the form has them. */
export const providersOf = (config: Config): ProviderSettings[] => config.providers ?? [];

/** distillerOf is who distills the lessons, as the form has it. */
export const distillerOf = (config: Config): { provider: string; model: string } => config.distiller ?? { provider: "", model: "" };

/** onClaudeCLI says whether a provider a role names is the Claude CLI: none, or the CLI's name. */
export const onClaudeCLI = (provider: string) => provider.trim() === "" || provider.trim() === "claude";

/** onAgy says whether a provider a role names is the agy CLI of this computer. */
export const onAgy = (provider: string) => provider.trim() === "agy";

/** onCodex says whether a provider a role names is the Codex CLI of this computer. */
export const onCodex = (provider: string) => provider.trim() === "codex";

/** onCLI says whether a provider a role names is an agent CLI of this computer, not one of providers (config.OnCLI). */
export const onCLI = (provider: string) => onClaudeCLI(provider) || onAgy(provider) || onCodex(provider);

/** providerNamed finds the provider a role names, by the names as the form has them (trimmed). */
export function providerNamed(providers: ProviderSettings[], name: string): ProviderSettings | undefined {
  const n = name.trim();
  return n ? providers.find((p) => p.name.trim() === n) : undefined;
}

/** A configuration as the page edits it: each provider remembers the name the file has for it, to keep its place when renamed. */
export function editableConfig(config: Config): Config {
  return config.providers ? { ...config, providers: config.providers.map((p) => ({ ...p, from: p.from ?? p.name })) } : config;
}

/** freeProviderName is a name no provider has yet: openai, the most usual, when it is free. */
export function freeProviderName(providers: ProviderSettings[]): string {
  const taken = new Set(providers.map((p) => p.name.trim()));
  if (!taken.has("openai")) return "openai";
  for (let n = 2; ; n++) if (!taken.has(`provider-${n}`)) return `provider-${n}`;
}

/** newProvider is a provider to fill in: OpenAI's own address and key variable for the first one named openai. */
export function newProvider(providers: ProviderSettings[]): ProviderSettings {
  const name = freeProviderName(providers);
  const openai = name === "openai";
  return {
    name,
    api: "openai",
    base_url: openai ? "https://api.openai.com/v1" : "",
    key_env: openai ? "OPENAI_API_KEY" : "",
    model: "",
    input_usd: null,
    output_usd: null,
    cached_usd: null,
  };
}

/** renameProvider gives a provider another name, and the judge, the triage, the interpreter and the distiller that named it the new one. */
export function renameProvider(config: Config, i: number, name: string): Config {
  const providers = providersOf(config);
  const old = providers[i].name.trim();
  const next: Config = { ...config, providers: providers.map((p, j) => (j === i ? { ...p, name } : p)) };
  // Another provider by the old name is the one the roles name still.
  if (old && !providers.some((p, j) => j !== i && p.name.trim() === old)) {
    for (const role of HELPER_ROLES) {
      const set = config.agents[role] ?? NO_ROLE;
      if (set.backend.trim() === old) next.agents = { ...next.agents, [role]: { ...set, backend: name.trim() } };
    }
    const distiller = distillerOf(config);
    if (distiller.provider.trim() === old) next.distiller = { ...distiller, provider: name.trim() };
  }
  return next;
}

const LOCAL_HOSTS = ["localhost", "127.0.0.1", "[::1]"];

/**
 * baseURLProblem says what keeps an address from being a provider's, as the configuration's check does: https://, or
 * http:// on this computer alone, with no user, query or fragment. Nothing when it is one.
 * internal/config/testdata/providers.json holds the cases both read.
 */
export function baseURLProblem(raw: string): string {
  if (raw.trim() === "") return "要填網址，例如 https://api.openai.com/v1。";
  const notAddress = "不是網址：從 https:// 寫起，例如 https://api.openai.com/v1。";
  // A scheme with no // before the host reads as an address here and as none to the engine.
  if (!/^[A-Za-z][A-Za-z0-9+.-]*:\/\//.test(raw)) return notAddress;
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return notAddress;
  }
  if (!u.host) return notAddress;
  if (u.username || u.password || u.search || u.hash) return "網址不能帶帳號密碼、? 或 #：金鑰放在環境變數裡。";
  const scheme = u.protocol.toLowerCase();
  if (scheme === "https:") return "";
  if (scheme === "http:") {
    return LOCAL_HOSTS.includes(u.hostname.toLowerCase()) ? "" : "金鑰會用明碼送出：只有這台電腦上的（localhost、127.0.0.1）可以用 http://，其他要用 https://。";
  }
  return "要從 https:// 寫起。";
}

/** providerProblems are what is wrong with the providers, by field (providers.<place>.<key>), as config.Validate holds them. */
export function providerProblems(providers: ProviderSettings[], d?: Defaults["config"]): Record<string, string> {
  const fields: Record<string, string> = {};
  const reserved = d?.providers?.reserved ?? RESERVED;
  const apis = d?.providers?.apis ?? Object.keys(APIS);
  const seen = new Set<string>();
  providers.forEach((p, i) => {
    const at = `providers.${i}`;
    const name = p.name.trim();
    if (!name) fields[`${at}.name`] = "要取個名字，例如 openai。";
    else if (reserved.includes(name)) fields[`${at}.name`] = `${name} 是 AI 工具的名字，請取別的，例如 openai。`;
    else if (!PROVIDER_NAME.test(name)) fields[`${at}.name`] = "只能用小寫英文字母、數字和連字號，開頭要是字母，最多 32 個字。";
    else if (seen.has(name)) fields[`${at}.name`] = "和另一家的名字重複了。";
    if (name) seen.add(name);
    if (!apis.includes(p.api.trim())) fields[`${at}.api`] = p.api.trim() ? `沒有 ${p.api.trim()} 這個選項，請改選一個。` : "要選 API 的種類。";
    const url = baseURLProblem(p.base_url.trim());
    if (url) fields[`${at}.base_url`] = url;
    const key = p.key_env.trim();
    if (!key) fields[`${at}.key_env`] = "要填放金鑰的環境變數名稱，例如 OPENAI_API_KEY。";
    else if (!ENV_NAME.test(key)) fields[`${at}.key_env`] = "這裡填環境變數的名字（例如 OPENAI_API_KEY），不是金鑰本身：只能有英文字母、數字和底線，開頭不能是數字。";
    for (const price of ["input_usd", "output_usd", "cached_usd"] as const) {
      const value = p[price];
      if (value !== null && value < 0) fields[`${at}.${price}`] = "不能是負的。";
    }
    // A cost is the input's and the output's: one of them alone, or the cache's alone, would count the other as free.
    if (p.input_usd === null && (p.output_usd !== null || p.cached_usd !== null)) fields[`${at}.input_usd`] ??= "輸入和輸出的價錢要一起填，才算得出金額。";
    if (p.output_usd === null && (p.input_usd !== null || p.cached_usd !== null)) fields[`${at}.output_usd`] ??= "輸入和輸出的價錢要一起填，才算得出金額。";
  });
  return fields;
}

/** A number a field holds, fraction and all; null when it holds none. */
export function decimalOf(text: string): number | null {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? n : null;
}

/**
 * globProblem says what keeps a path from being a glob the engine takes, as
 * ticket.CheckGlob does: written from the project's root, of *, ? and ** only.
 * Nothing when it is one.
 */
export function globProblem(glob: string): string {
  if (glob === "") return "是空的。";
  if (glob.trim() !== glob) return "前後有空白。";
  if ([...glob].length > 256) return "超過 256 個字。";
  if (glob.startsWith("/")) return "開頭是 /：從專案根目錄寫起，不要 /。";
  if (glob.startsWith("./")) return "開頭是 ./：從專案根目錄寫起，不要 ./。";
  if (glob.endsWith("/")) return `結尾是 /：要寫檔案；資料夾裡的全部是 ${glob}**。`;
  if (glob.includes("\\")) return "有 \\：資料夾用 / 隔開。";
  if (glob.startsWith("!")) return "開頭是 !：這裡只能加，不能排除。";
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(glob)) return "有控制字元。";
  const bracket = /[[\]{}]/.exec(glob);
  if (bracket) return `有 ${bracket[0]}：只能用 *、? 和 **（名字會變的地方寫 * 或 ?）。`;
  for (const name of glob.split("/")) {
    if (name === "") return "有空的資料夾名稱（//）。";
    if (name === "." || name === "..") return `有 ${name}：從專案根目錄寫起，不要 . 或 ..。`;
    if (name !== "**" && name.includes("**")) return "** 和名字連在一起：** 代表任何層的資料夾，要單獨夾在兩個 / 之間。";
  }
  return "";
}

/** riskPaths are the paths as the server keeps them: trimmed, the empty ones and the second of the same left out. */
export function riskPaths(lines: string[]): string[] {
  const out: string[] = [];
  for (const line of lines) {
    const p = line.trim();
    if (p !== "" && !out.includes(p)) out.push(p);
  }
  return out;
}

/** NO_GUARDRAILS are the guardrails of a configuration that sets none: each its default. */
export const NO_GUARDRAILS: GuardrailSettings = {
  injection: { classifier: "", threshold: null },
  moderation: { paths: [], action: "", policy: "" },
  personal_data: { reader: "" },
  egress: { sources: [], module_hosts: [] },
};

/** guardrailsOf is the guardrails as the form has them. */
export const guardrailsOf = (config: Config): GuardrailSettings => config.guardrails ?? NO_GUARDRAILS;

/** CLASSIFIERS are what judges what an agent is to read, in the page's words. */
export const CLASSIFIERS: Record<string, { label: string; sub: string }> = {
  judge: {
    label: "用小模型判讀（judge）",
    sub: "注入規則沒擋下的內容，再交給判讀者判斷它是不是想對 AI 下指令。判讀者在下面的「判讀、分診、白話指令與濃縮」設定，預設用審查者的工具；每讀一段是一次很短的 AI 執行，算在那張工單的用量裡。",
  },
  off: { label: "不判讀，只用注入規則（off）", sub: "只剩注入規則：寫法明顯的才擋得下，換個說法就擋不到。不花錢。" },
};

/** REMOVED are why each classifier awkit took out was taken out, in the page's words; another keeps the server's. */
export const REMOVED: Record<string, string> = {
  "qwen3guard-0.6b": "量過，在它的門檻下 awkit 的攻擊一個都沒擋到",
  "prompt-guard-2-86m": "量過，awkit 的攻擊只擋到 3%，InjecAgent 的一個都沒擋到",
};

/** ACTIONS are what becomes of a change the moderator pointed at, in the page's words. */
export const ACTIONS: Record<string, { label: string; sub: string }> = {
  flag: { label: "記一筆，照常合併（flag）", sub: "標出來的地方記在防護紀錄和活動紀錄，PR 照常合併。" },
  block: { label: "合併前等你核可（block）", sub: "審查通過之後先停下來，核可畫面列出每一處標出的地方，你核可才合併。" },
};

/** READERS are who reads what a run writes to GitHub for personal data, in the page's words. */
export const READERS: Record<string, { label: string; sub: string }> = {
  judge: { label: "用小模型找（judge）", sub: "規則認不出來的姓名、地址、證號，交給判讀者找出來遮掉。每送一段多一次很短的 AI 執行。" },
  off: { label: "只用規則（off）", sub: "只遮規則認得出來的。" },
};

const HOST = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/i;

/** hostProblem says what keeps a line from being a host name, as config.IsHostName takes one. Nothing when it is one. */
export function hostProblem(host: string): string {
  if (host.includes("://")) return "不要寫 https://，只寫主機名稱，例如 npm.example.com。";
  if (host.includes("*")) return "不能用 *：每個主機各寫一行。";
  if (host.includes("/")) return "不要寫路徑，只寫主機名稱。";
  if (host.includes(":")) return "不要寫埠號，只寫主機名稱。";
  if (host.length > 253 || !HOST.test(host)) return "不是主機名稱：只能有英文字母、數字、連字號，用 . 隔開。";
  return "";
}

/** firstLineProblem is the first line of a list that has a problem, as the field says it; nothing when none has. */
function firstLineProblem(lines: string[], problem: (line: string) => string): string {
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].trim();
    const p = line === "" ? "" : problem(line);
    if (p) return `第 ${i + 1} 行${p}`;
  }
  return "";
}

/** guardrailProblems are what is wrong with the guardrails, by field, as config.Validate holds them. */
export function guardrailProblems(g: GuardrailSettings, d?: Defaults["config"]["guardrails"]): Record<string, string> {
  const fields: Record<string, string> = {};
  const classifier = g.injection.classifier.trim();
  if (classifier && d?.removed[classifier] !== undefined) fields["injection.classifier"] = `${classifier} 已經從 awkit 拿掉了（${REMOVED[classifier] ?? d.removed[classifier]}），請改選一個。`;
  else if (classifier && d && !d.classifiers.includes(classifier)) fields["injection.classifier"] = `沒有 ${classifier} 這個選項，請改選一個。`;
  const t = g.injection.threshold;
  if (t !== null && !(t > 0 && t <= 1)) fields["injection.threshold"] = "是大於 0、最多 1 的分數；用預設就空著。";
  const paths = firstLineProblem(g.moderation.paths, globProblem);
  if (paths) fields["moderation.paths"] = paths;
  const action = g.moderation.action.trim();
  if (action && d && !d.actions.includes(action)) fields["moderation.action"] = `沒有 ${action} 這個選項，請改選一個。`;
  const length = [...g.moderation.policy.replace(/\r\n/g, "\n").trim()].length;
  if (d && length > d.max_policy) fields["moderation.policy"] = `最多 ${d.max_policy} 個字，現在 ${length} 個。`;
  const reader = g.personal_data.reader.trim();
  if (reader && d && !d.readers.includes(reader)) fields["personal_data.reader"] = `沒有 ${reader} 這個選項，請改選一個。`;
  for (const key of ["sources", "module_hosts"] as const) {
    const hosts = firstLineProblem(g.egress[key], hostProblem);
    if (hosts) fields[`egress.${key}`] = hosts;
  }
  return fields;
}

/** POLICIES are what a written test that failed does, in the page's words. */
export const POLICIES: Record<string, { label: string; sub: string }> = {
  warn: { label: "交給審查者判斷", sub: "失敗的測試寫進審查留言，由審查者判斷要不要因此要求修改。" },
  block: { label: "退回給執行者修改", sub: "有測試失敗、而且審查者沒有說那個測試本身寫錯，就退回給執行者，附上失敗的測試。" },
};

/** written says whether the project has tests written of each change before its review. */
export const written = (config: Config) => config.review.jittest?.enabled === true;

/**
 * rolesOn says which role runs on which backend, as the form has it: what the limit of a backend counts. The tester is
 * one of them only where tests are written.
 */
export function rolesOn(config: Config, d: Defaults["config"]): [string, string][] {
  const on: [string, string][] = [
    ["執行者", implementerOf(config.agents.implementer, d).backend],
    ["審查者", agentProfile("reviewer", config.agents.reviewer, config.agents.implementer, d).backend],
    ["解衝突者", agentProfile("resolver", config.agents.resolver, config.agents.implementer, d).backend],
  ];
  if (written(config)) on.push(["測試者", agentProfile("tester", config.agents.tester, config.agents.implementer, d).backend]);
  return on;
}

/**
 * sameAsImplementer says whether a role that checks the implementer's work runs on the implementer's own model: its
 * check is less independent then. The reviewer always checks it; the tester where tests are written.
 */
export function sameAsImplementer(role: AgentRoleName, config: Config, d: Defaults["config"]): boolean {
  if (role !== "reviewer" && !(role === "tester" && written(config))) return false;
  const runs = agentProfile(role, config.agents[role], config.agents.implementer, d);
  const implementer = implementerOf(config.agents.implementer, d);
  return runs.backend === implementer.backend && runs.model !== "" && runs.model === implementer.model;
}

/**
 * What is wrong with the configuration, for the page, by field. roster is the council's provider and model as its form
 * has them, when it can be read: a provider it names stays, with a model to ask on (settings.rosterOnProvider).
 */
export function configProblems(config: Config, d?: Defaults["config"], roster?: { provider: string; model: string }): { fields: Record<string, string>; count: number } {
  const fields: Record<string, string> = {};
  const providers = providersOf(config);
  Object.assign(fields, providerProblems(providers, d));
  // The judge, the triage and the interpreter run on an agent CLI or a provider; the distiller on the Claude CLI or a
  // provider. Each on a provider asks on its own model, or the provider's.
  const backends = d?.backends ?? Object.keys(BACKENDS);
  for (const role of HELPER_ROLES) {
    const set = config.agents[role] ?? NO_ROLE;
    const on = set.backend.trim();
    const provider = providerNamed(providers, on);
    if (on && !backends.includes(on) && !provider) fields[`${role}.backend`] = `其他廠商裡沒有叫 ${on} 的，請改選一個。`;
    if (provider && !set.model.trim() && !provider.model.trim()) fields[`${role}.model`] = `${on} 沒有設預設模型，這裡要填模型。`;
  }
  const distiller = distillerOf(config);
  const distillerProvider = providerNamed(providers, distiller.provider);
  if (!onCLI(distiller.provider) && !distillerProvider) fields["distiller.provider"] = `其他廠商裡沒有叫 ${distiller.provider.trim()} 的，請改選一個。`;
  if (distillerProvider && !distiller.model.trim() && !distillerProvider.model.trim()) fields["distiller.model"] = `${distiller.provider.trim()} 沒有設預設模型，這裡要填模型。`;
  if (roster && !onCLI(roster.provider)) {
    const at = providers.findIndex((p) => p.name.trim() === roster.provider.trim());
    if (at < 0) fields["providers.roster"] = `議會名單用的「${roster.provider.trim()}」不在這裡了：把它加回來（或改回原來的名字），或先到「議會名單」改用別家。`;
    else if (!providers[at].model.trim() && !roster.model.trim()) fields[`providers.${at}.model`] ??= "議會名單用它，名單又沒寫模型：這裡要填。";
  }
  for (const role of LIMITED_ROLES) {
    const set = config.agents?.[role];
    const max = d?.agents.max_minutes[role];
    if (set?.minutes !== null && set?.minutes !== undefined && (set.minutes < 1 || (max && set.minutes > max))) fields[`${role}.minutes`] = `是 1 到 ${max ?? "上限"} 分鐘。`;
    if (set?.usd !== null && set?.usd !== undefined && set.usd < 0) fields[`${role}.usd`] = "不能是負的；不限就空著。";
  }
  if (!config.name.trim()) fields.name = "專案要有名字。";
  const score = config.review.score_threshold;
  if (score !== null && (score < 1 || score > 10)) fields.score = "分數是 1 到 10。";
  for (const [key, value] of [
    ["attempts", config.retries.review_attempts],
    ["minutes", config.verify_minutes],
  ] as const) {
    if (value !== null && value < 1) fields[key] = "至少是 1。";
  }
  if (config.retries.worker !== null && config.retries.worker < 0) fields.retries = "不能是負的；不要重試就填 0。";
  const parallel = config.engine?.max_parallel;
  if (parallel !== null && parallel !== undefined && parallel < 1) fields["engine.max_parallel"] = "至少是 1。";
  for (const [backend, limit] of Object.entries(config.engine?.max_per_backend ?? {})) {
    if (limit < 1) fields[`engine.${backend}`] = "至少是 1；不限就空著。";
  }
  // The written tests: held to what the server holds them to, whether they are on or not. The number of test files has
  // no limit; a number that is set is one file or more.
  const tests = config.review.jittest;
  const limits = d?.jittest;
  if (tests?.max_tests !== null && tests?.max_tests !== undefined && tests.max_tests < 1) fields["jittest.max_tests"] = "至少是 1；不限就空著。";
  if (tests?.max_redo !== null && tests?.max_redo !== undefined && (tests.max_redo < 0 || (limits && tests.max_redo > limits.max_redo_limit)))
    fields["jittest.max_redo"] = `是 0 到 ${limits?.max_redo_limit ?? "上限"} 次；0 是不打回，用預設就空著。`;
  const lines = config.high_risk?.paths ?? [];
  for (let i = 0; i < lines.length; i++) {
    const problem = lines[i].trim() === "" ? "" : globProblem(lines[i].trim());
    if (problem) {
      fields["high_risk.paths"] = `第 ${i + 1} 行${problem}`;
      break;
    }
  }
  // A bound of 0 would be none: none is an empty field.
  const budget = config.engine?.budget;
  for (const key of ["lane_usd", "lane_minutes", "run_usd", "run_minutes"] as const) {
    const value = budget?.[key];
    if (value !== null && value !== undefined && value <= 0) fields[`budget.${key}`] = "要大於 0；不限就空著。";
  }
  const anomalies = config.engine?.anomalies;
  for (const key of ["rounds", "repeated"] as const) {
    const value = anomalies?.[key];
    if (value !== null && value !== undefined && value < 0) fields[`anomalies.${key}`] = "不能是負的；0 是不檢查，用預設就空著。";
  }
  const spike = anomalies?.spike;
  if (spike !== null && spike !== undefined && (spike < 0 || (spike > 0 && spike < 1))) fields["anomalies.spike"] = "0 是不檢查；要檢查的話至少是 1 倍。";
  // How often a ticket's errors are triaged: 0 asks no triage, and each one that has a step done again runs its AI again.
  const triages = config.engine?.triages;
  const mostTriages = d?.max_triages ?? 10;
  if (triages !== null && triages !== undefined && (triages < 0 || triages > mostTriages || !Number.isInteger(triages)))
    fields["engine.triages"] = `是 0 到 ${mostTriages} 次；0 是不問分診，用預設就空著。`;
  const threshold = config.high_risk?.delete_threshold;
  if (threshold !== null && threshold !== undefined && threshold < 1) fields["high_risk.delete_threshold"] = "至少是 1；用預設就空著。";
  Object.assign(fields, guardrailProblems(guardrailsOf(config), d?.guardrails));
  return { fields, count: Object.keys(fields).length };
}

/** withLimit is the limits of the backends with one set, or taken out (null), in the order the file has them. */
export function withLimit(limits: Record<string, number>, backend: string, limit: number | null): Record<string, number> {
  const next = { ...limits };
  if (limit === null) delete next[backend];
  else next[backend] = limit;
  return Object.fromEntries(Object.entries(next).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
}

/** Whether two values read the same: what the page shows of the files. */
export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/**
 * A role as the page edits it: with a key of its own that stays when its id is changed. A role added from a
 * template says in dropped what of the template's documents another role owned already, and were left out.
 */
export type DraftRole = Role & { key: string; dropped?: string[] };
export type DraftRoster = Omit<Roster, "roles"> & { roles: DraftRole[] };

let keys = 0;
export const newKey = () => `role-key-${++keys}`;

/** A roster as the page edits it: each role remembers the id the file has for it. */
export function editable(roster: Roster): DraftRoster {
  return { ...roster, roles: roster.roles.map((r) => ({ ...r, from: r.id, key: newKey() })) };
}

/** A roster as it is sent: without the keys the page keeps. */
export function sendable(roster: DraftRoster): Roster {
  return { ...roster, roles: roster.roles.map(({ key: _key, dropped: _dropped, ...role }) => role) };
}

/** A whole number a field holds, null when it holds none. */
export function numberOf(text: string): number | null {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? Math.trunc(n) : null;
}

/** A new role's id: free, and a valid one. */
export function freeID(roster: { roles: { id: string }[] }): string {
  for (let n = roster.roles.length + 1; ; n++) {
    const id = `role-${n}`;
    if (!roster.roles.some((r) => r.id === id)) return id;
  }
}
