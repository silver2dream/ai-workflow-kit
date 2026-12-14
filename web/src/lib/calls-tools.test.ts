import { describe, expect, it } from "vitest";
import {
  findingWords,
  isToolBy,
  tookWords,
  toolElapsed,
  toolsWords,
  toolTarget,
  type CallFinding,
  type CallTool,
} from "./calls";

const tool = (over: Partial<CallTool>): CallTool => ({
  call: "c",
  seq: 1,
  at: "2026-12-14T09:00:00Z",
  tool: "Bash",
  status: "ok",
  ...over,
});

describe("the tools a call used", () => {
  it("says what a tool was used on: its command, its pattern and where, its path, address or query, or its input", () => {
    expect(toolTarget({ input: { command: "go test ./..." } })).toBe("go test ./...");
    expect(toolTarget({ input: { pattern: "TODO", path: "internal" } })).toBe("TODO（internal）");
    expect(toolTarget({ input: { pattern: "*.go" } })).toBe("*.go");
    expect(toolTarget({ input: { path: "go.mod" } })).toBe("go.mod");
    expect(toolTarget({ input: { url: "https://go.dev/doc" } })).toBe("https://go.dev/doc");
    expect(toolTarget({ input: { query: "go 1.27" } })).toBe("go 1.27");
    expect(toolTarget({ input: { input: '{"todos":[]}' } })).toBe('{"todos":[]}');
    expect(toolTarget({})).toBe("");
  });

  it("says how long a use took, or has taken while it runs, and nothing when that is not known", () => {
    const now = Date.parse("2026-12-14T09:02:30Z");
    expect(toolElapsed(tool({ status: "running" }), now)).toBe(150_000);
    expect(toolElapsed(tool({ ended: "2026-12-14T09:05:00Z", ms: 300_000 }), now)).toBe(300_000);
    // A use that took no time says no ms: it took nothing, not an unknown time.
    expect(toolElapsed(tool({ status: "denied", ended: "2026-12-14T09:00:00Z" }), now)).toBe(0);
    expect(toolElapsed(tool({ status: "lost" }), now)).toBeNull();
  });

  it("says a use's time in milliseconds under a second", () => {
    expect(tookWords(20)).toBe("20 毫秒");
    expect(tookWords(999.6)).toBe("1 秒");
    expect(tookWords(1500)).toBe("2 秒");
    expect(tookWords(300_000)).toBe("5 分");
  });

  it("says a call's tools in a line", () => {
    expect(
      toolsWords([
        tool({ ms: 300_000 }),
        tool({ seq: 2, status: "error", ms: 10_000 }),
        tool({ seq: 3, status: "denied" }),
        tool({ seq: 4, status: "running" }),
      ]),
    ).toBe("4 次，失敗 1 次，被擋下 1 次，共 5 分 10 秒");
    expect(toolsWords([tool({ status: "denied" })])).toBe("1 次，被擋下 1 次");
  });

  it("knows which groups are of the tools", () => {
    expect(["tool", "command", "path"].every(isToolBy)).toBe(true);
    expect(isToolBy("role")).toBe(false);
    expect(isToolBy("kind")).toBe(false);
  });
});

describe("what the tools show could be done better", () => {
  const finding = (over: Partial<CallFinding>): CallFinding => ({
    kind: "slow tool",
    key: "go test",
    calls: ["a"],
    ms: 0,
    usd: 0,
    unknown_usd: 0,
    ...over,
  });

  it("says a command that takes long, how long, and what could be done", () => {
    const w = findingWords(finding({ uses: 2, ms: 540_000, longest: 300_000, calls: ["a", "b"] }));
    expect(w.title).toBe("go test 跑得久：2 次超過 2 分鐘");
    expect(w.numbers).toBe("共 9 分，最久一次 5 分，在 2 次呼叫裡");
    expect(w.advice).toContain("只跑跟改動有關的");
    // A finding of tools says no cost: its uses cost nothing of their own.
    expect(w.numbers).not.toContain("$");
  });

  it("says a command that fails again and again", () => {
    const w = findingWords(finding({ kind: "failing tool", key: "npm run", uses: 4, ms: 31_000, why: ["sh: vite: not found"] }));
    expect(w.title).toBe("npm run 一直失敗：4 次");
    expect(w.numbers).toBe("失敗 4 次，共 31 秒");
  });

  it("says what an agent was refused", () => {
    const w = findingWords(finding({ kind: "denied tool", key: "git push", uses: 1 }));
    expect(w.title).toBe("git push 被擋下 1 次");
    expect(w.numbers).toBe("1 次");
  });

  it("says a file read again and again, in one call or in many", () => {
    expect(findingWords(finding({ kind: "reread file", key: "internal/engine/lane.go", uses: 6 })).title).toBe(
      "internal/engine/lane.go 在同一次呼叫裡讀了 6 次",
    );
    const many = findingWords(finding({ kind: "reread file", key: "go.mod", uses: 11, calls: ["a", "b"] }));
    expect(many.title).toBe("go.mod 在 2 次呼叫裡都一讀再讀");
    expect(many.numbers).toBe("共讀了 11 次（每次呼叫至少 5 次）");
  });
});
