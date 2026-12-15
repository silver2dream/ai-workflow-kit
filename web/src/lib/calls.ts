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

export type FindingKind =
  | "wasted"
  | "thinking"
  | "long"
  | "inputs"
  | "again"
  | "slow tool"
  | "failing tool"
  | "denied tool"
  | "reread file";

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
  /** The uses of the tool or the file a finding of tools is about, and the longest of them. */
  uses?: number;
  longest?: number;
}

export type ToolStatus = "running" | "ok" | "error" | "denied" | "stopped" | "lost";

/** One use of a tool within a call (package calls, Tool): what it was given, how long it took, how it ended. */
export interface CallTool {
  call: string;
  seq: number;
  at: string;
  ended?: string;
  ms?: number;
  /** The tool, by the names Claude Code gives them (Bash, Read, Edit…); native, the backend's own name. */
  tool: string;
  native?: string;
  /** What it was given, as far as a person reads it: command, path, pattern, url, query, or input (the rest, as JSON). */
  input?: Record<string, string>;
  status: ToolStatus;
  denied_by?: string;
  result_bytes?: number;
  exit?: number;
  error?: string;
  parent?: string;
  redacted?: number;
}

/** What the uses of one tool, file or command took. */
export interface ToolGroup {
  key: string;
  uses: number;
  failed: number;
  denied: number;
  ms: number;
  longest: number;
  calls: number;
}

export interface ToolStatsView {
  by: string;
  groups: ToolGroup[];
}

