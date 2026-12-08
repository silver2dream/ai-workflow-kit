// A person's plain words read as a draft of commands (design.md §11, task
// 5.4). The server makes the draft and checks it; the page shows each command
// in the words its button has, the person picks which to send, and each is
// given by the address its button uses, marked as made of their words.
import { api, ApiError, type DraftCommand, type DraftView, type LaneCommandView } from "./api";
import { MAX_NOTE, refusedWords, sentWords } from "./approval";
import { commandWords } from "./engine";
import { LANE_PATHS, laneRefusedWords, laneSentWords, type LaneKind } from "./lanes";

/** The most characters of what the person says at once (interpret.MaxWords). */
export const MAX_WORDS = 1000;

/** What became of a command of a draft the person sent. */
export interface DraftResult {
  /** The server took it: the run that goes answered, or it waits in the inbox. */
  ok: boolean;
  title: string;
  description?: string;
}

/** A command of a draft, as the person sees and changes it before sending. */
export interface DraftRow {
  command: DraftCommand;
  /** The person wants it sent. */
  checked: boolean;
  /** The note it goes with, which the person may change: it is given as their own words. */
  note: string;
  result?: DraftResult;
}

/** takesNote says whether a kind of command goes with a note: a pause's and a return's may be empty, a note's may not. */
export const takesNote = (kind: string) => kind === "pause" || kind === "reject" || kind === "note";

/**
 * ownChoice says why a command of a draft is not checked until the person checks it themselves: a cancelled ticket
 * does not come back by a click, and an approval is the gate of a high-risk change. Nothing for the other kinds.
 */
export function ownChoice(kind: string): string {
  if (kind === "cancel") return "取消收不回來：要送出，自己勾。";
  if (kind === "approve") return "核可是高風險改動合併前的最後一關：看過那張工單的改動再勾。";
  return "";
}

/** draftRows are a draft's commands as the confirmation starts with them. */
export function draftRows(view: DraftView): DraftRow[] {
  return view.commands.map((command) => ({ command, checked: ownChoice(command.kind) === "", note: command.note ?? "" }));
}

/** ticketsOf are the tickets a command names: one, a group's, or none (the steps at once). */
export function ticketsOf(c: DraftCommand): number[] {
  if (c.kind === "pin" || c.kind === "unpin") return c.issues ?? [];
  return c.issue ? [c.issue] : [];
}

/** draftWords say a command of a draft as the page says a command anywhere: what, of which ticket. */
export function draftWords(c: DraftCommand): string {
  const args: Record<string, string> = {};
  if (c.kind === "pin" || c.kind === "unpin") args.issues = (c.issues ?? []).join(",");
  if (c.kind === "priority") args.priority = String(c.priority);
  if (c.kind === "set_parallel") args.parallel = String(c.parallel ?? "?");
  return commandWords({ kind: c.kind, issue: c.issue, args });
}

/** rowProblem says what keeps a row from being sent as it is; nothing when it can be. */
export function rowProblem(row: DraftRow): string {
  if (row.command.kind === "note" && row.note.trim() === "") return "補說明要有內容：寫了才能送出。";
  if (takesNote(row.command.kind) && row.note.trim().length > MAX_NOTE) return `說明最多 ${MAX_NOTE} 字。`;
  return "";
}

/** toSend are the rows a click on send gives: checked, and not taken yet. */
export function toSend(rows: DraftRow[]): number[] {
  return rows.flatMap((row, i) => (row.checked && !row.result?.ok ? [i] : []));
}

/** canSend says whether send has something to give, and nothing among it that cannot go. */
export function canSend(rows: DraftRow[]): boolean {
  const going = toSend(rows);
  return going.length > 0 && going.every((i) => rowProblem(rows[i]) === "");
}

/** allSent says whether every command the person checked was taken: the draft is done with. */
export function allSent(rows: DraftRow[]): boolean {
  return rows.some((row) => row.result?.ok) && toSend(rows).length === 0;
}

/**
 * giveDrafted gives one command of a draft, by the address its button uses, as a command made of the person's words.
 * The note is the row's, as the person left it.
 */
export function giveDrafted(id: string, c: DraftCommand, note: string): Promise<LaneCommandView> {
  const text = note.trim();
  const issue = c.issue ?? 0;
  switch (c.kind) {
    case "approve":
      return api.approveLane(id, issue, true);
    case "reject":
      return api.returnLane(id, issue, text, true);
    case "pin":
      return api.pinLanes(id, c.issues ?? [], true);
    case "unpin":
      return api.unpinLanes(id, c.issues ?? [], true);
    case "set_parallel":
      return api.setParallel(id, c.parallel ?? 0, true);
    case "priority":
      return api.laneCommand(id, issue, "priority", { priority: c.priority }, true);
    case "pause":
      return api.laneCommand(id, issue, "pause", text ? { note: text } : {}, true);
    case "note":
      return api.laneCommand(id, issue, "note", { note: text }, true);
    case "resume":
    case "cancel":
    case "hold_merge":
    case "release_merge":
      return api.laneCommand(id, issue, LANE_PATHS[c.kind], {}, true);
    default:
      // The server's check lets no other kind into a draft.
      return Promise.reject(new Error(`沒有「${c.kind}」這種指令。`));
  }
}

/**
 * draftSent says what became of a command the server took. Its row names the command, so one that waits says only that
 * it waits (for the next run, or for the engine's answer); one the engine answered is said as its button's own message
 * says it.
 */
export function draftSent(c: DraftCommand, v: LaneCommandView): DraftResult {
  if (!v.going) return { ok: true, title: "送出了，等 engine 收下", description: "現在沒有在工作：下一次開始工作時，它一開始就會收下。" };
  if (!v.answered) return { ok: true, title: "送出了，engine 還沒回覆", description: "它收下之後，下面「每張工單走到哪」會更新。" };
  if (c.kind === "approve" || c.kind === "reject") return { ok: true, ...sentWords(c.kind, c.issue ?? 0, v) };
  const value = c.kind === "priority" ? c.priority : c.kind === "set_parallel" ? c.parallel : undefined;
  return { ok: true, ...laneSentWords(c.kind as LaneKind, ticketsOf(c), v, value) };
}

/** draftRefused says why a command was not taken, from what the server said of it. */
export function draftRefused(c: DraftCommand, e: unknown): DraftResult {
  const said = e instanceof Error ? e.message : String(e);
  const why = c.kind === "approve" || c.kind === "reject" ? refusedWords(c.issue ?? 0, said) : laneRefusedWords(said);
  return { ok: false, title: "沒有收下", description: why };
}

/**
 * noDraftWords say why the words made no draft. A 422 is the server's reason, already in the person's words (what was
 * unclear, what cannot be done by a command and where it is done); the others say what kept the words from being read.
 */
export function noDraftWords(e: unknown): string {
  const said = e instanceof Error ? e.message : String(e);
  if (!(e instanceof ApiError)) return `送不出去：${said}`;
  if (e.status === 422 || e.status === 401) return said;
  if (e.status === 409) return "上一句還在翻：等它翻完再送。";
  if (e.status === 502) return `翻指令的 AI 沒有回答，這一句沒翻成。再試一次；一直這樣的話，到設定頁「白話指令」看它用的是哪一個 AI。（${said}）`;
  return `這一句沒翻成：${said}`;
}
