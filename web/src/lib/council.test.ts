import { describe, expect, it } from "vitest";
import { documentState } from "@/lib/council";

describe("documentState", () => {
  it("says what became of a document", () => {
    expect(documentState({ path: "a.md", owner: "o", refused: "o does not own this document" })).toBe("沒寫：o does not own this document");
    expect(documentState({ path: "a.md", owner: "o", unchanged: true })).toBe("沒有改");
    expect(documentState({ path: "a.md", owner: "o", unchanged: true, not_made: ["a change could not be made"] })).toBe("沒有改");
    expect(documentState({ path: "a.md", owner: "o", changes: 3, edits: [] })).toBe("改了 3 處");
    expect(documentState({ path: "a.md", owner: "o" })).toBe("寫好了");
  });
});
