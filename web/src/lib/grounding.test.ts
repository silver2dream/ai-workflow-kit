import { describe, expect, it } from "vitest";
import type { Grounded, Grounding, Source } from "@/lib/council";
import { groundedNote, groundedOf, marked, sourceLabel, sourceSays, sourceTrouble, stateLabel, tally, unreadNote } from "@/lib/grounding";

const source = (name: string, kind: Source["kind"], rest: Partial<Source> = {}): Source => ({ name, kind, there: true, ...rest });
const item = (state: Grounded["state"], sources: Source[] = [], rest: Partial<Grounded> = {}): Grounded => ({ item: "t1", title: "a ticket", sources, state, ...rest });

describe("sourceLabel", () => {
  it("says what a source is, not its short name", () => {
    expect(sourceLabel(source("B3", "brief"))).toBe("需求第 3 行");
    expect(sourceLabel(source("B12", "brief"))).toBe("需求第 12 行");
    expect(sourceLabel(source("Q2", "answer"))).toBe("你答的第 2 題");
    expect(sourceLabel(source("W1", "word"))).toBe("你說的話 W1");
    expect(sourceLabel(source("D7", "decision"))).toBe("決策 D7");
    expect(sourceLabel(source("A3", "assumption"))).toBe("假設 A3");
    expect(sourceLabel(source("docs/tech/architecture.md", "document"))).toBe("docs/tech/architecture.md");
    expect(sourceLabel(source("the owner said so", "unknown", { there: false }))).toBe("the owner said so");
  });
});

describe("sourceTrouble", () => {
  it("is empty for a source that is there and stands", () => {
    for (const kind of ["brief", "answer", "word", "decision", "assumption", "document"] as const) {
      expect(sourceTrouble(source("X1", kind))).toBe("");
    }
    // An assumption that waits for an answer is there: that it waits is said of the item.
    expect(sourceTrouble(source("A1", "assumption", { open: true }))).toBe("");
  });

  it("says why a source that is not there carries nothing, by what it would be", () => {
    const gone = (kind: Source["kind"]) => sourceTrouble(source("X9", kind, { there: false }));
    expect(gone("brief")).toBe("需求沒有這一行");
    expect(gone("answer")).toBe("這一題你沒有回答");
    expect(gone("word")).toBe("找不到這句話");
    expect(gone("decision")).toBe("沒有這條決策");
    expect(gone("assumption")).toBe("沒有這個假設");
    expect(gone("document")).toBe("找不到這份文件");
    expect(gone("unknown")).toBe("看不出指的是什麼");
  });

  it("says what became of a decision that no longer stands", () => {
    expect(sourceTrouble(source("D4", "decision", { replaced_by: "D6" }))).toBe("已經被 D6 取代");
    expect(sourceTrouble(source("D5", "decision", { withdrawn: "Nobody asked for it." }))).toBe("已經撤回");
  });
});

describe("sourceSays", () => {
  it("is what the source says", () => {
    expect(sourceSays(source("B1", "brief", { says: "Add a health endpoint." }))).toBe("Add a health endpoint.");
    expect(sourceSays(source("D3", "decision", { says: "scope" }))).toBe("scope");
    expect(sourceSays(source("B1", "brief"))).toBe("");
  });

  it("says that a document was only checked to be there", () => {
    expect(sourceSays(source("docs/x.md", "document"))).toBe("專案裡的文件");
  });

  it("says that an assumption still waits, and not of one that was answered", () => {
    expect(sourceSays(source("A1", "assumption", { open: true, says: "Nobody does." }))).toBe("Nobody does.（你還沒確認）");
    expect(sourceSays(source("A2", "assumption", { says: "It is public." }))).toBe("It is public.");
  });

  it("says the trouble first, with what the source said when it said something", () => {
    expect(sourceSays(source("D99", "decision", { there: false }))).toBe("沒有這條決策");
    expect(sourceSays(source("D4", "decision", { replaced_by: "D6", says: "One Go handler." }))).toBe("已經被 D6 取代（原本是：One Go handler.）");
    expect(sourceSays(source("docs/none.md", "document", { there: false }))).toBe("找不到這份文件");
  });
});

