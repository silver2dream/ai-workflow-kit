import { describe, expect, it } from "vitest";
import {
  bytesWords,
  fileOutWords,
  findingWords,
  kindWords,
  phaseParts,
  share,
  thinkingShare,
  wasteOf,
  type CallFinding,
  type CallRecord,
} from "./calls";

const call = (over: Partial<CallRecord>): CallRecord => ({
  kind: "call",
  id: "c",
  at: "2026-12-14T09:00:00Z",
  by: { command: "plan", pid: 1 },
  for: { source: "council" },
  provider: "claude",
  mode: "question",
  status: "ok",
  ...over,
});

describe("where a call's time went", () => {
  it("names the kinds of steps, an engine's roles and the parts of awkit", () => {
    expect(kindWords("reread")).toBe("照你的話重讀文件");
    expect(kindWords("work list review")).toBe("看工單");
    expect(kindWords("implementer")).toBe("執行者");
    expect(kindWords("lessons")).toBe("濃縮教訓");
    expect(kindWords("architect", (r) => (r === "architect" ? "Architect" : r))).toBe("Architect");
  });
  it("says the thinking a call said, and nothing when it said nothing", () => {
    expect(thinkingShare({ input: 1, cached: 0, output: 157_000, thinking: 140_000, usd: 5, usd_known: true })).toBe(89);
    expect(thinkingShare({ input: 1, cached: 0, output: 0, thinking: 0, usd: 0, usd_known: true })).toBeNull();
    expect(thinkingShare({ input: 1, cached: 0, output: 100, usd: 0, usd_known: true })).toBeNull();
    expect(thinkingShare(undefined)).toBeNull();
    expect(share(1, 3)).toBe(33);
    expect(share(1, 0)).toBeNull();
  });
  it("splits a call's time into what is known and the rest", () => {
    expect(phaseParts(1_290_000, { thinking_ms: 1_000_000, writing_ms: 250_000, tools_ms: 0 })).toEqual([
      { key: "thinking", label: "思考", ms: 1_000_000 },
      { key: "writing", label: "寫", ms: 250_000 },
      { key: "tools", label: "等工具", ms: 0 },
      { key: "other", label: "其他", ms: 40_000 },
    ]);
    // Only the tools known (codex): the rest is the rest.
    expect(phaseParts(10_000, { tools_ms: 4_000 })).toEqual([
      { key: "tools", label: "等工具", ms: 4_000 },
      { key: "other", label: "其他", ms: 6_000 },
    ]);
    expect(phaseParts(10_000, undefined)).toBeNull();
    expect(phaseParts(10_000, {})).toBeNull();
  });
  it("says why a call was of no use", () => {
    expect(wasteOf(call({ outcome: { used: false, why: "too long" } }))).toBe("unused");
    expect(wasteOf(call({ outcome: { used: true } }))).toBeNull();
    expect(wasteOf(call({ status: "stopped" }))).toBe("stopped");
    expect(wasteOf(call({ status: "lost" }))).toBe("lost");
    expect(wasteOf(call({ status: "running" }))).toBeNull();
    expect(wasteOf(call({}))).toBeNull();
  });
  it("says what an answer did to a file", () => {
    expect(fileOutWords({ path: "a.md", did: "changed", changes: 3, not_made: 1 })).toBe("改了 3 處，1 處沒改成");
    expect(fileOutWords({ path: "a.md", did: "written" })).toBe("整份寫");
    expect(fileOutWords({ path: "a.md", did: "missing" })).toBe("沒回答");
    expect(bytesWords(41_711)).toBe("42 KB");
    expect(bytesWords(1_500)).toBe("1.5 KB");
    expect(bytesWords(900)).toBe("900 bytes");
  });
  it("says what could be done better", () => {
    const f = (over: Partial<CallFinding>): CallFinding => ({ kind: "wasted", key: "unused", calls: ["a"], ms: 1_290_000, usd: 5.42, unknown_usd: 0, ...over });
    expect(findingWords(f({}))).toMatchObject({ title: "答案不能用：1 次白做", numbers: "1 次、21 分 30 秒、$5.42" });
    expect(findingWords(f({ kind: "thinking", key: "reread", calls: ["a", "b"], thinking: 270_000, output: 307_000 }), kindWords).title).toBe(
      "照你的話重讀文件：寫出的 token 有 88% 是思考",
    );
    expect(findingWords(f({ kind: "thinking", key: "reread", thinking: 1, output: 2 }), kindWords).advice).toContain("effort");
    expect(findingWords(f({ kind: "long", key: "reread", calls: ["a", "b"] }), kindWords).title).toBe("照你的話重讀文件：2 次超過 15 分鐘");
    expect(findingWords(f({ kind: "inputs", key: "docs/work-list.md", calls: ["a", "b", "c"], bytes: 320_000 })).title).toBe("docs/work-list.md 被帶進 3 次題目");
    expect(findingWords(f({ kind: "inputs", key: "docs/work-list.md", calls: ["a", "b", "c"], bytes: 320_000 })).numbers).toContain("共 320 KB");
    expect(findingWords(f({ kind: "again", key: "speech" }), kindWords).title).toBe("發言：重問或補問 1 次");
    expect(findingWords(f({ key: "stopped", usd: 0, unknown_usd: 1 })).numbers).toBe("1 次、21 分 30 秒、金額不明");
    expect(findingWords(f({ key: "lost", ms: 0, usd: 0, unknown_usd: 1 })).numbers).toBe("1 次，時間與金額不明（它的程序不在了）");
  });
});
