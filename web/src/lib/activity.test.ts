import { describe as group, expect, it } from "vitest";
import type { TraceEvent } from "./api";
import { FILTERS, shownFilters } from "./activity";
import { describe, eventKey, whoOf } from "./words";

const event = (e: Partial<TraceEvent>): TraceEvent => ({ seq: 1, ts: "2026-11-27T03:00:00Z", component: "engine", type: "x", level: "info", ...e });

group("the engine's events", () => {
  it("says a lane's move: from where to where, and why", () => {
    expect(describe(event({ type: "lane_transition", issue_id: 5, data: { issue: 5, from: "reviewing", to: "merged", cause: "merged" } }))).toEqual({
      who: "engine",
      text: "工單 #5：審查中 → 已合併（合併了）",
      tone: "go",
    });
    expect(describe(event({ type: "lane_transition", issue_id: 5, data: { from: "ready", to: "implementing", cause: "dispatched" } })).text).toBe("工單 #5：可以開始 → 寫程式中（交給執行者）");
    expect(describe(event({ type: "lane_transition", issue_id: 9, data: { from: "reviewing", to: "resolving", resolve: "rebase", cause: "conflicting" } })).text).toBe(
      "工單 #9：審查中 → PR 落後了（和整合分支衝突或落後）",
    );
    // A lane opened has no from; one with no issue number of its own says the data's.
    expect(describe(event({ type: "lane_transition", data: { issue: 3, to: "ready", cause: "imported" } })).text).toBe("工單 #3：可以開始（從工單的標籤接手）");
  });

  it("keeps the signal's yellow for a lane that needs the person, and says why", () => {
    const d = describe(event({ type: "lane_transition", level: "warn", issue_id: 7, data: { from: "reviewing", to: "needs_you", cause: "escalated", why: "guard_output" } }));
    expect(d.tone).toBe("signal");
    expect(d.text).toBe("工單 #7：審查中 → 需要你（交給你）。防護擋下了要寫到 GitHub 的內容。");
    expect(describe(event({ type: "lane_transition", data: { from: "needs_you", to: "rework", cause: "released" } })).tone).not.toBe("signal");
    // A high-risk change that waits for its owner needs the person too.
    const waits = describe(event({ type: "lane_transition", issue_id: 8, data: { from: "reviewing", to: "awaiting_approval", cause: "approval_needed" } }));
    expect(waits).toEqual({ who: "engine", text: "工單 #8：審查中 → 等你核可（要你核可）", tone: "signal" });
    expect(describe(event({ type: "lane_transition", issue_id: 8, data: { from: "awaiting_approval", to: "queued", cause: "owner_approved" } })).tone).not.toBe("signal");
  });

  it("says a lane the engine paused for its budget, and what each run of an agent used", () => {
    const paused = describe(event({ type: "lane_transition", issue_id: 42, data: { from: "reviewing", to: "paused", cause: "paused", why: "budget" } }));
    expect(paused).toEqual({ who: "engine", text: "工單 #42：審查中 → 暫停（暫停）。這張工單的 AI 用量到了它的預算", tone: "signal" });
    expect(describe(event({ type: "lane_transition", issue_id: 42, data: { from: "reviewing", to: "paused", cause: "paused" } })).tone).not.toBe("signal");
    expect(describe(event({ type: "lane_spend", issue_id: 42, data: { issue: 42, role: "implementer", backend: "codex", duration_ms: 164000, input_tokens: 742835, output_tokens: 3245, cost_known: false } })).text).toBe(
      "工單 #42 的執行者用了：3 分鐘，token 進 743k、出 3k，金額不明",
    );
    expect(describe(event({ type: "lane_spend", data: { issue: 42, role: "reviewer", duration_ms: 20000, cost_usd: 0.183, cost_known: true } })).text).toBe("工單 #42 的審查用了：不到 1 分鐘，$0.18");
  });

  it("says a run's start and end, a command and what became of it", () => {
    expect(describe(event({ type: "engine_run", data: { event: "started" } })).text).toBe("engine 開始派工");
    expect(describe(event({ type: "engine_run", data: { event: "ended", reason: "all_tasks_complete" } })).text).toBe("engine 停了：工單都做完了");
    expect(describe(event({ type: "engine_run", data: { event: "ended", reason: "error_exit", error: "the journal" } }))).toMatchObject({ text: "engine 停了：error_exit（the journal）", tone: "caution" });
    expect(describe(event({ type: "engine_command", data: { command: { kind: "stop_now", by: "the workbench" }, reply: { result: "applied" } } })).text).toBe("收到「立刻停」（工作台），收下了");
    // One the person confirmed of a draft made of their plain words says so.
    expect(describe(event({ type: "engine_command", data: { command: { kind: "pause", by: "the workbench (your words)" }, reply: { result: "applied" } } })).text).toBe(
      "收到「暫停」（工作台，照你說的話），收下了",
    );
    expect(describe(event({ type: "engine_command", level: "warn", data: { command: { kind: "pause", by: "awkit lane" }, reply: { result: "rejected", reason: "#5 is paused already" } } }))).toMatchObject({
      text: "收到「暫停」（終端機），沒收下：#5 is paused already",
      tone: "caution",
    });
  });

  it("says the triage of a step's error, and what the engine did of it", () => {
    const triage = (data: Record<string, unknown>, level = "info") => describe(event({ type: "engine_triage", level, issue_id: 12, data: { issue: 12, step: "review", error: "git fetch: no host", ...data } }));
    expect(triage({ action: "retry", reason: "網路一時連不上。", did: "retry", triaged: 1 })).toMatchObject({ text: "工單 #12 的「審查」這一步出錯，分診：再做一次（網路一時連不上。）", tone: "muted" });
    expect(triage({ action: "rework", reason: "改動太大。", note: "Split it.", did: "rework", triaged: 2 }).text).toBe("工單 #12 的「審查」這一步出錯，分診：補說明後退回執行者（改動太大。）");
    expect(triage({ action: "needs_you", reason: "登入過期了。", did: "needs_you", triaged: 0 }, "warn")).toMatchObject({ text: "工單 #12 的「審查」這一步出錯，分診：交給你（登入過期了。）", tone: "signal" });
    expect(triage({ action: "skip", reason: "這張做不了。", did: "skip", triaged: 0 }, "warn")).toMatchObject({ text: "工單 #12 的「審查」這一步出錯，分診：建議先不做這張，等你決定（這張做不了。）", tone: "signal" });
    // What kept it from being followed, in place of what it chose.
    expect(triage({ untaken: "it was triaged 3 time(s) already", said: "這張工單已經分診 3 次，到上限了（`engine.triage.max`）", did: "needs_you", triaged: 3 }, "warn")).toMatchObject({
      text: "工單 #12 的「審查」這一步出錯，沒有照分診做：這張工單已經分診 3 次，到上限了（engine.triage.max），交給你",
      tone: "signal",
    });
    expect(triage({ action: "retry", reason: "再試一次。", untaken: "the step was stopped", said: "這一步在等著重做的時候被停下了", did: "stopped", triaged: 0 })).toMatchObject({
      text: "工單 #12 的「審查」這一步出錯，沒有照分診做：這一步在等著重做的時候被停下了",
      tone: "muted",
    });
    // A step and an outcome a later engine names are shown as it names them.
    expect(describe(event({ type: "engine_triage", data: { issue: 7, step: "deploy", did: "wait", reason: "" } })).text).toBe("工單 #7 的「deploy」這一步出錯，分診：wait");
    // The triage's own run is said as the role it is.
    expect(describe(event({ type: "lane_spend", data: { issue: 12, role: "triage", duration_ms: 4000, cost_usd: 0.002, cost_known: true } })).text).toBe("工單 #12 的分診用了：不到 1 分鐘，不到 $0.01");
  });

  it("says how a decision compared with the Principal's", () => {
    expect(describe(event({ type: "engine_shadow", data: { engine: null, analyzer: null, same: true } }))).toMatchObject({ text: "和主控的判斷一樣", tone: "muted" });
    expect(describe(event({ type: "engine_shadow", data: { same: false, known: "order" } })).text).toBe("和主控的判斷不同，原因已知：兩張工單的狀態一樣，兩邊先挑了不同的一張");
    // A difference is a warning, at whatever level it was written.
    const differs = describe(event({
      type: "engine_shadow",
      level: "info",
      data: { same: false, engine: { next_action: "review_pr", issue_number: 5, pr_number: 12, exit_reason: "", merge_issue: "" }, analyzer: null },
    }));
    expect(differs).toEqual({ who: "engine", text: "和主控的判斷不同：engine 要審查工單 #5 的 PR #12，主控要手上沒有票，接著挑下一張", tone: "caution" });
    expect(describe(event({ type: "engine_shadow", data: { error: "gh failed" } })).tone).toBe("caution");
  });

  it("says an agent's run by its role: with what, how long, how much; or why it did not finish", () => {
    const ok = describe(event({ component: "agent", type: "agent_run", issue_id: 5, data: { role: "reviewer", backend: "claude-code", model: "sonnet", status: "ok", usage: { duration_ms: 185000, cost_usd: 0.183 } } }));
    expect(ok).toEqual({ who: "審查", text: "工單 #5 跑完了（claude-code sonnet，3 分鐘，$0.18）", tone: "muted" });
    expect(describe(event({ component: "agent", type: "agent_run", level: "warn", data: { role: "resolver", status: "timeout", error: "20 minutes" } }))).toEqual({
      who: "解衝突",
      text: "沒跑完（timeout）：20 minutes",
      tone: "caution",
    });
    expect(whoOf(event({ component: "agent", type: "agent_run", data: { role: "planner" } }))).toBe("agent");
    // The tester, which writes tests of a change before its review.
    expect(whoOf(event({ component: "agent", type: "agent_run", data: { role: "tester" } }))).toBe("測試者");
  });

  it("says a run's own start and end as the run's, not the Principal's", () => {
    for (const type of ["session_start", "session_end", "workflow_stop"]) {
      expect(whoOf(event({ component: "principal", type })), type).toBe("這一輪");
    }
    expect(whoOf(event({ component: "principal", type: "loop_start" }))).toBe("主控");
    expect(describe(event({ component: "principal", type: "deprecated_path", level: "warn", data: { path: "analyze-next" } })).text).toBe("用了舊的主控做法：analyze-next（下一版移除）");
  });

  it("tells apart events of different files that count alike", () => {
    expect(eventKey(event({ component: "engine", seq: 3 }))).not.toBe(eventKey(event({ component: "principal", seq: 3 })));
  });
});

