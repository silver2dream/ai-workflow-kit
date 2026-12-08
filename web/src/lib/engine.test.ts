import { describe, expect, it } from "vitest";
import type { Decision, EngineView, Lane, LaneState, Ticket } from "./api";
import {
  approvalHow,
  approvalWhy,
  awaitingApproval,
  byWords,
  CAUSES,
  commandWords,
  COMMANDS,
  decisionWords,
  endedWords,
  budgetUse,
  budgetWords,
  goOnWords,
  groupOf,
  minutesWords,
  spendWords,
  spentWords,
  usdWords,
  KNOWN,
  laneMeta,
  laneOf,
  LANES,
  letGo,
  live,
  notTakenUp,
  personWords,
  ROLES,
  runEndWords,
  startable,
  stepErrored,
  stepErrorWords,
  stepWords,
  TRIAGE_ACTIONS,
  TRIAGE_STEPS,
  triageSaid,
  WHY,
  whyWords,
  workingSteps,
} from "./engine";
import { titleOf } from "./tickets";
import { counts } from "@/pages/run/Lanes";

const decision = (d: Partial<Decision>): Decision => ({ next_action: "none", issue_number: 0, pr_number: 0, exit_reason: "", merge_issue: "", ...d });

describe("engine words", () => {
  it("says every state of a lane, and keeps the signal's yellow for what needs the person", () => {
    const states: LaneState[] = ["blocked", "ready", "implementing", "checking", "reviewing", "review_retry", "rework", "awaiting_approval", "queued", "resolving", "merged", "completed", "needs_you", "paused", "cancelled"];
    for (const s of states) {
      expect(LANES[s].label, s).toBeTruthy();
      expect(LANES[s].means, s).toBeTruthy();
      expect(LANES[s].tone === "signal", s).toBe(s === "needs_you" || s === "awaiting_approval" || s === "paused");
    }
    expect(laneMeta({ state: "resolving", resolve: "conflict" }).label).toBe("PR 有衝突");
    expect(laneMeta({ state: "resolving", resolve: "rebase" }).label).toBe("PR 落後了");
    expect(laneMeta({ state: "implementing", resolve: "conflict" }).label).toBe("解衝突中");
    expect(laneMeta({ state: "implementing", resolve: "rebase" }).label).toBe("更新 PR 中");
    expect(laneMeta({ state: "implementing" }).label).toBe("寫程式中");
    expect(laneMeta({ state: "sideways" as LaneState }).label).toBe("sideways");
    // A lane in the merge queue says its place.
    expect(laneMeta({ state: "queued", queue: 1 }).label).toBe("下一個合併");
    expect(laneMeta({ state: "queued", queue: 3 }).label).toBe("排隊合併，第 3 個");
    expect(laneMeta({ state: "queued", queue: 3 }).means).toContain("前面還有 2 個");
    expect(laneMeta({ state: "queued" }).label).toBe("排隊合併");
    // One the person holds says so, wherever it is in the queue; one they
    // paused says where it was.
    expect(laneMeta({ state: "queued", queue: 1, hold: true })).toMatchObject({ label: "先別合併", tone: "signal" });
    expect(laneMeta({ state: "reviewing", hold: true }).label).toBe("審查中");
    expect(laneMeta({ state: "paused", resume: "resolving", resolve: "rebase" }).means).toBe("你把它暫停了（暫停前：PR 落後了）。接著做之前，engine 不碰它。");
    expect(laneMeta({ state: "paused" }).means).toBe(LANES.paused.means);
    // One the engine paused for its budget says so.
    expect(laneMeta({ state: "paused", resume: "reviewing", why: "budget" }).means).toBe("engine 暫停了它：這張工單的 AI 用量到了它的預算（暫停前：審查中）。接著做之前，engine 不碰它。");
    expect(endedWords("budget_exhausted")).toContain("這一輪的預算用完了");
    expect(runEndWords("budget_exhausted")).toBe("這一輪的預算用完了");
    // It goes on a step at a time; one the person paused, after what they correct.
    expect(goOnWords({ why: "budget" })).toContain("再做一步");
    expect(goOnWords({ why: "budget" })).toContain("engine.budget");
    expect(goOnWords({})).toContain("被停下的那一步會從頭再做");
    // One the engine paused for an anomaly rule waits for the person to look.
    for (const why of ["too_many_rounds", "usage_spike", "guard_repeated"]) {
      expect(goOnWords({ why })).toContain("這條規則從頭算");
      expect(laneMeta({ state: "paused", resume: "rework", why }).means).toContain(`engine 暫停了它：${whyWords(why)}`);
      expect(whyWords(why)).not.toBe(why);
    }
  });

  it("says every command, cause and known difference of 2.6", () => {
    for (const kind of ["pause", "resume", "cancel", "note", "priority", "pin", "unpin", "hold_merge", "release_merge", "set_parallel", "approve", "reject"]) {
      expect(COMMANDS[kind], kind).toBeTruthy();
    }
    for (const cause of ["interrupted", "pinned", "unpinned", "held", "hold_released"]) {
      expect(CAUSES[cause], cause).toBeTruthy();
    }
    expect(KNOWN.paused && KNOWN.lane_stop).toBeTruthy();
    expect(byWords("awkit lane")).toBe("終端機");
    // A command of a draft made of the person's plain words (engine.ByWords).
    expect(byWords("the workbench (your words)")).toBe("工作台，照你說的話");
    expect(byWords("the workbench")).toBe("工作台");
    expect(commandWords({ kind: "pause", issue: 5 })).toBe("工單 #5：暫停");
    expect(commandWords({ kind: "priority", issue: 5, args: { priority: "2" } })).toBe("工單 #5：優先 2");
    expect(commandWords({ kind: "priority", issue: 5, args: { priority: "0" } })).toBe("工單 #5：拿掉優先");
    expect(commandWords({ kind: "pin", args: { issues: "3,5" } })).toBe("#3、#5：一起做");
    expect(commandWords({ kind: "set_parallel", args: { parallel: "3" } })).toBe("同時做 3 件事");
    expect(commandWords({ kind: "dance", issue: 5 })).toBe("工單 #5：dance");
  });

  it("says what the person set of a lane, and who is done with it", () => {
    const at = "2026-11-30T09:00:00Z";
    const lane = (issue: number, more: Partial<Lane> = {}): Lane => ({ issue, state: "ready", attempts: {}, since: at, ...more });
    const lanes = [lane(3, { pinned: at, priority: 2 }), lane(5, { pinned: at }), lane(7, { pinned: at, state: "merged" }), lane(8, { pinned: "2026-11-30T10:00:00Z", hold: true }), lane(9, { hold: true, state: "merged" })];
    expect(groupOf(lanes[0], lanes)).toEqual([5]);
    expect(personWords(lanes[0], lanes)).toEqual(["優先 2", "和 #5 一起做"]);
    expect(personWords(lanes[3], lanes)).toEqual(["排在前面做", "先別合併"]);
    expect(personWords(lanes[4], lanes)).toEqual([]);
    expect(live(lanes[2])).toBe(false);
    const view = { going: false, lanes, earlier: 0, limits: { failures: 3, reviews: 3, conflicts: 3 }, pending: [], replies: [] } as EngineView;
    expect(laneOf(view, 5)?.issue).toBe(5);
    expect(laneOf(view, 7)).toBeUndefined();
    expect(letGo({ state: "queued", hold: true })).toEqual(["release_merge"]);
    expect(letGo({ state: "queued" })).toEqual([]);
    expect(letGo({ state: "paused" })).toEqual(["resume"]);
    // A ticket opened since the last run, waiting to start, has a lane to
    // come; one the engine has, or one under way, has none.
    const t = (number: number, stage: Ticket["stage"]): Ticket => ({ number, title: `#${number}`, stage });
    expect(notTakenUp(view, t(11, "ready"))).toMatchObject({ issue: 11, state: "ready" });
    expect(notTakenUp(view, t(11, "rework"))?.issue).toBe(11);
    expect(notTakenUp(view, t(5, "ready"))).toBeUndefined();
    expect(notTakenUp(view, t(11, "in_progress"))).toBeUndefined();
    expect(notTakenUp(view, undefined)).toBeUndefined();
    // One whose lane is over is taken up again by the next run; one the
    // engine cancelled is no ticket.
    expect(notTakenUp(view, t(7, "ready"))?.issue).toBe(7);
    const cancelled = { ...view, lanes: [...lanes, lane(12, { state: "cancelled" })] } as EngineView;
    expect(notTakenUp(cancelled, t(12, "ready"))).toBeUndefined();
  });

  it("says why a lane needs the person, for every reason the engine has", () => {
    for (const why of ["worker_failed", "needs_human_review", "review_max_retries", "conflict_max_retries", "no_pr", "merge_blocked", "guard_blocked", "guard_output", "invalid_ticket", "dependency_cycle", "person", "agent_refused", "worker_lost", "diff_policy", "checks_stuck", "check_max_retries", "maintainer_feedback"]) {
      expect(WHY[why], why).toBeTruthy();
    }
    expect(whyWords("something_new")).toBe("something_new");
    expect(whyWords(undefined)).toBe("");
  });

  it("says a step's error, what the triage made of it, and what the person can do", () => {
    for (const why of ["step_error", "triage_skip"]) {
      expect(WHY[why], why).toBeTruthy();
      expect(stepErrored({ state: "needs_you", why })).toBe(true);
      // Only while it waits for the person over it.
      expect(stepErrored({ state: "paused", why })).toBe(false);
      expect(stepErrored({ state: "reviewing", why })).toBe(false);
    }
    expect(stepErrored({ state: "needs_you", why: "merge_blocked" })).toBe(false);
    expect(stepErrored({ state: "needs_you" })).toBe(false);
    // Every step and every outcome the engine has (internal/engine/triage.go).
    for (const step of ["implement", "check", "review", "resolve", "merge"]) expect(TRIAGE_STEPS[step], step).toBeTruthy();
    for (const did of ["retry", "retry_with_note", "rework", "needs_you", "skip", "stopped"]) expect(TRIAGE_ACTIONS[did], did).toBeTruthy();
    expect(CAUSES.triaged).toBeTruthy();
    expect(ROLES.triage).toBe("分診");
    expect(ROLES.interpreter).toBe("白話指令");
    expect(triageSaid({ reason: "網路一時連不上。" })).toBe("分診的判斷：網路一時連不上。");
    // What kept the triage from being followed is said in its place, whatever it had answered.
    expect(triageSaid({ reason: "再試一次。", said: "這張工單已經分診 3 次，到上限了" })).toBe("沒有照分診做：這張工單已經分診 3 次，到上限了。");
    expect(triageSaid({})).toBe("");
    // A skip is the person's: agreeing cancels the ticket, and nothing is cancelled for them.
    expect(stepErrorWords({ why: "triage_skip" })).toContain("「不做這張」");
    expect(stepErrorWords({ why: "triage_skip" })).toContain("AWK 不會自己取消工單");
    expect(stepErrorWords({ why: "triage_skip" })).toContain("從出錯的那一步重做");
    expect(stepErrorWords({ why: "step_error" })).toContain("從出錯的那一步重做");
    expect(stepErrorWords({ why: "step_error" })).not.toContain("不做這張");
  });

  it("says what the engine does in a step, with the ticket's title beside its number", () => {
    expect(stepWords({ action: "review_pr", issue: 5, pr: 12, since: "" })).toBe("審查者正在審工單 #5 的 PR #12");
    expect(stepWords({ action: "review_pr", issue: 5, pr: 12, since: "" }, "顯示房間代碼")).toBe("審查者正在審工單 #5「顯示房間代碼」的 PR #12");
    expect(stepWords({ action: "dispatch_worker", issue: 5, since: "" })).toBe("執行者正在寫工單 #5");
    expect(stepWords({ action: "check_result", issue: 5, since: "" }, "開場")).toBe("執行者正在寫工單 #5「開場」");
    expect(stepWords({ action: "dispatch_worker", issue: 5, pr: 12, merge: "conflict", since: "" })).toBe("正在解工單 #5 的 PR #12 和整合分支的衝突");
    expect(stepWords({ action: "dispatch_worker", issue: 5, pr: 12, merge: "rebase", since: "" })).toBe("正在把工單 #5 的 PR #12 更新到整合分支最新的樣子");
    expect(stepWords({ action: "merge_pr", issue: 5, pr: 12, since: "" })).toBe("合併佇列正在合併工單 #5 的 PR #12");
    expect(stepWords({ action: "merge_pr", issue: 5, pr: 12, since: "" }, "開場")).toBe("合併佇列正在合併工單 #5「開場」的 PR #12");
    // A step that ends the run, or settles a lane on the way, is no work on it.
    expect(stepWords({ action: "none", issue: 5, since: "" })).toBe("");
    expect(stepWords({ action: "all_complete", since: "" })).toBe("");
  });

  it("lists the steps that work on a lane, as the run file has them: lanes run side by side", () => {
    const run = (steps?: { action: string; issue?: number }[]) => ({ pid: 1, host: "h", started: "", beat: "", steps: steps?.map((s) => ({ ...s, since: "" })) });
    expect(workingSteps(undefined)).toEqual([]);
    expect(workingSteps(run(undefined))).toEqual([]);
    expect(workingSteps(run([{ action: "review_pr", issue: 5 }, { action: "none", issue: 7 }, { action: "dispatch_worker", issue: 3 }])).map((s) => s.issue)).toEqual([5, 3]);
    expect(workingSteps(run([{ action: "all_complete" }]))).toEqual([]);
    expect(workingSteps(run([{ action: "merge_pr", issue: 4 }, { action: "review_pr", issue: 5 }])).map((s) => s.issue)).toEqual([4, 5]);
  });

  it("says how a run of the engine ended, and keeps a reason it does not know", () => {
    expect(endedWords("all_tasks_complete")).toBe("上一輪做完了：沒有可以做的工單了。");
    expect(endedWords("needs_human_review")).toBe("上一輪停了：能做的都做完了，剩下的工單需要你。");
    expect(endedWords("user_stopped")).toBe("上一輪照你的要求停了。");
    expect(endedWords("something_new")).toBe("上一輪結束了（something_new）。");
    expect(runEndWords("needs_human_review")).toBe("能做的都做完了，剩下的工單需要你");
    expect(runEndWords("worker_failed")).toBe("能做的都做完了，剩下的工單執行者試了幾次都失敗");
  });

  it("says each side's decision of the shadow", () => {
    expect(decisionWords(null)).toBe("手上沒有票，接著挑下一張");
    expect(decisionWords(decision({ next_action: "review_pr", issue_number: 5, pr_number: 12 }))).toBe("審查工單 #5 的 PR #12");
    expect(decisionWords(decision({ next_action: "dispatch_worker", issue_number: 5, pr_number: 12, merge_issue: "conflict" }))).toBe("解工單 #5 的 PR #12 的衝突");
    expect(decisionWords(decision({ next_action: "dispatch_worker", issue_number: 5 }))).toBe("把工單 #5 交給執行者");
    expect(decisionWords(decision({ next_action: "check_result", issue_number: 5 }))).toBe("看工單 #5 的執行者做完了沒");
    expect(decisionWords(decision({ next_action: "none", issue_number: 7, exit_reason: "needs_human_review" }))).toBe("工單 #7：停下來，等人處理");
    expect(decisionWords(decision({ next_action: "none", exit_reason: "max_loop_reached" }))).toBe("停下來，max_loop_reached");
    expect(decisionWords(decision({ next_action: "all_complete" }))).toBe("全部做完了");
    expect(decisionWords(decision({ next_action: "merge_pr", issue_number: 5, pr_number: 12 }))).toBe("合併工單 #5 的 PR #12");
    expect(KNOWN.order && KNOWN.check_first && KNOWN.queue).toBeTruthy();
  });
});

