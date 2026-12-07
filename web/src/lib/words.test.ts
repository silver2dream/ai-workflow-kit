import { describe as group, expect, it } from "vitest";
import type { TraceEvent } from "./api";
import { describe, when } from "./words";

const event = (e: Partial<TraceEvent>): TraceEvent => ({ seq: 1, ts: "2026-11-18T03:00:00Z", component: "principal", type: "x", level: "info", ...e });

group("describe", () => {
  it("names who did it and what, with the ticket and the PR told apart", () => {
    expect(describe(event({ component: "worker", type: "pr_create", issue_id: 306, pr_number: 313 }))).toEqual({
      who: "執行者",
      text: "開了 PR #313（工單 #306）",
      tone: "review",
    });
    expect(describe(event({ component: "worker", type: "pr_merge", issue_id: 302, pr_number: 311 })).text).toBe("合併了 PR #311，工單 #302 完成");
  });

  it("says a piece the person let through, and the leave taken back, as the person's", () => {
    const data = { digest: "a".repeat(64), rule: "injection-rules/1#override-en", source: "PR #30 review comments", issue: 12, at: "2026-12-07T09:00:00Z" };
    expect(describe(event({ component: "guard", type: "guardrail_allowed", issue_id: 12, data: { ...data, by: "workbench" } }))).toEqual({
      who: "你",
      text: "在工作台放行了被擋下的PR #30 上維護者的意見（叫讀的人忽略或推翻原本的指示）：同樣的內容之後只記不擋",
      tone: "caution",
    });
    expect(describe(event({ component: "guard", type: "guardrail_allowed", data: { ...data, source: "", by: "terminal", undone: true } }))).toEqual({
      who: "你",
      text: "在終端機撤回了放行：一段內容，同樣的內容之後照常檢查",
      tone: "muted",
    });
    // The verdict that says an allowed piece came again is neither stopped nor suspicious.
    expect(describe(event({ component: "guard", type: "guardrail_verdict", issue_id: 12, data: { result: "flag", rule: "allowed/1", source: "issue #12", reason: "x" } })).text).toBe(
      "工單 #12 你放行過的內容又出現了：工單 #12，照樣當成資料交給 AI，不再擋",
    );
  });

  it("says the reason the event gives", () => {
    expect(describe(event({ component: "reviewer", type: "review_decision", pr_number: 313, data: { decision: "changes requested" } })).text).toBe(
      "審查 PR #313：changes requested",
    );
  });

  it("keeps the signal's yellow for what needs the person: a warning is caution, an error stop", () => {
    expect(describe(event({ type: "hook_failed", level: "warn" })).tone).toBe("caution");
    expect(describe(event({ type: "something_new", level: "warn" })).tone).toBe("caution");
    expect(describe(event({ type: "pr_merge_fail", level: "error", pr_number: 9 })).tone).toBe("stop");
    for (const type of ["worker_retry", "comment_fail", "hook_failed", "workflow_stop"]) {
      expect(describe(event({ type })).tone, type).not.toBe("signal");
    }
  });

  it("tells each old way that is still read apart: a ticket's, a review's, the Principal's", () => {
    expect(describe(event({ type: "ticket_schema_v1", level: "warn", issue_id: 7, data: { removed: "x" } }))).toMatchObject({
      text: "工單 #7 用的是舊的工單格式（schema 1）：沒寫會動到的路徑和風險，當成可能動到任何檔案、中風險。兩個版本後不再接受",
      tone: "caution",
    });
    expect(describe(event({ type: "deprecated_path", level: "warn", issue_id: 8, data: { path: "ticket without an awk-ticket block" } })).text).toBe(
      "工單 #8 沒有 awk-ticket 區塊，照舊的寫法從內文讀",
    );
    expect(describe(event({ component: "reviewer", type: "deprecated_path", level: "warn", data: { path: "submit-review --body", removal: "v0.16", pr: 4 } })).text).toBe(
      "用了舊的做法：submit-review --body（v0.16 移除）",
    );
    expect(describe(event({ type: "deprecated_path", level: "warn", data: { path: "analyze-next", removed: "in the version after" } })).text).toBe(
      "用了舊的主控做法：analyze-next（下一版移除）",
    );
  });

  it("shows an event it has no words for as the event names itself", () => {
    expect(describe(event({ component: "audit", type: "drift_found", issue_id: 7, data: { message: "two configs" } }))).toEqual({
      who: "稽核",
      text: "drift_found #7 two configs",
      tone: "muted",
    });
  });
});

group("when", () => {
  const now = new Date(2026, 10, 18, 15, 0);

  it("says only the hour today", () => {
    expect(when(new Date(2026, 10, 18, 9, 5).toISOString(), now)).toBe("09:05");
  });

  it("adds the date on another day, and the year in another year", () => {
    expect(when(new Date(2026, 10, 17, 23, 30).toISOString(), now)).toBe("11/17 23:30");
    expect(when(new Date(2025, 0, 2, 8, 0).toISOString(), now)).toBe("2025/1/2 08:00");
  });

  it("says nothing of a time it cannot read", () => {
    expect(when("not a time", now)).toBe("");
  });
});