group("who dispatched", () => {
  it("says the worker's functions' events, under the Principal's name, as the engine's in a run it dispatched", () => {
    const dispatch = event({ component: "principal", type: "dispatch_start", issue_id: 5 });
    expect(describe(dispatch, "engine")).toMatchObject({ who: "engine", text: "把工單 #5 交給執行者" });
    expect(whoOf(dispatch, "principal")).toBe("主控");
    expect(whoOf(dispatch)).toBe("主控");
    expect(whoOf(event({ component: "principal", type: "session_start" }), "engine")).toBe("這一輪");
  });
});

group("the activity's filters", () => {
  const run = [
    event({ component: "principal", type: "session_start" }),
    event({ component: "principal", type: "dispatch_start" }),
    event({ component: "engine", type: "lane_transition" }),
    event({ component: "agent", type: "agent_run", data: { role: "resolver" } }),
    event({ component: "agent", type: "agent_run", data: { role: "tester" } }),
    event({ component: "agent", type: "agent_run", data: { role: "implementer" } }),
    event({ component: "reviewer", type: "review_start" }),
    event({ component: "guard", type: "guardrail_verdict", level: "error" }),
    event({ component: "agent", type: "agent_run", data: { role: "judge" } }),
    event({ component: "guard", type: "guardrail_classified" }),
  ];
  const keep = (key: string, e: TraceEvent, by?: "engine" | "principal") => FILTERS.find((f) => f.key === key)!.keep(e, by);

  it("shows the Principal's only in a run it dispatched", () => {
    expect(shownFilters(run, "engine").map((f) => f.key)).toEqual(["all", "engine", "worker", "reviewer", "guard", "attention"]);
    expect(shownFilters(run, "principal").map((f) => f.key)).toContain("principal");
    expect(shownFilters([event({ component: "principal", type: "session_start" })], "principal").map((f) => f.key)).not.toContain("principal");
  });

  it("puts each event under who did it", () => {
    expect(run.filter((e) => keep("engine", e, "engine")).map((e) => e.type)).toEqual(["dispatch_start", "lane_transition"]);
    expect(run.filter((e) => keep("engine", e, "principal")).map((e) => e.type)).toEqual(["lane_transition"]);
    expect(run.filter((e) => keep("principal", e, "principal")).map((e) => e.type)).toEqual(["dispatch_start"]);
    expect(run.filter((e) => keep("principal", e, "engine"))).toEqual([]);
    // The resolver's run, the tester's (it writes its tests for the review), and the review itself.
    expect(run.filter((e) => keep("reviewer", e)).map((e) => e.data?.role ?? e.type)).toEqual(["resolver", "tester", "review_start"]);
    expect(run.filter((e) => keep("worker", e)).map((e) => e.data?.role)).toEqual(["implementer"]);
    // The guard's own, and the runs of the judge that reads for it: no other role's.
    expect(run.filter((e) => keep("guard", e)).map((e) => e.data?.role ?? e.type)).toEqual(["guardrail_verdict", "judge", "guardrail_classified"]);
    expect(whoOf(event({ component: "agent", type: "agent_run", data: { role: "judge" } }))).toBe("判讀者");
    expect(run.filter((e) => keep("attention", e)).map((e) => e.type)).toEqual(["guardrail_verdict"]);
  });
});
