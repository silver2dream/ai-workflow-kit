import { describe, expect, it } from "vitest";
import { AGENT_ROLES, GAP_MS, timelineLanes, timeScale, type CallRecord } from "./calls";

const at = (minutes: number) => Date.parse("2026-12-14T07:45:00Z") + minutes * 60_000;

const call = (id: string, role: string, step: string, from: number, minutes: number): CallRecord => ({
  kind: "call",
  id,
  at: new Date(at(from)).toISOString(),
  ms: minutes * 60_000,
  by: { command: "plan", pid: 1 },
  for: { source: "council", plan: "p", step, ...(role ? { role } : {}) },
  provider: "claude",
  mode: "question",
  status: "ok",
});

describe("the lanes of a timeline", () => {
  const name = (id?: string) => (id ? (AGENT_ROLES[id] ?? id.replace(/^./, (c) => c.toUpperCase())) : "（沒有角色）");

  it("gives each who spoke a lane: a role, the moderator, the reader", () => {
    const lanes = timelineLanes(
      [
        call("a", "moderator", "moderator sets the agenda", 0, 1),
        call("b", "architect", "topic net documents architect", 2, 5),
        call("c", "reader", "topic net rules check architect", 8, 1),
        call("d", "architect", "topic net documents revised architect", 10, 2),
      ],
      name,
    );
    expect(lanes.map((l) => [l.key, l.name, l.calls.length])).toEqual([
      ["moderator", "主持人", 1],
      ["architect", "Architect", 2],
      ["reader", "不選邊的讀者", 1],
    ]);
  });

  it("gives a record that does not say who spoke a lane of what was done, asked again or not", () => {
    const words = "owner W3, W4, W5, W6, W7 review";
    const lanes = timelineLanes(
      [
        call("a", "", words, 0, 6),
        call("b", "", `${words} (again)`, 7, 6),
        call("c", "", "sources read after the owner W1, W2", 20, 3),
      ],
      name,
    );
    expect(lanes.map((l) => [l.name, l.calls.length])).toEqual([
      ["照你的話重審決策（W3–W7）（紀錄沒記是誰）", 2],
      ["核對出處（紀錄沒記是誰）", 1],
    ]);
    expect(lanes.some((l) => l.name.includes("沒有角色"))).toBe(false);
  });
});

describe("the scale of a timeline", () => {
  it("draws every minute alike when nothing stops for long", () => {
    const s = timeScale([
      { from: at(0), to: at(10) },
      { from: at(15), to: at(20) },
    ]);
    expect(s.gaps).toEqual([]);
    expect(s.x(at(0))).toBe(0);
    expect(s.x(at(10))).toBe(50);
    expect(s.x(at(20))).toBe(100);
  });

  it("shrinks a long stretch when nothing ran, so the calls on its two sides keep their width", () => {
    // Eight hours with a pause of seven and a half: 15 minutes, then 15.
    const s = timeScale([
      { from: at(0), to: at(10) },
      { from: at(5), to: at(15) },
      { from: at(465), to: at(480) },
    ]);
    expect(s.start).toBe(at(0));
    expect(s.end).toBe(at(480));
    expect(s.gaps).toHaveLength(1);
    const [gap] = s.gaps;
    expect([gap.from, gap.to]).toEqual([at(15), at(465)]);
    expect(gap.width).toBe(3);
    // The two sides share the rest of the width, by their time.
    expect(s.x(at(15))).toBeCloseTo(48.5);
    expect(s.x(at(465))).toBeCloseTo(51.5);
    expect(s.x(at(480))).toBeCloseTo(100);
    expect(gap.x).toBeCloseTo(48.5);
    // A moment in the stretch is inside its width.
    expect(s.x(at(240))).toBeGreaterThan(48.5);
    expect(s.x(at(240))).toBeLessThan(51.5);
  });

  it("keeps a pause shorter than the gap as it was", () => {
    const s = timeScale([
      { from: at(0), to: at(10) },
      { from: at(10) + GAP_MS - 1000, to: at(30) },
    ]);
    expect(s.gaps).toEqual([]);
  });

  it("gives many stretches a third of the width at most", () => {
    const spans = Array.from({ length: 20 }, (_, i) => ({ from: at(i * 60), to: at(i * 60 + 5) }));
    const s = timeScale(spans);
    expect(s.gaps).toHaveLength(19);
    expect(s.gaps.reduce((sum, g) => sum + g.width, 0)).toBeLessThanOrEqual(33 + 1e-9);
    expect(s.x(s.end)).toBeCloseTo(100);
  });

  it("draws nothing of nothing, and one moment at the start", () => {
    expect(timeScale([]).gaps).toEqual([]);
    const one = timeScale([{ from: at(0), to: at(0) }]);
    expect(one.x(at(0))).toBe(0);
  });
});
