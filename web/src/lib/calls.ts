// The project's record of model calls, as internal/workbench/calls.go gives it (package calls): what each call to an AI
// model was for, what it used, how it ended, and what it was asked and answered.
import { request } from "@/lib/api";

export type CallStatus =
  "ok" | "error" | "timeout" | "stopped" | "budget" | "running" | "lost";

export interface CallFor {
  source: string;
  run?: string;
  plan?: string;
  topic?: string;
  step?: string;
  role?: string;
  issue?: number;
  pr?: number;
  try?: number;
  check?: string;
  piece?: string;
}

export interface CallUsage {
  input: number;
  cached: number;
  output: number;
  /** How many of the output tokens were thinking, as the one that answered said; absent when it did not say. */
  thinking?: number;
  turns?: number;
  usd: number;
  /** The provider said what it cost: without it, the cost is not known, which is not 0. */
  usd_known: boolean;
}

export interface CallBody {
  bytes: number;
  sha256: string;
  kept?: string;
}

/** How a call's time went, in milliseconds, as far as the one that answered said; what is absent is not known. */
export interface CallPhases {
  thinking_ms?: number;
  writing_ms?: number;
  tools_ms?: number;
}

/** A document a call's question carried: how many bytes of it, and whether it was cut short. */
export interface CallFile {
  path: string;
  bytes: number;
  cut?: boolean;
}

export type FileDid = "changed" | "written" | "unchanged" | "refused" | "missing" | "left";

/** What an answer did to a file. */
export interface CallFileOut {
  path: string;
  did: FileDid;
  changes?: number;
  not_made?: number;
}

/** What became of a call's answer: used, or not and why, and what it did to the files. */
export interface CallOutcome {
  used: boolean;
  why?: string;
  files?: CallFileOut[];
}

export interface CallRecord {
  kind: string;
  id: string;
  at: string;
  ended?: string;
  ms?: number;
  by: { command: string; pid: number };
  for: CallFor;
  provider: string;
  mode: string;
  model?: string;
  effort?: string;
  answered_by?: string;
  status?: CallStatus;
  error?: string;
  usage?: CallUsage;
  phases?: CallPhases;
  tools?: { count: number; denied: number; failed: number };
  files?: CallFile[];
  prompt?: CallBody;
  answer?: CallBody;
  outcome?: CallOutcome;
  redacted?: number;
}

export interface CallGroup {
  key: string;
  calls: number;
  errors: number;
  unfinished: number;
  input: number;
  cached: number;
  output: number;
  usd: number;
  unknown_usd: number;
  ms: number;
  tools: number;
  /** The thinking of the calls that said, and the output of those calls. */
  thinking: number;
  thinking_of: number;
  /** The phases of the calls that said them, and the time of those calls. */
  thinking_ms: number;
  writing_ms: number;
  tools_ms: number;
  phased_ms: number;
  /** The calls of no use (unused of them: the answer could not be used), and what they took. */
  wasted: number;
  unused: number;
  wasted_ms: number;
  wasted_usd: number;
}

/** The time a set of calls took from the first to the end of the last, and the most of them at once. */
export interface CallSpan {
  from: string;
  to: string;
  ms: number;
  most: number;
}

export type FindingKind = "wasted" | "thinking" | "long" | "inputs" | "again";

/** Something the calls show could be done better, with its numbers and the calls it rests on. */
export interface CallFinding {
  kind: FindingKind;
  key: string;
  calls: string[];
  ms: number;
  usd: number;
  unknown_usd: number;
  why?: string[];
  thinking?: number;
  output?: number;
  bytes?: number;
}

export interface CallsView {
  calls: CallRecord[];
  more: number;
  totals: CallGroup;
  span?: CallSpan;
  findings: CallFinding[];
  choices: {
    sources: string[];
    plans: string[];
    roles: string[];
    models: string[];
    providers: string[];
    issues: number[];
  };
}

export interface StatsView {
  by: string;
  groups: CallGroup[];
  totals: CallGroup;
}

export interface BodyView {
  path: string;
  text: string;
  cut?: boolean;
  missing?: boolean;
}