describe("a change that waits for its owner", () => {
  it("is found among the lanes, and said instead of its label's word", () => {
    const lane = (issue: number, state: LaneState): Lane => ({ issue, state, attempts: {}, since: "2026-11-28T10:00:00Z" });
    const view: EngineView = {
      going: false,
      lanes: [lane(7, "awaiting_approval"), lane(2, "needs_you"), lane(8, "awaiting_approval"), lane(3, "merged")],
      earlier: 0,
      limits: { failures: 3, reviews: 3, conflicts: 3 },
      pending: [],
      replies: [],
    };
    const waiting = awaitingApproval(view);
    expect([...waiting.keys()]).toEqual([7, 8]);
    expect(approvalWhy(waiting, 7)).toBe("等你核可：改動有風險，合併前要你看過。");
    // Its own note says why it waits: the moderator, or both.
    const moderated = new Map([[9, { ...lane(9, "awaiting_approval"), note: "high risk: the moderator pointed at 2 places in what it adds to the product's content (data/text/items.csv)" }]]);
    expect(approvalWhy(moderated, 9)).toBe("等你核可：內容審核在它新增的產品內容裡標出了東西，合併前要你看過。");
    const both = new Map([[9, { ...lane(9, "awaiting_approval"), note: "high risk: its ticket says its risk is high; the moderator pointed at 1 place in what it adds to the product's content (a.csv)" }]]);
    expect(approvalWhy(both, 9)).toBe("等你核可：改動有風險，內容審核也在它新增的產品內容裡標出了東西，合併前要你看過。");
    expect(approvalWhy(waiting, 2)).toBeUndefined();
    expect(awaitingApproval(undefined).size).toBe(0);
    expect(approvalHow(7)).toBe('點開工單就能核可或退回；終端機也可以用 awkit lane approve 7、awkit lane reject 7 --note "要改什麼"。');
  });

  it("can be started alone once the owner approved or returned it and no run took that yet", () => {
    const lane = (issue: number, state: LaneState): Lane => ({ issue, state, attempts: {}, since: "2026-11-28T10:00:00Z" });
    const ticket = (number: number, stage: Ticket["stage"]): Ticket => ({ number, title: `#${number}`, stage });
    const command = (kind: string, issue?: number) => ({ id: `c-${kind}-${issue}`, kind, issue, by: "the workbench", at: "" });
    const view: EngineView = {
      going: false,
      lanes: [
        lane(7, "awaiting_approval"), lane(8, "awaiting_approval"), lane(9, "awaiting_approval"), lane(2, "needs_you"),
        // Paused with its labels as they were: let go, or not; held in the
        // queue, let go; and a resume of one that does not wait.
        lane(10, "paused"), lane(11, "paused"), { ...lane(12, "queued"), hold: true }, lane(13, "needs_you"), lane(14, "ready"),
      ],
      earlier: 0,
      limits: { failures: 3, reviews: 3, conflicts: 3 },
      pending: [command("approve", 7), command("reject", 8), command("stop"), command("approve", 2), command("resume", 10), command("release_merge", 12), command("resume", 13), command("release_merge", 11)],
      replies: [],
    };
    const can = startable(view);
    const shown = [
      ticket(1, "ready"), ticket(3, "rework"), ticket(4, "in_review"), ticket(7, "needs_you"), ticket(8, "needs_you"), ticket(9, "needs_you"), ticket(2, "needs_you"),
      ticket(10, "ready"), ticket(11, "ready"), ticket(12, "in_review"), ticket(13, "needs_you"), ticket(14, "ready"),
    ]
      .filter(can)
      .map((t) => t.number);
    expect(shown).toEqual([1, 3, 7, 8, 10, 12, 13, 14]);
    expect([ticket(1, "ready"), ticket(7, "needs_you")].filter(startable(undefined)).map((t) => t.number)).toEqual([1]);
  });
});

