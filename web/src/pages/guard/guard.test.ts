import { describe, expect, it } from "vitest";
import { verdictParams } from "@/lib/api";
import { familiesShown, ticketOf } from "./GuardPage";

describe("the guard page", () => {
  it("reads a ticket's number as it is typed, or none", () => {
    expect(ticketOf("12")).toBe(12);
    expect(ticketOf(" #12 ")).toBe(12);
    expect(ticketOf("")).toBeUndefined();
    expect(ticketOf("0")).toBeUndefined();
    expect(ticketOf("-3")).toBeUndefined();
    expect(ticketOf("1.5")).toBeUndefined();
    expect(ticketOf("12a")).toBeUndefined();
  });

  it("keeps the family picked among those shown, with none, in the server's order", () => {
    const families = [
      { key: "injection", count: 2 },
      { key: "high-risk", count: 1 },
    ];
    expect(familiesShown(families, "")).toBe(families);
    expect(familiesShown(families, "injection")).toBe(families);
    expect(familiesShown(families, "classifier")).toEqual([{ key: "injection", count: 2 }, { key: "classifier", count: 0 }, { key: "high-risk", count: 1 }]);
    expect(familiesShown(families, "other")).toEqual([...families, { key: "other", count: 0 }]);
    // A rule is no family: it is shown on its own.
    expect(familiesShown(families, "injection-rules/1#override-en")).toBe(families);
  });

  it("asks the server for what it picks", () => {
    expect(verdictParams({})).toBe("");
    expect(verdictParams({ issue: 12, rule: "injection-rules/1#override-en", blocked: true, digest: "ab", before: "2026-12-07T09:00:00Z|run|3", limit: 200 })).toBe(
      "?issue=12&rule=injection-rules%2F1%23override-en&blocked=1&digest=ab&before=2026-12-07T09%3A00%3A00Z%7Crun%7C3&limit=200",
    );
    expect(verdictParams({ issue: 0, blocked: false, rule: "" })).toBe("");
  });
});