export interface CallView {
  call: CallRecord;
  prompt?: BodyView;
  answer?: BodyView;
  both?: BodyView;
}

/** What the calls are narrowed to: each is the server's filter of the same name. */
export interface CallQuery {
  source?: string;
  plan?: string;
  role?: string;
  status?: string;
  issue?: number;
  since?: string;
  model?: string;
  /** Some calls by their ids, comma between. */
  ids?: string;
}

export function callParams(
  q: CallQuery,
  extra: Record<string, string> = {},
): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(q))
    if (value !== undefined && value !== "" && value !== 0)
      params.set(key, String(value));
  for (const [key, value] of Object.entries(extra)) params.set(key, value);
  const s = params.toString();
  return s ? `?${s}` : "";
}

const project = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

export const callsAPI = {
  list: (id: string, q: CallQuery, limit = 200) =>
    request<CallsView>(
      "GET",
      `${project(id)}/calls${callParams(q, { limit: String(limit) })}`,
    ),
  stats: (id: string, q: CallQuery, by: string) =>
    request<StatsView>(
      "GET",
      `${project(id)}/calls/stats${callParams(q, { by })}`,
    ),
  one: (id: string, call: string) =>
    request<CallView>(
      "GET",
      `${project(id)}/calls/${encodeURIComponent(call)}`,
    ),
};

/** SOURCES name what a call was made for, in the owner's words. */
export const SOURCES: Record<string, string> = {
  council: "議會",
  engine: "執行",
  guard: "防護",
  interpret: "白話指令",
  lessons: "濃縮教訓",
  review: "多模型審查",
  try: "試問",
  eval: "評估",
  login: "登入",
};

/** AGENT_ROLES name the engine's roles; a council role is named by its seat. */
export const AGENT_ROLES: Record<string, string> = {
  implementer: "執行者",
  reviewer: "審查者",
  resolver: "解衝突",
  tester: "測試者",
  judge: "判讀者",
  triage: "分診",
  interpreter: "白話指令",
  distiller: "濃縮教訓",
  moderator: "主持人",
};

export const STATUSES: Record<
  CallStatus,
  { label: string; tone: "go" | "stop" | "caution" | "live" | "muted" }
> = {
  ok: { label: "完成", tone: "go" },
  error: { label: "出錯", tone: "stop" },
  timeout: { label: "逾時", tone: "stop" },
  stopped: { label: "被停下", tone: "caution" },
  budget: { label: "超出預算", tone: "stop" },
  running: { label: "進行中", tone: "live" },
  lost: { label: "中斷", tone: "caution" },
};

/** BY are the keys the calls are added up by, in the owner's words. */
export const BY: Record<string, string> = {
  kind: "步驟種類",
  role: "角色",
  step: "步驟",
  model: "模型",
  source: "來源",
  provider: "誰回答",
  status: "結果",
  day: "日期",
  plan: "規劃",
  issue: "工單",
};

/** durationWords says how long something took: 12 分 31 秒, 45 秒, 1 小時 3 分. */
export function durationWords(ms: number): string {
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60)
    return seconds % 60 ? `${minutes} 分 ${seconds % 60} 秒` : `${minutes} 分`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 ? `${hours} 小時 ${minutes % 60} 分` : `${hours} 小時`;
}

/** tokens says a number of tokens shortly: 98k, 1.2M. */
export function tokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 10_000) return `${Math.round(n / 1_000)}k`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

/** usdWords says what something cost: $1.27, under a cent, or not known. */
export function usdWords(usd: number, known = true): string {
  if (!known) return "金額不明";
  if (usd === 0) return "$0";
  if (usd < 0.01) return "不到 $0.01";
  return `$${usd.toFixed(2)}`;
}

/** unsaid counts the calls of a group whose use is not known: they said nothing, or have not ended (running, lost). */
const unsaid = (g: Pick<CallGroup, "unknown_usd" | "unfinished">) =>
  g.unknown_usd + (g.unfinished ?? 0);