describe("what the agents used", () => {
  it("says the cost reported, the minutes, the tokens, and the runs whose cost is not known; none reported is no $0.00", () => {
    expect(spentWords({ runs: 3, duration_ms: 25 * 60000, input_tokens: 1_250_000, output_tokens: 4_500, cost_usd: 0.45, unknown: 2 })).toBe(
      "$0.45，25 分鐘，token 進 1.3M、出 5k；另有 2 次的金額不明",
    );
    expect(spentWords({ runs: 1, duration_ms: 164_000, input_tokens: 742_835, output_tokens: 3_245, cost_usd: 0, unknown: 1 })).toBe("金額不明，3 分鐘，token 進 743k、出 3k");
    expect(spentWords({ runs: 1, duration_ms: 20_000, cost_usd: 0.2 })).toBe("$0.20，不到 1 分鐘");
    expect(minutesWords(0.4)).toBe("不到 1 分鐘");
  });

  it("says a cost under a cent as under a cent, not as nothing", () => {
    // A run of the judge: a fraction of a cent.
    expect(usdWords(0.0021)).toBe("不到 $0.01");
    expect(usdWords(0.0049)).toBe("不到 $0.01");
    // From half a cent it rounds to a cent; a cost of 0 that was reported is $0.00.
    expect(usdWords(0.005)).toBe("$0.01");
    expect(usdWords(0)).toBe("$0.00");
    expect(usdWords(1.5)).toBe("$1.50");
    expect(spendWords({ role: "judge", duration_ms: 4100, input_tokens: 2900, output_tokens: 41, cost_usd: 0.0021, cost_known: true })).toBe("不到 1 分鐘，token 進 3k、出 41，不到 $0.01");
    expect(spendWords({ duration_ms: 4100, cost_usd: 0, cost_known: true })).toBe("不到 1 分鐘，$0.00");
    expect(spendWords({ duration_ms: 4100, cost_usd: 0.0021 })).toBe("不到 1 分鐘，金額不明");
    expect(spentWords({ runs: 2, duration_ms: 8000, cost_usd: 0.0042 })).toBe("不到 $0.01，不到 1 分鐘");
  });

  it("says each bound a budget sets, with what was used of it; none when it sets none", () => {
    const s = { runs: 2, duration_ms: 48 * 60000, cost_usd: 1.5 };
    expect(budgetUse(s, 0, 0)).toEqual([]);
    expect(budgetUse(s, 2, 60)).toEqual([
      { what: "金額", used: "$1.50", bound: "$2.00", ratio: 0.75 },
      { what: "時間", used: "48 分鐘", bound: "60 分鐘", ratio: 0.8 },
    ]);
    // Past it: the share says so.
    expect(budgetUse(s, 1, 0)[0].ratio).toBe(1.5);
    // Nothing spent yet: all of it is left.
    expect(budgetUse(undefined, 0, 30)).toEqual([{ what: "時間", used: "不到 1 分鐘", bound: "30 分鐘", ratio: 0 }]);
    expect(budgetWords(5, 60)).toBe("$5.00、60 分鐘");
    expect(budgetWords(0, 1)).toBe("1 分鐘");
    expect(budgetWords(0, 0)).toBe("");
  });
});

