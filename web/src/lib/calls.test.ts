import { describe, expect, it } from "vitest";
import {
  callParams,
  durationWords,
  elapsed,
  forWords,
  groupCost,
  groupTokens,
  stepWords,
  tokens,
  usdWords,
  type CallRecord,
} from "./calls";
import { callsQueryOf, callsRest, sinceOf } from "@/pages/calls/CallsPage";

describe("the words of a call", () => {
  it("says how long", () => {
    expect(durationWords(45_000)).toBe("45 秒");
    expect(durationWords(751_000)).toBe("12 分 31 秒");
    expect(durationWords(120_000)).toBe("2 分");
    expect(durationWords(3_780_000)).toBe("1 小時 3 分");
  });
  it("says tokens shortly", () => {
    expect(tokens(649)).toBe("649");
    expect(tokens(1_600)).toBe("1.6k");
    expect(tokens(98_000)).toBe("98k");
    expect(tokens(1_234_567)).toBe("1.2M");
  });
  it("says the cost, and when it is not known", () => {
    expect(usdWords(1.2732)).toBe("$1.27");
    expect(usdWords(0.004)).toBe("不到 $0.01");
    expect(usdWords(0.5, false)).toBe("金額不明");
    expect(groupCost({ usd: 2.16, unknown_usd: 0, calls: 2 })).toBe("$2.16");
    expect(groupCost({ usd: 2.16, unknown_usd: 1, calls: 3 })).toBe(
      "$2.16，另有 1 次金額不明",
    );
    expect(groupCost({ usd: 0, unknown_usd: 3, calls: 3 })).toBe("金額不明");
    // A call that has not ended, or was lost, has said nothing yet.
    expect(groupCost({ usd: 0, unknown_usd: 0, calls: 1, unfinished: 1 })).toBe(
      "金額不明",
    );
    expect(
      groupCost({ usd: 1.27, unknown_usd: 2, calls: 5, unfinished: 1 }),
    ).toBe("$1.27，另有 3 次金額不明");
    expect(
      groupTokens({
        input: 0,
        cached: 0,
        output: 0,
        calls: 1,
        unknown_usd: 0,
        unfinished: 1,
      }),
    ).toBe("token 不明");
    expect(
      groupTokens({
        input: 70000,
        cached: 600,
        output: 98000,
        calls: 1,
        unknown_usd: 0,
        unfinished: 0,
      }),
    ).toBe("token 71k 進 · 98k 出");
  });
  it("says what a call was for", () => {
    expect(forWords({ source: "council", plan: "20261208-three-js" })).toBe(
      "議會 · 20261208-three-js",
    );
    expect(forWords({ source: "engine", issue: 12 })).toBe("執行 · #12");
  });
  it("counts a running call's time from its start", () => {
    const call = {
      at: "2026-12-14T08:00:00Z",
      status: "running",
      ms: 0,
    } as CallRecord;
    expect(elapsed(call, Date.parse("2026-12-14T08:02:00Z"))).toBe(120_000);
    expect(elapsed({ ...call, status: "ok", ms: 5000 }, Date.now())).toBe(5000);
  });
});

describe("what the page asks for", () => {
  it("puts the filters in the address it asks", () => {
    expect(
      callParams({ plan: "p1", role: "", issue: 0 }, { limit: "200" }),
    ).toBe("?plan=p1&limit=200");
    expect(callParams({})).toBe("");
  });
  it("narrows by the page's address", () => {
    expect(callsQueryOf(["plan", "20261208-three-js"])).toEqual({
      plan: "20261208-three-js",
    });
    expect(callsQueryOf(["issue", "12"])).toEqual({ issue: 12 });
    expect(callsQueryOf(["issue", "x"])).toEqual({});
    expect(callsRest({ plan: "p1" })).toEqual(["plan", "p1"]);
    expect(callsRest({ issue: 7 })).toEqual(["issue", "7"]);
    // Narrowed to the calls a finding rests on.
    expect(callsRest({ plan: "p1", ids: ["a", "b"] })).toEqual(["plan", "p1", "ids", "a,b"]);
    expect(callsQueryOf(["plan", "p1", "ids", "a,b"])).toEqual({ plan: "p1", ids: "a,b" });
    expect(callsQueryOf(["ids", "a"])).toEqual({ ids: "a" });
  });
  it("starts today at midnight here", () => {
    const now = new Date(2026, 11, 14, 15, 30);
    expect(new Date(sinceOf("today", now)!).getHours()).toBe(0);
    expect(sinceOf("2h")).toBe("2h");
    expect(sinceOf("")).toBeUndefined();
  });
});

describe("stepWords", () => {
  const name = (r: string) =>
    ({
      "product-owner": "產品負責人",
      architect: "架構師",
      skeptic: "找漏洞的人",
    })[r] ?? r;
  const topic = (t: string) =>
    ({ "scope-and-audience": "產品範圍與目標玩家" })[t] ?? t;
  it("says a meeting's steps in the owner's words", () => {
    const words = Array.from({ length: 17 }, (_, i) => `W${i + 3}`).join(", ");
    expect(stepWords(`owner ${words} review`, name)).toBe(
      "照你的話重審決策（W3–W19）",
    );
    expect(stepWords(`owner ${words} documents architect`, name)).toBe(
      "架構師照你的話重讀文件（W3–W19）",
    );
    expect(stepWords("owner W1, W2 review (again)", name)).toBe(
      "照你的話重審決策（W1、W2）（答案不能用，重問）",
    );
    expect(stepWords(`owner ${words} documents architect (the rest)`, name)).toBe(
      "架構師照你的話重讀文件（W3–W19）（補問沒做成的部分）",
    );
    expect(stepWords("owner W1 documents architect (the rest) (again)", name)).toBe(
      "架構師照你的話重讀文件（W1）（補問沒做成的部分）（答案不能用，重問）",
    );
    expect(
      stepWords(
        "topic scope-and-audience documents product-owner",
        name,
        topic,
      ),
    ).toBe("產品範圍與目標玩家 · 產品負責人寫文件");
    expect(
      stepWords("topic scope-and-audience skeptic speaks", name, topic),
    ).toBe("產品範圍與目標玩家 · 找漏洞的人發言");
    expect(stepWords("topic build dispute 1 round 2", name)).toBe(
      "build · 對辯第 1 點第 2 回合",
    );
    expect(stepWords("topic build rules check skeptic", name)).toBe(
      "build · 找漏洞的人對照規則",
    );
    expect(stepWords("work list architect", name)).toBe("架構師排工單");
    expect(stepWords("work list review skeptic", name)).toBe(
      "找漏洞的人看工單",
    );
    expect(stepWords("work list after the owner W3, W4 architect", name)).toBe(
      "架構師照你的話重排工單（W3、W4）",
    );
    expect(stepWords("moderator sets the agenda")).toBe("主持人排議程");
    expect(stepWords("sources read")).toBe("核對出處");
  });
  it("sets a role named in Latin letters apart from the Chinese", () => {
    expect(
      stepWords("owner W3, W4, W5 documents architect", (r) =>
        r === "architect" ? "Architect" : r,
      ),
    ).toBe("Architect 照你的話重讀文件（W3–W5）");
    expect(stepWords("topic t1 tech-lead speaks", () => "Tech Lead")).toBe(
      "t1 · Tech Lead 發言",
    );
  });
  it("says a step it does not know as it is", () => {
    expect(stepWords("implement")).toBe("implement");
  });
});