/** groupCost says what a group of calls cost: what was said, and how many calls said nothing. */
export function groupCost(
  g: Pick<CallGroup, "usd" | "unknown_usd" | "calls"> & { unfinished?: number },
): string {
  const unknown = unsaid({
    unknown_usd: g.unknown_usd,
    unfinished: g.unfinished ?? 0,
  });
  if (g.calls > 0 && unknown >= g.calls) return "金額不明";
  const said = usdWords(g.usd);
  return unknown > 0 ? `${said}，另有 ${unknown} 次金額不明` : said;
}

/** groupTokens says the tokens of a group: in and out, or not known when no call of it said. */
export function groupTokens(
  g: Pick<
    CallGroup,
    "input" | "cached" | "output" | "calls" | "unknown_usd" | "unfinished"
  >,
): string {
  if (g.input + g.cached + g.output === 0 && unsaid(g) >= g.calls)
    return "token 不明";
  return `token ${tokens(g.input + g.cached)} 進 · ${tokens(g.output)} 出`;
}

/** elapsed is how long a call took, or has taken while it runs. */
export function elapsed(call: CallRecord, now: number): number {
  if (call.status === "running") return Math.max(0, now - Date.parse(call.at));
  return call.ms ?? 0;
}

/** forWords says what a call was for: the meeting and its step, the ticket and its role, the check. */
export function forWords(f: CallFor): string {
  const source = SOURCES[f.source] ?? f.source;
  const parts = [source];
  if (f.plan) parts.push(f.plan);
  if (f.issue) parts.push(`#${f.issue}`);
  if (f.check) parts.push(f.check);
  return parts.join(" · ");
}

/** wordsOf names the owner's words a step is of: W3–W19 for a run of them, or each. */
function wordsOf(ids: string): string {
  const list = ids.split(/[,\s]+/).filter((w) => /^W\d+$/.test(w));
  return list.length > 2
    ? `${list[0]}–${list[list.length - 1]}`
    : list.join("、");
}

/** topicStep says, in the owner's words, a step of a topic: who proposes, speaks, writes, checks. */
function topicStep(rest: string, name: (role: string) => string): string {
  const patterns: [RegExp, (m: RegExpMatchArray) => string][] = [
    [/^(\S+) proposes$/, (m) => `${name(m[1])}提案`],
    [/^(\S+) speaks$/, (m) => `${name(m[1])}發言`],
    [/^moderator picks the disputes$/, () => "主持人挑要對辯的爭點"],
    [/^dispute (\d+) round (\d+)$/, (m) => `對辯第 ${m[1]} 點第 ${m[2]} 回合`],
    [/^moderator sums up$/, () => "主持人整理"],
    [/^decision$/, () => "裁定"],
    [/^documents revised (\S+)$/, (m) => `${name(m[1])}改寫文件`],
    [/^documents (\S+)$/, (m) => `${name(m[1])}寫文件`],
    [/^rules recheck (\S+)$/, (m) => `${name(m[1])}再對照規則`],
    [/^rules check (\S+)$/, (m) => `${name(m[1])}對照規則`],
    [/^game data revised (\S+)$/, (m) => `${name(m[1])}改遊戲資料`],
  ];
  for (const [re, say] of patterns) {
    const m = rest.match(re);
    if (m) return say(m);
  }
  return rest;
}

/**
 * stepWords says a meeting's step in the owner's words: the topic and who does what in it, the review of the owner's
 * words, the work list. name names a role, topic a topic. A step it does not know (an engine's) is said as it is.
 */
