import { describe, expect, it } from "vitest";
import type { EngineView, Lane } from "@/lib/api";
import { laneUsageWords } from "./usage";

const lane = (spent?: Lane["spent"]): Lane => ({ issue: 42, state: "reviewing", attempts: {}, since: "", spent });
const view = (budget?: EngineView["budget"]): EngineView => ({ going: false, lanes: [], earlier: 0, limits: { failures: 3, reviews: 3, conflicts: 3 }, pending: [], replies: [], budget });

describe("a ticket's row", () => {
  it("says what its agents used, against each ticket's budget when there is one; nothing when none ran", () => {
    const spent = { runs: 2, duration_ms: 179_039, input_tokens: 770_911, output_tokens: 4_638, cost_usd: 0.26, unknown: 1 };
    expect(laneUsageWords(lane(spent), view({ run_usd: 0, run_minutes: 0, lane_usd: 0, lane_minutes: 1 }))).toBe(
      "AI 用了 $0.26，3 分鐘，token 進 771k、出 5k；另有 1 次的金額不明（每張工單的預算：1 分鐘）",
    );
    expect(laneUsageWords(lane(spent), view())).toBe("AI 用了 $0.26，3 分鐘，token 進 771k、出 5k；另有 1 次的金額不明");
    expect(laneUsageWords(lane(), view())).toBe("");
    expect(laneUsageWords(lane({ runs: 0, duration_ms: 0, cost_usd: 0 }), view())).toBe("");
  });
});