export interface CallsView {
  calls: CallRecord[];
  more: number;
  totals: CallGroup;
  span?: CallSpan;
  findings: CallFinding[];
  /** The tool each call under way is using now, by the call's id. */
  now?: Record<string, CallTool>;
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
  tools: CallTool[];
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
  tools: (id: string, q: CallQuery, by: string) =>
    request<ToolStatsView>(
      "GET",
      `${project(id)}/calls/tools${callParams(q, { by })}`,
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
  reader: "不選邊的讀者",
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

/** TOOL_BY are the keys the tools of the calls are added up by (the server's /calls/tools). */
export const TOOL_BY: Record<string, string> = {
  tool: "工具",
  command: "指令",
  path: "檔案",
};

export const isToolBy = (by: string) => by in TOOL_BY;

export const TOOL_STATUSES: Record<
  ToolStatus,
  { label: string; tone: "go" | "stop" | "caution" | "live" | "muted" }
> = {
  ok: { label: "完成", tone: "go" },
  error: { label: "失敗", tone: "stop" },
  denied: { label: "被擋下", tone: "stop" },
  running: { label: "進行中", tone: "live" },
  stopped: { label: "被停下", tone: "caution" },
  lost: { label: "中斷", tone: "caution" },
};

/** DENIED_BY say what refused a tool: Claude Code's permission rules or mode, awkit's command policy (its hook, or
 * agy's), codex's sandbox. */
export const DENIED_BY: Record<string, string> = {
  rule: "權限規則",
  mode: "權限模式",
  hook: "指令政策",
  policy: "指令政策",
  sandbox: "沙盒",
};

/** toolTarget is what a tool was used on, in a line: its command, path, pattern, address or query; its input when none. */
export function toolTarget(t: Pick<CallTool, "input">): string {
  const i = t.input ?? {};
  return i.command ?? (i.pattern ? (i.path ? `${i.pattern}（${i.path}）` : i.pattern) : undefined) ?? i.path ?? i.url ?? i.query ?? i.input ?? "";
}

/** toolElapsed is how long a use of a tool took, or has taken while it runs; null when it is not known (lost, stopped
 * without an end). */
export function toolElapsed(t: CallTool, now: number): number | null {
  if (t.status === "running") return Math.max(0, now - Date.parse(t.at));
  if (t.ended) return t.ms ?? Math.max(0, Date.parse(t.ended) - Date.parse(t.at));
  return null;
}

/** tookWords says how long a use of a tool took: under a second in milliseconds, which a tool's often is. */
export function tookWords(ms: number): string {
  const rounded = Math.round(ms);
  return rounded < 1000 ? `${rounded} 毫秒` : durationWords(ms);
}

/** toolsWords says a call's tools in a line: how many, how many failed or were refused, and how long they took. */
export function toolsWords(tools: CallTool[]): string {
  const failed = tools.filter((t) => t.status === "error").length;
  const denied = tools.filter((t) => t.status === "denied").length;
  const ms = tools.reduce((sum, t) => sum + (t.ms ?? 0), 0);
  const parts = [`${tools.length} 次`];
  if (failed) parts.push(`失敗 ${failed} 次`);
  if (denied) parts.push(`被擋下 ${denied} 次`);
  if (ms > 0) parts.push(`共 ${durationWords(ms)}`);
  return parts.join("，");
}

/** A lane of the timeline: the calls of one who spoke (a role, the moderator, the reader), or, of a record that did not
 * say who, of one step. */
export interface TimelineLane {
  key: string;
  name: string;
  calls: CallRecord[];
}

/** baseStep is a step without what says it was asked again, or for the rest. */
const baseStep = (step: string) => step.replace(/( \((again|the rest)\))+$/, "");

/**
 * timelineLanes are the lanes of a timeline, in the order their first calls began: a lane for each who spoke. A record
 * of before the council kept who spoke (2026-12-15) names none: its calls have a lane of their step, which says what
 * was done, and that the record does not say who did it.
 */
export function timelineLanes(calls: CallRecord[], roleName: (id?: string) => string): TimelineLane[] {
  const lanes: TimelineLane[] = [];
  for (const c of [...calls].sort((a, b) => Date.parse(a.at) - Date.parse(b.at))) {
    const role = (c.for.role ?? "").trim();
    const step = baseStep(c.for.step ?? "");
    const key = role || `step:${step}`;
    let lane = lanes.find((l) => l.key === key);
    if (!lane) {
      const name = role ? roleName(role) : `${stepWords(step, (r) => roleName(r))}（紀錄沒記是誰）`;
      lanes.push((lane = { key, name, calls: [] }));
    }
    lane.calls.push(c);
  }
  return lanes;
}

/** GAP_MS is how long nothing runs before the timeline shrinks the stretch: the owner away, a meeting paused overnight. */
export const GAP_MS = 10 * 60_000;

/** GAP_WIDTH is the width, as a percent of the timeline, a shrunk stretch is drawn at; together they take a third at most. */
const GAP_WIDTH = 3;

/** A stretch of the timeline when nothing ran, drawn shrunk: when it was, and where on the timeline it is drawn. */
export interface TimeGap {
  from: number;
  to: number;
  x: number;
  width: number;
}

/** TimeScale is where on a timeline (a percent of its width) a moment is drawn, and the stretches it shrinks. */
export interface TimeScale {
  start: number;
  end: number;
  x: (t: number) => number;
  gaps: TimeGap[];
}

/**
 * timeScale lays the time of some spans (when calls ran) along a timeline: where something ran, at the same scale
 * throughout; a stretch longer than gapMS when nothing ran, at a small width of its own, so that hours of a meeting
 * paused do not crush the calls to its two ends.
 */
export function timeScale(spans: { from: number; to: number }[], gapMS = GAP_MS): TimeScale {
  const sorted = spans.filter((s) => s.to >= s.from).sort((a, b) => a.from - b.from);
  if (sorted.length === 0) return { start: 0, end: 0, x: () => 0, gaps: [] };
  // When something ran: the spans, merged where they meet.
  const busy: { from: number; to: number }[] = [];
  for (const s of sorted) {
    const last = busy[busy.length - 1];
    if (last && s.from <= last.to) last.to = Math.max(last.to, s.to);
    else busy.push({ from: s.from, to: s.to });
  }
  const start = busy[0].from;
  const end = busy[busy.length - 1].to;
  const long: { from: number; to: number }[] = [];
  for (let i = 1; i < busy.length; i++) {
    if (busy[i].from - busy[i - 1].to > gapMS) long.push({ from: busy[i - 1].to, to: busy[i].from });
  }
  const gapWidth = long.length > 0 ? Math.min(GAP_WIDTH, 33 / long.length) : 0;
  const kept = end - start - long.reduce((sum, g) => sum + (g.to - g.from), 0);
  const perMS = (100 - gapWidth * long.length) / Math.max(kept, 1);
  const x = (t: number) => {
    let at = 0;
    let from = start;
    for (const g of long) {
      if (t <= g.from) return Math.max(0, at + (t - from) * perMS);
      at += (g.from - from) * perMS;
      if (t < g.to) return at + ((t - g.from) / (g.to - g.from)) * gapWidth;
      at += gapWidth;
      from = g.to;
    }
    return Math.max(0, Math.min(100, at + (Math.min(t, end) - from) * perMS));
  };
  return { start, end, x, gaps: long.map((g) => ({ ...g, x: x(g.from), width: gapWidth })) };
}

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

/** findingWords says a finding in the owner's words. kindName names a kind of step; the key of inputs is a path, that
 * of a finding of tools a command (its program and subcommand), a tool or a file. */
export function findingWords(f: CallFinding, kindName: (kind: string) => string = (k) => k): FindingWords {
  const n = f.calls.length;
  const uses = f.uses ?? 0;
  // A finding of tools is of their uses, which cost nothing of their own.
  const inCalls = n > 1 ? `，在 ${n} 次呼叫裡` : "";
  switch (f.kind) {
    case "slow tool":
      return {
        title: `${f.key} 跑得久：${uses} 次超過 2 分鐘`,
        numbers: `共 ${durationWords(f.ms)}，最久一次 ${durationWords(f.longest ?? 0)}${inCalls}`,
        advice: "代理等它的時間都算在呼叫裡：測試可以只跑跟改動有關的，建置可以用快取。",
      };
    case "failing tool":
      return {
        title: `${f.key} 一直失敗：${uses} 次`,
        numbers: `失敗 ${uses} 次，共 ${durationWords(f.ms)}${inCalls}`,
        advice: "下面是它說的錯誤。常見的是環境少了工具、或指令寫錯：把環境裝好，或在規則裡寫清楚該用的指令。",
      };
    case "denied tool":
      return {
        title: `${f.key} 被擋下 ${uses} 次`,
        numbers: `${uses} 次${inCalls}`,
        advice: "代理一直想做不被允許的事：在給它的指示裡說清楚不能做，或該怎麼做。",
      };
    case "reread file":
      return {
        title: n > 1 ? `${f.key} 在 ${n} 次呼叫裡都一讀再讀` : `${f.key} 在同一次呼叫裡讀了 ${uses} 次`,
        numbers: n > 1 ? `共讀了 ${uses} 次（每次呼叫至少 5 次）` : `讀了 ${uses} 次`,
        advice: "同一個檔案一讀再讀：可能是檔案太大、每次只讀一段，或代理忘了讀過。要用的部分可以直接放進題目。",
      };
  }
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
