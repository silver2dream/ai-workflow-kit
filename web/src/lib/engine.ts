// What the engine does and where each ticket is in its hands, in words a
// person who does not write code reads. The server says it with the
// engine's own names (internal/engine); they are put in words here, and a
// name this page does not know is shown as it is.
import type { Decision, EngineCommand, EngineRun, EngineStep, EngineView, Lane, LaneState, LaneTriage, Spent, Ticket } from "./api";
import { waitingWhy } from "./approval";
import type { StageMeta } from "./words";

/**
 * awaitingApproval is the lanes whose change waits for the owner's approval
 * (it is high risk, or the moderator pointed at what it adds), by issue. Their tickets are marked needs-human-review as a
 * ticket that is stuck is; what they wait for is the engine's to say.
 */
export function awaitingApproval(view: EngineView | null | undefined): Map<number, Lane> {
  return new Map((view?.lanes ?? []).filter((l) => l.state === "awaiting_approval").map((l) => [l.issue, l]));
}

/** approvalWhy says why a ticket needs the person when its change waits for approval; nothing for another ticket, whose server's word stands. */
export function approvalWhy(waiting: Map<number, Lane>, issue: number): string | undefined {
  const lane = waiting.get(issue);
  return lane ? `等你核可：${waitingWhy(undefined, lane.note)}` : undefined;
}

/** live says whether a lane is not over. */
export function live(lane: Pick<Lane, "state">): boolean {
  return lane.state !== "merged" && lane.state !== "completed" && lane.state !== "cancelled";
}

/** laneOf is the engine's lane of a ticket that is not over. */
export function laneOf(view: EngineView | null | undefined, issue: number): Lane | undefined {
  return (view?.lanes ?? []).find((l) => l.issue === issue && live(l));
}

/**
 * notTakenUp is the lane a ticket will have: one waiting to start (ready, or
 * to be written again) that the engine has no lane of yet, because it was
 * opened since the last run. Its commands wait for the next run, which takes
 * it up first. None for another ticket.
 */
export function notTakenUp(view: EngineView | null | undefined, ticket: Ticket | undefined): Lane | undefined {
  if (!ticket || laneOf(view, ticket.number)) return undefined;
  // One the engine cancelled is no ticket any more, whatever GitHub's list
  // read before says.
  if ((view?.lanes ?? []).some((l) => l.issue === ticket.number && l.state === "cancelled")) return undefined;
  if (ticket.stage !== "ready" && ticket.stage !== "rework") return undefined;
  return { issue: ticket.number, state: "ready", attempts: {}, since: "" };
}

/**
 * letGo are the commands that let a lane that waits for the person go on, by
 * what it waits for: its approval, a resume of a pause or of what needs them,
 * the release of a hold in the merge queue. A lane that does not wait for
 * them has none.
 */
export function letGo(lane: Pick<Lane, "state" | "hold">): string[] {
  if (lane.state === "awaiting_approval") return ["approve", "reject"];
  if (lane.state === "paused" || lane.state === "needs_you") return ["resume"];
  if (lane.state === "queued" && lane.hold) return ["release_merge"];
  return [];
}

/**
 * startable says which tickets a run limited to one can be given: ready to be
 * written, or sent back to be written again; and one that waits for the
 * person (its approval, a pause, what needs them, a hold) once they let it
 * go and no run took that yet. One that waits and was not let go is not:
 * the run would find nothing to do with it.
 */
export function startable(view: EngineView | null | undefined): (t: Ticket) => boolean {
  const pending = view?.pending ?? [];
  return (t) => {
    const lane = laneOf(view, t.number);
    const waits = lane ? letGo(lane) : [];
    if (waits.length > 0) return pending.some((c) => c.issue === t.number && waits.includes(c.kind));
    return t.stage === "ready" || t.stage === "rework";
  };
}

/** groupOf are the other tickets pinned in a lane's group, by number. */
export function groupOf(lane: Pick<Lane, "issue" | "pinned">, lanes: Lane[]): number[] {
  if (!lane.pinned) return [];
  return lanes
    .filter((l) => l.issue !== lane.issue && live(l) && l.pinned === lane.pinned)
    .map((l) => l.issue)
    .sort((a, b) => a - b);
}

