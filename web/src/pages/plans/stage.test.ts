import { describe, expect, it } from "vitest";
import type { Entry, MeetingState, Topic } from "@/lib/council";
import { byTopic, PART } from "./Meeting";
import { afterTopics, stageOf, stoppedWords, stopReason, wordRange } from "./stage";

const meeting = (set: Partial<MeetingState> = {}): MeetingState => ({
  state: "meeting",
  topic: 0,
  topics: 8,
  calls: 1,
  limit: 200,
  updated: "",
  questions: 0,
  ...set,
});
const words = Array.from({ length: 17 }, (_, i) => `W${i + 3}`);

describe("stageOf", () => {
  it("says the topic while the topics are held", () => {
    expect(stageOf(meeting({ phase: "topics", topic: 3 }))?.label).toBe("第 3 / 8 題");
    // A meeting before it said its part: the topic it said.
    expect(stageOf(meeting({ topic: 8 }))?.label).toBe("第 8 / 8 題");
  });

  it("says the owner's review, with how many words it is of, and not the first topic", () => {
    const stage = stageOf(meeting({ phase: "owner", words }));
    expect(stage).toEqual({ kind: "part", phase: "owner", label: "照你的 17 句話重審" });
    expect(stageOf(meeting({ phase: "owner" }))?.label).toBe("照你的話重審");
    // A review while a topic is held is the review all the same.
    expect(stageOf(meeting({ phase: "owner", topic: 3, words: ["W1"] }))?.label).toBe("照你的 1 句話重審");
  });

  it("names the other parts", () => {
    expect(stageOf(meeting({ phase: "worklist" }))?.label).toBe("排工單");
    expect(stageOf(meeting({ phase: "sources" }))?.label).toBe("核對出處");
    expect(stageOf(meeting({ phase: "agenda" }))?.label).toBe("排議程");
  });

  it("does not make topic 0 the first topic", () => {
    // An earlier meeting stopped past its topics: what the page knows of it.
    expect(stageOf(meeting({ topic: 0 }), 8)?.label).toBe("議題都談完了");
    expect(stageOf(meeting({ topic: 0 }), 5)).toBeNull();
    expect(stageOf(meeting({ topic: 0 }))).toBeNull();
    expect(stageOf(meeting({ phase: "topics", topic: 0 }))).toBeNull();
  });
});

describe("afterTopics", () => {
  it("is the owner's review, the work list and the sources, or an earlier meeting past every topic", () => {
    expect(afterTopics(meeting({ phase: "owner" }))).toBe(true);
    expect(afterTopics(meeting({ phase: "worklist" }))).toBe(true);
    expect(afterTopics(meeting({ phase: "sources" }))).toBe(true);
    expect(afterTopics(meeting({ phase: "topics", topic: 2 }))).toBe(false);
    expect(afterTopics(meeting({ phase: "agenda" }))).toBe(false);
    expect(afterTopics(meeting({ topic: 0 }), 8)).toBe(true);
    expect(afterTopics(meeting({ topic: 0 }), 2)).toBe(false);
  });
});

describe("stoppedWords", () => {
  it("says where it stopped and why, by what awkit said", () => {
    const note = "the meeting stopped at the work list: owner W3, W4 review: the call did not finish in time: context deadline exceeded";
    const said = stoppedWords(meeting({ state: "failed", phase: "owner", words, note }));
    expect(said).toContain("停在「照你的話重審」（W3–W19）。");
    expect(said).toContain("超過了時間上限");
    expect(said).toContain("一次寫文件最多等多久");
    expect(said).not.toContain("Claude 暫時沒回應");
    expect(stoppedWords(meeting({ state: "failed", phase: "topics", topic: 4, note: "You've hit your usage limit" }))).toMatch(/^停在第 4 \/ 8 題。AI 的用量到了上限/);
    expect(stoppedWords(meeting({ state: "failed", phase: "worklist", note: "the answer holds no JSON object" }))).toBe(
      "停在「排工單」。會議遇到錯誤停下來，原因在下面的原文。按「接著開會」從停下的地方繼續，說過的不會重來。",
    );
  });

  it("tells the reasons apart", () => {
    expect(stopReason("context deadline exceeded")).toBe("time");
    expect(stopReason("the question was not answered in time")).toBe("time");
    expect(stopReason("codex ended with error: Your workspace is out of credits.")).toBe("usage");
    expect(stopReason("429 Too Many Requests")).toBe("usage");
    expect(stopReason("the answer holds no JSON object")).toBe("other");
    expect(stopReason(undefined)).toBe("other");
  });
});

describe("wordRange", () => {
  it("names a run of words by its ends, and a few by each", () => {
    expect(wordRange(words)).toBe("W3–W19");
    expect(wordRange(["W1", "W2"])).toBe("W1、W2");
    expect(wordRange([])).toBe("");
  });
});

describe("byTopic", () => {
  it("keeps what belongs to no topic apart from the last topic", () => {
    const topics = [{ id: "scope" }, { id: "build" }] as Topic[];
    const entry = (seq: number, kind: Entry["kind"], topic?: string): Entry => ({ seq, at: "", step: `${kind} ${seq}`, kind, topic });
    const groups = byTopic(
      [entry(1, "agenda"), entry(2, "proposal", "scope"), entry(3, "word", "scope"), entry(4, "ruling", "build"), entry(5, "worklist"), entry(6, "word"), entry(7, "review"), entry(8, "stopped")],
      topics,
    );
    expect(groups.get("scope")?.map((e) => e.seq)).toEqual([1, 2, 3]);
    expect(groups.get("build")?.map((e) => e.seq)).toEqual([4, 8]);
    expect(groups.get(PART)?.map((e) => e.seq)).toEqual([5, 6, 7]);
  });
});