export function stepWords(
  step: string,
  roleName: (role: string) => string = (r) => r,
  topic: (id: string) => string = (t) => t,
): string {
  // A role named in Latin letters is set apart from the Chinese after it.
  const name = (role: string) => {
    const n = roleName(role);
    return /[A-Za-z0-9)]$/.test(n) ? `${n} ` : n;
  };
  let s = step.trim();
  let again = "";
  if (s.endsWith(" (again)")) {
    s = s.slice(0, -" (again)".length);
    again = "（答案不能用，重問）";
  }
  // What an answer left undone, asked for alone.
  if (s.endsWith(" (the rest)")) {
    s = s.slice(0, -" (the rest)".length);
    again = `（補問沒做成的部分）${again}`;
  }
  let m: RegExpMatchArray | null;
  if (s === "moderator sets the agenda") return `主持人排議程${again}`;
  if (s.startsWith("sources read")) return `核對出處${again}`;
  if ((m = s.match(/^topic (\S+) (.+)$/)))
    return `${topic(m[1])} · ${topicStep(m[2], name)}${again}`;
  if ((m = s.match(/^owner ((?:W\d+,?\s*)+)review$/)))
    return `照你的話重審決策（${wordsOf(m[1])}）${again}`;
  if ((m = s.match(/^owner ((?:W\d+,?\s*)+)documents revised (\S+)$/)))
    return `${name(m[2])}照你的話改寫文件（${wordsOf(m[1])}）${again}`;
  if ((m = s.match(/^owner ((?:W\d+,?\s*)+)documents (\S+)$/)))
    return `${name(m[2])}照你的話重讀文件（${wordsOf(m[1])}）${again}`;
  if ((m = s.match(/^owner ((?:W\d+,?\s*)+)rules check (\S+)$/)))
    return `${name(m[2])}照你的話重讀後對照規則（${wordsOf(m[1])}）${again}`;
  if ((m = s.match(/^work list after the owner ((?:W\d+,?\s*)+)(\S+)$/)))
    return `${name(m[2])}照你的話重排工單（${wordsOf(m[1])}）${again}`;
  if ((m = s.match(/^work list review (\S+)$/)))
    return `${name(m[1])}看工單${again}`;
  if ((m = s.match(/^work list revised (\S+)$/)))
    return `${name(m[1])}改工單${again}`;
  if ((m = s.match(/^work list (\S+)$/))) return `${name(m[1])}排工單${again}`;
  return step;
}

/** KINDS name the kinds of a meeting's steps (package council, StepOf). */
export const KINDS: Record<string, string> = {
  agenda: "排議程",
  sources: "核對出處",
  proposal: "提案",
  speech: "發言",
  disputes: "挑爭點",
  dispute: "對辯",
  summary: "主持人整理",
  decision: "裁定",
  documents: "寫文件",
  revision: "依規則修正",
  rules: "對照規則",
  data: "遊戲資料",
  review: "照你的話重審",
  reread: "照你的話重讀文件",
  "reread revision": "重讀後依規則修正",
  "work list": "排工單",
  "work list review": "看工單",
  "work list revision": "改工單",
  other: "其他",
};

/** kindWords names a kind of step: a meeting's, an engine role's, or the part of awkit that asked. */
export function kindWords(kind: string, roleName: (role: string) => string = (r) => r): string {
  return KINDS[kind] ?? AGENT_ROLES[kind] ?? SOURCES[kind] ?? roleName(kind);
}

/** share is a part of a whole as a whole percent; null when the whole is nothing. */
export function share(part: number, whole: number): number | null {
  if (!whole || whole <= 0) return null;
  return Math.round((part / whole) * 100);
}

/** thinkingShare is how much of a call's output was thinking, as the one that answered said; null when it did not say. */
export function thinkingShare(u?: CallUsage): number | null {
  if (!u || u.thinking === undefined) return null;
  return share(u.thinking, u.output);
}

/** A part of a call's time: thinking, writing, waiting for tools, and the rest (starting, reading, waiting for the model). */
export interface PhasePart {
  key: "thinking" | "writing" | "tools" | "other";
  label: string;
  ms: number;
}

export const PHASE_LABELS: Record<PhasePart["key"], string> = {
  thinking: "思考",
  writing: "寫",
  tools: "等工具",
  other: "其他",
};

/** phaseParts are how a call's time went, as far as it is known; null when nothing of it is. */
export function phaseParts(ms: number, p?: CallPhases): PhasePart[] | null {
  if (!p || (p.thinking_ms === undefined && p.writing_ms === undefined && p.tools_ms === undefined)) return null;
  const parts: PhasePart[] = [];
  let known = 0;
  for (const key of ["thinking", "writing", "tools"] as const) {
    const v = p[`${key}_ms`];
    if (v === undefined) continue;
    parts.push({ key, label: PHASE_LABELS[key], ms: v });
    known += v;
  }
  if (ms > known) parts.push({ key: "other", label: PHASE_LABELS.other, ms: ms - known });
  return parts;
}

