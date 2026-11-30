// What becomes of a person's command of a lane, in words (design.md §5.9,
// task 2.6b). The engine answers in its own words; the page says what it
// means for the person.
import type { EngineCommand, LaneCommandView } from "./api";

/** The kinds of command a lane's controls give, by the engine's names. */
export type LaneKind = "pause" | "resume" | "cancel" | "note" | "priority" | "hold_merge" | "release_merge" | "pin" | "unpin" | "set_parallel";

/** The address of each kind of one lane, as the server takes it. */
export const LANE_PATHS = {
  pause: "pause",
  resume: "resume",
  cancel: "cancel",
  note: "note",
  priority: "priority",
  hold_merge: "hold",
  release_merge: "release",
} as const;

/** The highest priority the controls offer; one set in a terminal above it is shown as it is. */
export const MENU_PRIORITIES = 9;

/** The most steps at once the run page offers. */
export const MAX_PARALLEL = 10;

/** priorityChoices are the priorities the menu offers: none, 1 to 9, and the lane's own when it is above them. */
export function priorityChoices(current?: number): number[] {
  const out = [0, ...Array.from({ length: MENU_PRIORITIES }, (_, i) => i + 1)];
  if (current && current > MENU_PRIORITIES) out.push(current);
  return out;
}

/** pendingOf are the commands of a ticket the engine has not taken yet: its own, and a group it is named in. */
export function pendingOf(pending: EngineCommand[], issue: number): EngineCommand[] {
  return pending.filter((c) => c.issue === issue || ((c.kind === "pin" || c.kind === "unpin") && (c.args?.issues ?? "").split(",").includes(String(issue))));
}

/** Who a ticket is, for a title: one, or a group. */
function who(issues: number[]): string {
  return issues.map((n) => `#${n}`).join("、");
}

/** sentWords says what became of a command the page gave: taken by the run that goes, not answered yet, or left for the next run. */
export function laneSentWords(kind: LaneKind, issues: number[], v: LaneCommandView, value?: number): { title: string; description: string } {
  const title = {
    pause: `${who(issues)} 暫停了`,
    resume: `${who(issues)} 接著做了`,
    cancel: `${who(issues)} 取消了`,
    note: `${who(issues)} 補了說明`,
    priority: value ? `${who(issues)} 的優先改成 ${value}` : `${who(issues)} 拿掉了優先`,
    hold_merge: `${who(issues)} 先別合併`,
    release_merge: `${who(issues)} 可以合併了`,
    pin: `${who(issues)} 一起做`,
    unpin: `${who(issues)} 拿出了一起做的組`,
    set_parallel: `這一輪同時做 ${value ?? "?"} 件事`,
  }[kind];
  if (!v.going) return { title, description: "現在沒有在工作：下一次開始工作時，engine 一開始就會收下。" };
  if (!v.answered) return { title, description: "已經交給 engine，它還沒回覆；收下之後這裡會更新。" };
  const reason = v.reply?.reason ?? "";
  const description = {
    pause: reason.includes("is stopped") ? "正在做的那一步馬上停下，停好就暫停；接著做時從頭再做那一步。" : "接著做之前，engine 不碰它。",
    resume: reason.includes("is taken back") ? "暫停取消了：停下的那一步會從頭再做。" : "它從暫停前的地方接著做。",
    cancel: reason.includes("is stopped") ? "正在做的那一步馬上停下，停好就取消；它的工作標籤會拿掉，PR 留著。" : "它的工作標籤拿掉了，PR 留著。",
    note: "下一次派工與審查都會拿到這段說明。",
    priority: "接下來挑工單、排合併佇列，都照這個順序。",
    hold_merge: reason.includes("merge that ran is stopped") ? "正在進行的合併停下了；合併佇列會先跳過它。" : "它照常寫、審，合併佇列會先跳過它。",
    release_merge: "輪到它就合併。",
    pin: "它們排在有優先的工單後面、其他工單前面。",
    unpin: "它們照原本的順序做。",
    set_parallel: "只改這一輪；以後的預設在設定頁的「同時做幾件事」。",
  }[kind];
  return { title, description };
}

/** laneRefusedWords says why a command was not given, from what the server said of it. */
export function laneRefusedWords(said: string): string {
  if (said.includes("given to the engine already")) return "已經送出過了，等 engine 收下。";
  if (said.includes("its lane is over")) return "這張工單已經結束了。";
  if (said.includes("has no lane")) return "engine 手上沒有這張工單。";
  if (said.includes("no run is going")) return "現在沒有在工作：同時做幾件事要在設定頁改。";
  const refused = /^the engine did not take it: (.*)$/.exec(said);
  if (refused) return `engine 沒有收下：${refused[1]}`;
  return said;
}

/** givenLaneWords says a command of a ticket the engine has not taken yet. */
export function givenLaneWords(c: EngineCommand): string {
  switch (c.kind) {
    case "pause":
      return "你暫停了它，等 engine 收下。";
    case "resume":
      return "你要它接著做，等 engine 收下。";
    case "cancel":
      return "你取消了它，等 engine 收下。";
    case "note":
      return "你補了說明，等 engine 收下。";
    case "priority":
      return c.args?.priority === "0" ? "你拿掉了它的優先，等 engine 收下。" : `你把它的優先改成 ${c.args?.priority}，等 engine 收下。`;
    case "hold_merge":
      return "你要它先別合併，等 engine 收下。";
    case "release_merge":
      return "你讓它可以合併了，等 engine 收下。";
    case "pin":
      return "你要它和別張一起做，等 engine 收下。";
    case "unpin":
      return "你把它拿出一起做的組，等 engine 收下。";
    case "approve":
      return "你核可了，等 engine 收下。";
    case "reject":
      return "你退回了，等 engine 收下。";
    default:
      return `${c.kind}，等 engine 收下。`;
  }
}