/** personWords say what the person set of a lane: its priority, its group, its hold. */
export function personWords(lane: Lane, lanes: Lane[]): string[] {
  const out: string[] = [];
  if (lane.priority) out.push(`優先 ${lane.priority}`);
  if (lane.pinned) {
    const with_ = groupOf(lane, lanes);
    out.push(with_.length > 0 ? `和 ${with_.map((n) => `#${n}`).join("、")} 一起做` : "排在前面做");
  }
  if (lane.hold && live(lane)) out.push("先別合併");
  return out;
}

/** commandWords say a command the engine has not taken yet: what of which ticket. */
export function commandWords(c: Pick<EngineCommand, "kind" | "issue" | "args">): string {
  const what = COMMANDS[c.kind] ?? c.kind;
  if (c.kind === "pin" || c.kind === "unpin") {
    const issues = (c.args?.issues ?? "").split(",").filter(Boolean).map((n) => `#${n}`).join("、");
    return issues ? `${issues}：${what}` : what;
  }
  if (c.kind === "set_parallel") return `同時做 ${c.args?.parallel ?? "?"} 件事`;
  if (c.kind === "priority") return `工單 #${c.issue}：${c.args?.priority === "0" ? "拿掉優先" : `優先 ${c.args?.priority ?? "?"}`}`;
  return c.issue ? `工單 #${c.issue}：${what}` : what;
}

/** approvalHow says how a ticket whose change waits for approval is approved or returned: on its sheet, or in a terminal. */
export function approvalHow(issue: number): string {
  return `點開工單就能核可或退回；終端機也可以用 awkit lane approve ${issue}、awkit lane reject ${issue} --note "要改什麼"。`;
}

/** Where a ticket is in the engine's hands. */
export const LANES: Record<LaneState, StageMeta> = {
  blocked: { label: "等前面的票", tone: "muted", means: "它依賴的工單還沒合併。" },
  ready: { label: "可以開始", tone: "muted", means: "輪到它時，engine 會把它交給執行者。" },
  implementing: { label: "寫程式中", tone: "live", means: "執行者正在寫這張。" },
  checking: { label: "檢查中", tone: "live", means: "engine 在檢查改動：建置、測試、改了哪些檔案。" },
  reviewing: { label: "審查中", tone: "review", means: "PR 開好了，等著審查或正在審查。" },
  review_retry: { label: "要再審一次", tone: "review", means: "上一次審查沒做成（例如 CI 沒過，或審查出錯），會再審一次。" },
  rework: { label: "照審查意見重做", tone: "live", means: "審查要它改，或執行者上一次失敗了，等著再交給執行者。" },
  awaiting_approval: { label: "等你核可", tone: "signal", means: "審查通過了，合併前要你看過。" },
  queued: { label: "排隊合併", tone: "review", means: "審查通過，等輪到它合併。" },
  resolving: { label: "要解衝突", tone: "live", means: "它的 PR 和整合分支衝突，或落後了，等著處理。" },
  merged: { label: "已合併", tone: "go", means: "審查通過，已經合併。" },
  completed: { label: "不用改", tone: "go", means: "執行者看過之後，發現不用改任何東西。" },
  needs_you: { label: "需要你", tone: "signal", means: "只有你能決定接下來怎麼辦。" },
  paused: { label: "暫停", tone: "signal", means: "你把它暫停了：接著做之前，engine 不碰它。" },
  cancelled: { label: "取消了", tone: "muted", means: "你取消了它，或工單在 GitHub 上被關掉、拿掉了工作標籤；engine 不再做它。" },
};

/** laneMeta is where a lane is, with what resolving does to its pull request and its place in the merge queue. */
export function laneMeta(lane: Pick<Lane, "state" | "resolve" | "queue"> & Partial<Pick<Lane, "hold" | "resume" | "why">>): StageMeta {
  if (lane.state === "queued" && lane.hold)
    return { label: "先別合併", tone: "signal", means: "審查通過了，你要它先別合併：合併佇列會跳過它，按「可以合併了」才合併。" };
  if (lane.state === "paused" && lane.resume && lane.resume !== "paused") {
    const was = laneMeta({ state: lane.resume, resolve: lane.resolve });
    // The engine pauses a lane itself, and says why (its budget).
    const who = lane.why ? `engine 暫停了它：${whyWords(lane.why)}` : "你把它暫停了";
    return { label: "暫停", tone: "signal", means: `${who}（暫停前：${was.label}）。接著做之前，engine 不碰它。` };
  }
  if (lane.state === "queued" && lane.queue === 1)
    return { label: "下一個合併", tone: "review", means: "審查通過，輪到它合併：接上整合分支最新的版本、再檢查一次、等 CI，然後合併。" };
  if (lane.state === "queued" && lane.queue)
    return { label: `排隊合併，第 ${lane.queue} 個`, tone: "review", means: `審查通過，前面還有 ${lane.queue - 1} 個 PR 要先合併。` };
  if (lane.state === "resolving" && lane.resolve === "conflict")
    return { label: "PR 有衝突", tone: "live", means: "它的 PR 和整合分支衝突，等著解。" };
  if (lane.state === "resolving" && lane.resolve === "rebase")
    return { label: "PR 落後了", tone: "live", means: "整合分支有了新的改動，它的 PR 要先更新。" };
  if (lane.state === "implementing" && lane.resolve === "conflict")
    return { label: "解衝突中", tone: "live", means: "正在解它的 PR 和整合分支的衝突。" };
  if (lane.state === "implementing" && lane.resolve === "rebase")
    return { label: "更新 PR 中", tone: "live", means: "正在把它的 PR 更新到整合分支最新的樣子。" };
  return LANES[lane.state] ?? { label: lane.state, tone: "muted", means: "" };
}

/** Why a lane needs a person. */
export const WHY: Record<string, string> = {
  worker_failed: "執行者試了幾次都失敗。",
  needs_human_review: "流程把它交給你。",
  review_max_retries: "審查一直沒做成，可以再審的次數用完了。",
  conflict_max_retries: "PR 的衝突解了幾次都沒解掉。",
  no_pr: "找不到它的 PR。",
  merge_blocked: "GitHub 不讓它合併（分支保護，或必要的檢查沒過）。",
  guard_blocked: "防護擋下了要給 AI 讀的內容。",
  guard_output: "防護擋下了要寫到 GitHub 的內容。",
  invalid_ticket: "工單裡的 awk-ticket 區塊讀不懂。",
  dependency_cycle: "它依賴的工單繞成了一圈。",
  person: "有人在 GitHub 上把它標成要人處理。",
  agent_refused: "設定要 AI 遵守的限制，那個 AI 工具做不到，所以沒有執行。",
  worker_lost: "工單上寫著執行者在做，但過了時限都沒有結果。",
  diff_policy: "合併佇列把它接上整合分支最新的版本之後，改動違反了規則：改了 AWK 自己的檔案，或含有密鑰，工單又沒有允許。",
  checks_stuck: "它的 PR 的檢查（CI）沒有在時限內開始，或沒有跑完。",
  check_max_retries: "合併前的檢查（測試或 CI）沒過，退回重做的次數用完了。",
  maintainer_feedback: "維護者在 PR 上的意見還沒處理，執行者上一輪也沒有為它推修改。",
  budget: "這張工單的 AI 用量到了它的預算",
  too_many_rounds: "這張工單被送回執行者的次數超過異常規則的上限",
  usage_spike: "有一次 AI 執行用的量遠超過平常",
  guard_repeated: "同一條防護規則在好幾個步驟裡都擋下或標記了 AI 的動作",
  step_error: "它有一個步驟出錯了，engine 沒有固定的處置。",
  triage_skip: "它有一個步驟出錯了；分診建議這張工單先不做，等你決定。",
};

/** The steps of a ticket a step's error is of (engine.Step…), as the person is told them. */
export const TRIAGE_STEPS: Record<string, string> = {
  implement: "寫工單",
  check: "接回上一輪留下的派工",
  review: "審查",
  resolve: "解衝突",
  merge: "合併",
};

/** What the engine did with a ticket after the triage of a step's error (engine.Triage…). */
export const TRIAGE_ACTIONS: Record<string, string> = {
  retry: "再做一次",
  retry_with_note: "補說明後交回執行者重寫",
  rework: "補說明後退回執行者",
  needs_you: "交給你",
  skip: "建議先不做這張，等你決定",
  stopped: "那一步被停下了",
};

/** stepErrored says whether a lane waits for the person because a step of it ended with an error. */
export const stepErrored = (lane: Pick<Lane, "state" | "why">) => lane.state === "needs_you" && (lane.why === "step_error" || lane.why === "triage_skip");

/**
 * triageSaid says what the triage made of a step's error, for the ticket that waits over it: its reason where it gave
 * one that was acted on, or why it was not asked or not followed.
 */
export function triageSaid(triage: Pick<LaneTriage, "reason" | "said">): string {
  if (triage.said) return `沒有照分診做：${triage.said}。`;
  return triage.reason ? `分診的判斷：${triage.reason}` : "";
}

/** stepErrorWords says what the person can do of a ticket that waits over a step's error. */
export function stepErrorWords(lane: Pick<Lane, "why">): string {
  if (lane.why === "triage_skip")
    return "同意分診的建議，就按「不做這張」：等於取消這張工單，AWK 不再做它。不同意就按「接著做」：它從出錯的那一步重做。AWK 不會自己取消工單。";
  return "先把錯誤說的問題處理好（例如重新登入、把 Docker 開起來、確認網路），再按「接著做」：它從出錯的那一步重做，分診的次數也重新算。處理不了，可以取消這張工單。";
}

export function whyWords(why?: string): string {
  if (!why) return "";
  return WHY[why] ?? why;
}

/** goOnWords says how a paused lane goes on: one the person paused, after what they correct; one the engine paused for its budget, a step at a time. */
export function goOnWords(lane: Pick<Lane, "why">): string {
  if (lane.why === "budget") return "按「接著做」讓它再做一步；那一步做完仍超過預算，就再暫停。要讓它一路做完，把專案設定的 engine.budget 調高。";
  if (lane.why && ANOMALIES.has(lane.why)) {
    return "engine 覺得這張工單不對勁，停下來等你看：工單 issue 上的留言說了發現什麼、要看哪裡。看過之後按「接著做」，這條規則從頭算；要改做法，先「補說明」。";
  }
  return "要修正的地方處理好之後按「接著做」；被停下的那一步會從頭再做，用的是最新的工單與說明。";
}

/**
 * usdWords says a cost. One too small to show as a cent (a run of the judge
 * costs a fraction of one) is said to be under a cent, not $0.00: it is not
 * free.
 */
export function usdWords(usd: number): string {
  return usd > 0 && usd < 0.005 ? "不到 $0.01" : `$${usd.toFixed(2)}`;
}

/**
 * spentWords says what runs of agents used in all: the cost reported, the
 * minutes, the tokens, and the runs whose cost is not known. None reported
 * is no $0.00: it is not known.
 */
export function spentWords(s: Spent): string {
  const unknown = s.unknown ?? 0;
  const parts = [unknown > 0 && unknown === s.runs ? "金額不明" : usdWords(s.cost_usd), minutesWords(s.duration_ms / 60000)];
  const tokensIn = s.input_tokens ?? 0;
  const tokensOut = s.output_tokens ?? 0;
  if (tokensIn > 0 || tokensOut > 0) parts.push(`token 進 ${tokenWords(tokensIn)}、出 ${tokenWords(tokensOut)}`);
  let out = parts.join("，");
  if (unknown > 0 && unknown < s.runs) out += `；另有 ${unknown} 次的金額不明`;
  return out;
}

/** One bound of a budget, and how much of it was used: ratio is the share, 1 or more when it is reached. */
export interface BudgetUse {
  what: "金額" | "時間";
  used: string;
  bound: string;
  ratio: number;
}

/** budgetUse is each bound a budget sets, with what was spent of it; none when it sets none. */
export function budgetUse(s: Spent | undefined, usd: number, minutes: number): BudgetUse[] {
  const out: BudgetUse[] = [];
  const cost = s?.cost_usd ?? 0;
  const ran = (s?.duration_ms ?? 0) / 60000;
  if (usd > 0) out.push({ what: "金額", used: `$${cost.toFixed(2)}`, bound: `$${usd.toFixed(2)}`, ratio: cost / usd });
  if (minutes > 0) out.push({ what: "時間", used: minutesWords(ran), bound: `${minutes} 分鐘`, ratio: ran / minutes });
  return out;
}

/** budgetWords says a budget shortly: "$5.00、60 分鐘"; nothing when it sets none. */
export function budgetWords(usd: number, minutes: number): string {
  return [usd > 0 ? `$${usd.toFixed(2)}` : "", minutes > 0 ? `${minutes} 分鐘` : ""].filter(Boolean).join("、");
}

/** The whys of a lane the engine paused for an anomaly rule (engine.anomalies). */
const ANOMALIES = new Set(["too_many_rounds", "usage_spike", "guard_repeated"]);

/** tokenWords says a count of tokens shortly: 613k, 1.2M. */
export function tokenWords(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${Math.round(n / 1_000)}k`;
  return String(n);
}

/** minutesWords says a number of minutes shortly: under one is said as such. */
export function minutesWords(minutes: number): string {
  return minutes >= 1 ? `${Math.round(minutes)} 分鐘` : "不到 1 分鐘";
}

/** spendWords says what a run of an agent used: its time, its tokens, and its cost when its backend reported one (Codex does not). */
export function spendWords(s: Record<string, unknown> | undefined): string {
  const minutes = Number(s?.duration_ms ?? 0) / 60000;
  const parts = [minutesWords(minutes)];
  const tokensIn = Number(s?.input_tokens ?? 0);
  const tokensOut = Number(s?.output_tokens ?? 0);
  if (tokensIn > 0 || tokensOut > 0) parts.push(`token 進 ${tokenWords(tokensIn)}、出 ${tokenWords(tokensOut)}`);
  parts.push(s?.cost_known === true ? usdWords(Number(s?.cost_usd ?? 0)) : "金額不明");
  return parts.join("，");
}

/** stepWords says what the engine does in a step, with the ticket's title when it is known: "" for a step that ends the run. */
export function stepWords(step: EngineStep, title?: string): string {
  const ticket = `工單 #${step.issue ?? "?"}${title ? `「${title}」` : ""}`;
  // 「#5 的」 is spaced as a number is; 「」的」 is not.
  const pr = `${title ? "" : " "}的 PR #${step.pr ?? "?"}`;
  switch (step.action) {
    case "merge_pr":
      return `合併佇列正在合併${ticket}${pr}`;
    case "review_pr":
      return `審查者正在審${ticket}${pr}`;
    case "dispatch_worker":
      if (step.merge === "conflict") return `正在解${ticket}${pr} 和整合分支的衝突`;
      if (step.merge === "rebase") return `正在把${ticket}${pr} 更新到整合分支最新的樣子`;
      return `執行者正在寫${ticket}`;
    case "check_result":
      return `執行者正在寫${ticket}`;
    default:
      return "";
  }
}

/** workingSteps are what the engine is doing: the steps of its run that work on a lane, the oldest first. */
export function workingSteps(run?: EngineRun): EngineStep[] {
  return (run?.steps ?? []).filter((s) => stepWords(s) !== "");
}

/** How a run of the engine ended, by the reason it ended with. */
const ENDED: Record<string, string> = {
  all_tasks_complete: "上一輪做完了：沒有可以做的工單了。",
  user_stopped: "上一輪照你的要求停了。",
  interrupted: "上一輪被中斷了。",
  needs_human_review: "上一輪停了：能做的都做完了，剩下的工單需要你。",
  escalation_triggered: "上一輪停了：有工單需要你。",
  review_max_retries: "上一輪停了：有張工單的審查一直沒做成，次數用完了。",
  worker_failed: "上一輪停了：能做的都做完了，剩下的工單執行者試了幾次都失敗。",
  max_failures: "上一輪停了：有張工單的執行者試了幾次都失敗。",
  invalid_ticket: "上一輪停了：有張工單的內容讀不懂。",
  blocked_by_dependencies: "上一輪停了：開著的工單都在等還沒做完的工單。",
  no_actionable_tasks: "上一輪停了：開著的工單都不能做。",
  max_loop_reached: "上一輪停了：到了一輪的次數上限，可能有張工單一直在繞圈。",
  max_consecutive_failures: "上一輪停了：連續失敗太多次。",
  config_not_found: "上一輪停了：讀不到專案的設定。",
  config_invalid: "上一輪停了：專案的設定不能用。",
  github_api_error: "上一輪停了：問不到 GitHub。",
  error_exit: "上一輪出錯停下來了。看下面的輸出和活動紀錄，找出原因。",
  budget_exhausted: "上一輪停了：這一輪的預算用完了，還有工單沒做完。要再做，把專案設定的 engine.budget 調高。",
};

export function endedWords(reason: string): string {
  return ENDED[reason] ?? `上一輪結束了（${reason}）。`;
}

/** Why a decision stops, as the shadow's differences say it. */
const STOPS: Record<string, string> = {
  needs_human_review: "等人處理",
  worker_failed: "執行者失敗的次數用完了",
  review_max_retries: "審查的次數用完了",
};

/** decisionWords says what one side of the shadow decided. */
export function decisionWords(d: Decision | null): string {
  if (!d) return "手上沒有票，接著挑下一張";
  const ticket = `工單 #${d.issue_number}`;
  const pr = `PR #${d.pr_number}`;
  switch (d.next_action) {
    case "merge_pr":
      return `合併${ticket} 的 ${pr}`;
    case "review_pr":
      return `審查${ticket} 的 ${pr}`;
    case "dispatch_worker":
      if (d.merge_issue === "conflict") return `解${ticket} 的 ${pr} 的衝突`;
      if (d.merge_issue === "rebase") return `把${ticket} 的 ${pr} 更新到整合分支`;
      return `把${ticket} 交給執行者`;
    case "check_result":
      return `看${ticket} 的執行者做完了沒`;
    case "all_complete":
      return "全部做完了";
    case "none": {
      const why = d.exit_reason ? `停下來，${STOPS[d.exit_reason] ?? d.exit_reason}` : "停下來";
      return d.issue_number ? `${ticket}：${why}` : why;
    }
    default:
      return d.issue_number ? `${d.next_action} ${ticket}` : d.next_action;
  }
}

/** What moved a lane, as a transition of the activity says it. */
export const CAUSES: Record<string, string> = {
  opened: "開始追蹤",
  imported: "從工單的標籤接手",
  unblocked: "等的工單合併了",
  blocked: "等的工單又打開了",
  dispatched: "交給執行者",
  implemented: "PR 開好了",
  no_changes: "執行者發現不用改",
  implement_failed: "執行者沒做成",
  resolve_failed: "衝突沒解成",
  checked: "檢查通過",
  check_failed: "檢查沒過",
  approved: "審查通過",
  changes_requested: "審查要求修改",
  review_failed: "審查沒做成",
  review_retried: "再審一次",
  conflicting: "和整合分支衝突或落後",
  resolved: "衝突解好了",
  approval_needed: "要你核可",
  owner_approved: "你核可了",
  owner_returned: "你退回了",
  merged: "合併了",
  landed: "改動已經進了整合分支",
  escalated: "交給你",
  released: "你放行了",
  paused: "暫停",
  resumed: "接著做",
  cancelled: "取消",
  reopened: "工單重新打開",
  interrupted: "正在做的那一步被停下，回到這一步之前",
  triaged: "那一步出錯，照分診的判斷繼續",
  prioritized: "調了優先順序",
  pinned: "排進一起做的組",
  unpinned: "拿出一起做的組",
  held: "先別合併",
  hold_released: "可以合併了",
};

/** How a run of the engine ended, in a line of the activity. */
const RUN_ENDS: Record<string, string> = {
  all_tasks_complete: "工單都做完了",
  user_stopped: "照你的要求停了",
  interrupted: "被中斷了",
  needs_human_review: "能做的都做完了，剩下的工單需要你",
  worker_failed: "能做的都做完了，剩下的工單執行者試了幾次都失敗",
  review_max_retries: "有張工單的審查次數用完了",
  budget_exhausted: "這一輪的預算用完了",
};

export function runEndWords(reason: string): string {
  return RUN_ENDS[reason] ?? reason;
}

/** Who gave the engine a command. */
export function byWords(by: string): string {
  if (by === "the workbench") return "工作台";
  // A command of a draft the interpreter made of the person's plain words, which they confirmed (engine.ByWords).
  if (by === "the workbench (your words)") return "工作台，照你說的話";
  if (by === "awkit lane") return "終端機";
  return by;
}

/** The kinds of command the engine takes. */
export const COMMANDS: Record<string, string> = {
  stop: "收尾後停",
  stop_now: "立刻停",
  approve: "核可",
  reject: "退回",
  pause: "暫停",
  resume: "接著做",
  cancel: "取消",
  note: "補說明",
  priority: "調優先",
  pin: "一起做",
  unpin: "拿出一起做的組",
  hold_merge: "先別合併",
  release_merge: "可以合併了",
  set_parallel: "改同時做幾件事",
};

/** The roles of the agents the engine runs, by who the activity says did it. */
export const ROLES: Record<string, string> = {
  reviewer: "審查",
  resolver: "解衝突",
  tester: "測試者",
  implementer: "執行者",
  // The judge of guardrails.injection: it reads what the others are about to be given.
  judge: "判讀者",
  // The triage of a step's error: it says what becomes of the ticket.
  triage: "分診",
  // The interpreter of the person's plain words: it drafts commands of them.
  interpreter: "白話指令",
};

/** The differences between the two the comparison knows the reason of. */
export const KNOWN: Record<string, string> = {
  order: "兩張工單的狀態一樣，兩邊先挑了不同的一張",
  check_first: "engine 先看執行者有沒有留下結果，主控直接再派一次",
  queue: "engine 用合併佇列合併審查通過的 PR；主控沒有合併佇列，會再審一次",
  lane_stop: "需要你的工單，engine 只停那一張、其他照做；主控會停下整輪",
  paused: "你暫停的工單 engine 不碰；主控只看標籤，會照暫停前的樣子做下去",
};