/** WASTE says why calls were of no use: the answer could not be used, or the call ended badly. */
export const WASTE: Record<string, string> = {
  unused: "答案不能用",
  error: "出錯",
  timeout: "逾時",
  stopped: "被停下",
  lost: "中斷",
  budget: "超出預算",
};

/** wasteOf says whether a call was of no use, and why; null when it was of use, or still runs. */
export function wasteOf(call: CallRecord): string | null {
  if (call.status === "running") return null;
  if (call.status === "lost") return "lost";
  if (call.status && call.status !== "ok") return call.status;
  if (call.outcome && !call.outcome.used) return "unused";
  return null;
}

/** DID say what an answer did to a file. */
export const DID: Record<FileDid, string> = {
  changed: "改了",
  written: "整份寫",
  unchanged: "沒改",
  refused: "不能寫，被擋下",
  missing: "沒回答",
  left: "交了但不能用",
};

/** fileOutWords says what an answer did to a file: what it did, how many changes, how many not made. */
export function fileOutWords(f: CallFileOut): string {
  const parts = [DID[f.did] ?? f.did];
  if (f.changes) parts[0] = `${parts[0]} ${f.changes} 處`;
  if (f.not_made) parts.push(`${f.not_made} 處沒改成`);
  return parts.join("，");
}

/** bytesWords says a size: 41 KB, 1.2 MB. */
export function bytesWords(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)} MB`;
  if (n >= 10_000) return `${Math.round(n / 1_000)} KB`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)} KB`;
  return `${n} bytes`;
}

/** What a finding says: a line, its numbers, and what could be done. */
export interface FindingWords {
  title: string;
  numbers: string;
  advice: string;
}

/** findingWords says a finding in the owner's words. kindName names a kind of step; the key of inputs is a path. */
export function findingWords(f: CallFinding, kindName: (kind: string) => string = (k) => k): FindingWords {
  const n = f.calls.length;
  const cost = groupCost({ usd: f.usd, unknown_usd: f.unknown_usd, calls: n });
  // A call that was lost did not say when it ended, nor what it used.
  const spent = f.kind === "wasted" && f.key === "lost" ? `${n} 次，時間與金額不明（它的程序不在了）` : `${n} 次、${durationWords(f.ms)}、${cost}`;
  switch (f.kind) {
    case "wasted":
      return {
        title: `${WASTE[f.key] ?? f.key}：${n} 次白做`,
        numbers: spent,
        advice:
          f.key === "unused"
            ? "答案交回來了卻不能用，下面是原因；常見的是長度超過或格式不合。"
            : f.key === "timeout"
              ? "這幾次跑到時間上限，可以看它們花在思考、寫、還是等。"
              : f.key === "stopped"
                ? "被停下的呼叫進行到一半，答案作廢。"
                : "這幾次沒有成功，下面是原因。",
      };
    case "thinking": {
      const pct = share(f.thinking ?? 0, f.output ?? 0) ?? 0;
      return {
        title: `${kindName(f.key)}：寫出的 token 有 ${pct}% 是思考`,
        numbers: `${spent}；思考 ${tokens(f.thinking ?? 0)} token`,
        advice: "這一步的時間大多花在思考：可以考慮把這一步的 effort 調低。",
      };
    }
    case "long":
      return {
        title: `${kindName(f.key)}：${n} 次超過 15 分鐘`,
        numbers: spent,
        advice: "點開看每一次花在思考、寫、還是等。",
      };
    case "inputs":
      return {
        title: `${f.key} 被帶進 ${n} 次題目`,
        numbers: `共 ${bytesWords(f.bytes ?? 0)}；${durationWords(f.ms)}`,
        advice: "每次都整份帶進去：題目可以只帶要用的部分。",
      };
    case "again":
      return {
        title: `${kindName(f.key)}：重問或補問 ${n} 次`,
        numbers: spent,
        advice: "第一次的答案沒能全部用上：看原本的題目哪裡說不清楚。",
      };
  }
  return { title: f.key, numbers: spent, advice: "" };
}