describe("groundedNote", () => {
  it("says nothing of an item that is carried, or of none", () => {
    expect(groundedNote(item("ok", [source("B1", "brief")]))).toBeNull();
    expect(groundedNote(undefined)).toBeNull();
  });

  it("says an item with no source is the table's own", () => {
    expect(groundedNote(item("none"))).toEqual({ title: "議會自己加的", text: "你的需求、你的回答和先前的決策裡，都找不到它的依據。看看這是不是你要的。" });
  });

  it("names each source that does not hold, and no other", () => {
    const note = groundedNote(item("missing", [source("B1", "brief"), source("D99", "decision", { there: false }), source("D4", "decision", { replaced_by: "D6" })]));
    expect(note).toEqual({ title: "它說的依據不成立", text: "決策 D99：沒有這條決策；決策 D4：已經被 D6 取代" });
  });

  it("names the assumptions an item rests on alone", () => {
    const note = groundedNote(item("assumed", [source("A1", "assumption", { open: true }), source("A2", "assumption", { open: true })]));
    expect(note?.title).toBe("只靠還沒確認的假設");
    expect(note?.text).toBe("它的依據只有假設 A1、假設 A2，你還沒確認。到「假設」分頁回答，議會會照你的答案重審。");
  });

  it("says what the reader found", () => {
    expect(groundedNote(item("unsupported", [source("D1", "decision")], { point: "D1 asks for no cache" }))).toEqual({ title: "核對的人認為依據對不上", text: "D1 asks for no cache" });
    expect(groundedNote(item("unsupported", [source("D1", "decision")]))?.text).toBe("");
  });
});

describe("unreadNote", () => {
  it("says why nobody read an item whose sources are there", () => {
    expect(unreadNote(item("ok", [], { unread: "document" }))).toBe("依據裡有一份文件沒有拿給核對的人讀（文件太長，或是核對之後才加上的）：只確認了文件存在。");
    expect(unreadNote(item("ok", [], { unread: "changed" }))).toBe("改過之後，還沒有再核對依據。");
  });

  it("is empty when it was read, when the whole plan was not, and for an item that is marked anyway", () => {
    expect(unreadNote(item("ok"))).toBe("");
    expect(unreadNote(item("ok", [], { unread: "reader" }))).toBe("");
    expect(unreadNote(item("none", [], { unread: "changed" }))).toBe("");
    expect(unreadNote(undefined)).toBe("");
  });
});

describe("marked, stateLabel and tally", () => {
  it("marks every state but ok", () => {
    expect(marked(item("ok"))).toBe(false);
    expect(marked(undefined)).toBe(false);
    for (const state of ["none", "missing", "assumed", "unsupported"] as const) expect(marked(item(state))).toBe(true);
  });

  it("has a short word for each state that is marked", () => {
    expect(stateLabel("none")).toBe("沒有依據");
    expect(stateLabel("missing")).toBe("依據不成立");
    expect(stateLabel("assumed")).toBe("只靠假設");
    expect(stateLabel("unsupported")).toBe("依據對不上");
    expect(stateLabel("ok")).toBe("");
    expect(stateLabel(undefined)).toBe("");
  });

  it("counts what there is to look at by what is wrong, in one order, leaving out what there is none of", () => {
    const items = [item("unsupported"), item("none"), item("ok"), item("none"), item("assumed")];
    expect(tally(items, "張")).toBe("2 張沒有依據、1 張只靠假設、1 張依據對不上");
    expect(tally([item("missing")], "條")).toBe("1 條依據不成立");
    expect(tally([item("ok")], "張")).toBe("");
    expect(tally([], "張")).toBe("");
  });
});

describe("groundedOf", () => {
  const grounding: Grounding = { decisions: [{ ...item("none"), item: "D1" }], tickets: [{ ...item("ok"), item: "t1" }, { ...item("missing"), item: "D1" }], read: true };
  it("finds a decision or a ticket by its name, each among its own kind", () => {
    expect(groundedOf(grounding, "decisions", "D1")?.state).toBe("none");
    expect(groundedOf(grounding, "tickets", "D1")?.state).toBe("missing");
    expect(groundedOf(grounding, "tickets", "t1")?.state).toBe("ok");
  });
  it("finds nothing where there is nothing", () => {
    expect(groundedOf(grounding, "tickets", "t9")).toBeUndefined();
    expect(groundedOf(grounding, "decisions", undefined)).toBeUndefined();
    expect(groundedOf(undefined, "tickets", "t1")).toBeUndefined();
  });
});
