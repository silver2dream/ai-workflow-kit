import { describe, expect, it } from "vitest";
import type { EngineCommand, LaneCommandView } from "./api";
import { givenLaneWords, laneRefusedWords, laneSentWords, pendingOf, priorityChoices, type LaneKind } from "./lanes";

const command = (kind: string, issue?: number, args?: Record<string, string>): EngineCommand => ({ id: `${kind}-${issue}`, kind, issue, args, by: "the workbench", at: "" });
const view = (v: Partial<LaneCommandView>): LaneCommandView => ({ command: command("pause", 5), going: false, answered: false, ...v });

describe("the commands of a lane", () => {
  it("offers none and 1 to 9, and a priority set above them", () => {
    expect(priorityChoices()).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);
    expect(priorityChoices(4)).toHaveLength(10);
    expect(priorityChoices(20).at(-1)).toBe(20);
  });

  it("finds the commands of a ticket: its own, and a group it is named in", () => {
    const pending = [command("pause", 5), command("note", 6), command("pin", undefined, { issues: "4,15" }), command("unpin", undefined, { issues: "5" }), command("stop")];
    expect(pendingOf(pending, 5).map((c) => c.kind)).toEqual(["pause", "unpin"]);
    expect(pendingOf(pending, 15).map((c) => c.kind)).toEqual(["pin"]);
    expect(pendingOf(pending, 1)).toEqual([]);
  });

  it("says what became of a command: for the next run, given, or taken", () => {
    expect(laneSentWords("pause", [5], view({}))).toEqual({ title: "#5 暫停了", description: "現在沒有在工作：下一次開始工作時，engine 一開始就會收下。" });
    expect(laneSentWords("pause", [5], view({ going: true })).description).toBe("已經交給 engine，它還沒回覆；收下之後這裡會更新。");
    const taken = (reason: string) => view({ going: true, answered: true, reply: { id: "x", kind: "pause", result: "applied", reason, at: "" } });
    expect(laneSentWords("pause", [5], taken("the step it was at (the implementer writing it) is stopped; it pauses as soon as the step has ended")).description).toContain("馬上停下");
    expect(laneSentWords("pause", [5], taken("it is paused")).description).toBe("接著做之前，engine 不碰它。");
    expect(laneSentWords("resume", [5], taken("the pause is taken back; the step it was at stops all the same, and is done again")).description).toContain("暫停取消了");
    expect(laneSentWords("cancel", [5], taken("it is cancelled: it is no longer a ticket")).description).toBe("它的工作標籤拿掉了，PR 留著。");
    expect(laneSentWords("hold_merge", [5], taken("it is not merged until you let it go; its merge that ran is stopped")).description).toContain("正在進行的合併停下了");
    expect(laneSentWords("priority", [5], taken("its priority is 2"), 2).title).toBe("#5 的優先改成 2");
    expect(laneSentWords("priority", [5], taken("its priority is taken off"), 0).title).toBe("#5 拿掉了優先");
    expect(laneSentWords("pin", [5, 7], taken("")).title).toBe("#5、#7 一起做");
    expect(laneSentWords("set_parallel", [], taken(""), 3).title).toBe("這一輪同時做 3 件事");
    const kinds: LaneKind[] = ["pause", "resume", "cancel", "note", "priority", "hold_merge", "release_merge", "pin", "unpin", "set_parallel"];
    for (const kind of kinds) {
      const said = laneSentWords(kind, [5], taken(""), 1);
      expect(said.title && said.description, kind).toBeTruthy();
    }
  });

  it("says why a command was not given", () => {
    expect(laneRefusedWords("#5 has been given to the engine already (pause, x), and it has not answered yet")).toBe("已經送出過了，等 engine 收下。");
    expect(laneRefusedWords("#5 is merged: its lane is over")).toBe("這張工單已經結束了。");
    expect(laneRefusedWords("#5 has no lane: the engine has not taken it up")).toBe("engine 手上沒有這張工單。");
    expect(laneRefusedWords("no run is going: engine.max_parallel …")).toBe("現在沒有在工作：同時做幾件事要在設定頁改。");
    expect(laneRefusedWords("the engine did not take it: #5 is paused already")).toBe("engine 沒有收下：#5 is paused already");
    expect(laneRefusedWords("something else")).toBe("something else");
  });

  it("says a command not taken yet", () => {
    expect(givenLaneWords(command("pause", 5))).toBe("你暫停了它，等 engine 收下。");
    expect(givenLaneWords(command("priority", 5, { priority: "0" }))).toBe("你拿掉了它的優先，等 engine 收下。");
    expect(givenLaneWords(command("priority", 5, { priority: "3" }))).toBe("你把它的優先改成 3，等 engine 收下。");
    for (const kind of ["resume", "cancel", "note", "hold_merge", "release_merge", "pin", "unpin", "approve", "reject"]) {
      expect(givenLaneWords(command(kind, 5)), kind).toContain("等 engine 收下");
    }
  });
});
