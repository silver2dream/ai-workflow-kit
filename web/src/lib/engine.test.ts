import { describe, expect, it } from "vitest";
import type { Decision, EngineView, Lane, LaneState, Ticket } from "./api";
import { approvalHow, approvalWhy, awaitingApproval, decisionWords, endedWords, KNOWN, laneMeta, LANES, runEndWords, startable, stepWords, WHY, whyWords, workingSteps } from "./engine";
import { titleOf } from "./tickets";
import { counts } from "@/pages/run/Lanes";

const decision = (d: Partial<Decision>): Decision => ({ next_action: "none", issue_number: 0, pr_number: 0, exit_reason: "", merge_issue: "", ...d });

describe("engine words", () => {
  it("says every state of a lane, and keeps the signal's yellow for what needs the person", () => {
    const states: LaneState[] = ["blocked", "ready", "implementing", "checking", "reviewing", "review_retry", "rework", "awaiting_approval", "queued", "resolving", "merged", "completed", "needs_you", "paused", "cancelled"];
    for (const s of states) {
      expect(LANES[s].label, s).toBeTruthy();
      expect(LANES[s].means, s).toBeTruthy();
      expect(LANES[s].tone === "signal", s).toBe(s === "needs_you" || s === "awaiting_approval");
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
  });

  it("says why a lane needs the person, for every reason the engine has", () => {
    for (const why of ["worker_failed", "needs_human_review", "review_max_retries", "conflict_max_retries", "no_pr", "merge_blocked", "guard_blocked", "guard_output", "invalid_ticket", "dependency_cycle", "person", "agent_refused", "worker_lost", "diff_policy", "checks_stuck", "check_max_retries", "maintainer_feedback"]) {
      expect(WHY[why], why).toBeTruthy();
    }
    expect(whyWords("something_new")).toBe("something_new");
    expect(whyWords(undefined)).toBe("");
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
      lanes: [lane(7, "awaiting_approval"), lane(8, "awaiting_approval"), lane(9, "awaiting_approval"), lane(2, "needs_you")],
      earlier: 0,
      limits: { failures: 3, reviews: 3, conflicts: 3 },
      pending: [command("approve", 7), command("reject", 8), command("stop"), command("approve", 2)],
      replies: [],
    };
    const can = startable(view);
    const shown = [ticket(1, "ready"), ticket(3, "rework"), ticket(4, "in_review"), ticket(7, "needs_you"), ticket(8, "needs_you"), ticket(9, "needs_you"), ticket(2, "needs_you")]
      .filter(can)
      .map((t) => t.number);
    expect(shown).toEqual([1, 3, 7, 8]);
    expect([ticket(1, "ready"), ticket(7, "needs_you")].filter(startable(undefined)).map((t) => t.number)).toEqual([1]);
  });
});

describe("lane rows", () => {
  it("lists only the counts a lane used, of its limits", () => {
    const limits = { failures: 3, reviews: 3, conflicts: 2, checks: 4 };
    expect(counts({ issue: 1, state: "reviewing", attempts: {}, since: "" }, limits)).toEqual([]);
    expect(counts({ issue: 1, state: "reviewing", attempts: { failures: 1, reviews: 2, conflicts: 2, checks: 1 }, since: "" }, limits)).toEqual([
      "執行者失敗 1／3 次",
      "重新審查 2／3 次",
      "送去解衝突 2／2 次",
      "合併前的檢查沒過 1／4 次",
    ]);
  });

  it("finds a ticket's title among the open ones, then the done ones", () => {
    const tickets = { tickets: { open: [{ number: 5, title: "open one", stage: "in_review" as const }], done: 1, done_titles: { "8": "done one" } }, stages: [], asked_at: "" };
    expect(titleOf(tickets, 5)).toBe("open one");
    expect(titleOf(tickets, 8)).toBe("done one");
    expect(titleOf(tickets, 9)).toBeUndefined();
    expect(titleOf(undefined, 5)).toBeUndefined();
  });
});