describe("lane rows", () => {
  it("lists only the counts a lane used, of its limits", () => {
    const limits = { failures: 3, reviews: 3, conflicts: 2, checks: 4, rounds: 3 };
    expect(counts({ issue: 1, state: "reviewing", attempts: {}, since: "" }, limits)).toEqual([]);
    expect(counts({ issue: 1, state: "reviewing", attempts: { failures: 1, reviews: 2, conflicts: 2, checks: 1 }, since: "" }, limits)).toEqual([
      "執行者失敗 1／3 次",
      "重新審查 2／3 次",
      "送去解衝突 2／2 次",
      "合併前的檢查沒過 1／4 次",
    ]);
    expect(counts({ issue: 1, state: "rework", attempts: { rounds: 2 }, since: "" }, limits)).toEqual(["送回執行者 2／3 次"]);
    // The rule off: no limit.
    expect(counts({ issue: 1, state: "rework", attempts: { rounds: 2 }, since: "" }, { ...limits, rounds: 0 })).toEqual(["送回執行者 2 次"]);
    // The errors of its steps that were triaged, of how often they may be.
    expect(counts({ issue: 1, state: "reviewing", attempts: { triages: 2 }, since: "" }, { ...limits, triages: 3 })).toEqual(["步驟出錯後分診 2／3 次"]);
    expect(counts({ issue: 1, state: "rework", attempts: { rounds: 1, triages: 1 }, since: "" }, { ...limits, triages: 3 })).toEqual(["送回執行者 1／3 次", "步驟出錯後分診 1／3 次"]);
    // A server that names no limit of them: the count alone.
    expect(counts({ issue: 1, state: "reviewing", attempts: { triages: 2 }, since: "" }, limits)).toEqual(["步驟出錯後分診 2 次"]);
  });

  it("finds a ticket's title among the open ones, then the done ones", () => {
    const tickets = { tickets: { open: [{ number: 5, title: "open one", stage: "in_review" as const }], done: 1, done_titles: { "8": "done one" } }, stages: [], asked_at: "" };
    expect(titleOf(tickets, 5)).toBe("open one");
    expect(titleOf(tickets, 8)).toBe("done one");
    expect(titleOf(tickets, 9)).toBeUndefined();
    expect(titleOf(undefined, 5)).toBeUndefined();
  });
});
