import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, type DraftCommand, type LaneCommandView } from "./api";
import {
  allSent,
  canSend,
  draftRefused,
  draftRows,
  draftSent,
  draftWords,
  giveDrafted,
  MAX_WORDS,
  noDraftWords,
  ownChoice,
  rowProblem,
  takesNote,
  ticketsOf,
  toSend,
  type DraftRow,
} from "./interpret";

const command = (kind: string, more: Partial<DraftCommand> = {}): DraftCommand => ({ kind, priority: 0, ...more });

/** Every kind of command a draft may have (interpret.Kinds), with the fields its kind uses. */
const EVERY: DraftCommand[] = [
  command("pause", { issue: 12, note: "不要動 util.go" }),
  command("resume", { issue: 13 }),
  command("cancel", { issue: 20 }),
  command("note", { issue: 12, note: "時間一律用 UTC" }),
  command("priority", { issue: 9, priority: 1 }),
  command("pin", { issues: [9, 20] }),
  command("unpin", { issues: [13] }),
  command("hold_merge", { issue: 12 }),
  command("release_merge", { issue: 15 }),
  command("approve", { issue: 7 }),
  command("reject", { issue: 7, note: "版本鎖在 1.4" }),
  command("set_parallel", { parallel: 3 }),
];

const taken = (going: boolean, answered = going, reason = ""): LaneCommandView => ({
  command: { id: "c1", kind: "x", by: "the workbench (your words)", at: "" },
  going,
  answered,
  reply: answered ? { id: "c1", kind: "x", result: "applied", reason, at: "" } : undefined,
});

describe("a draft of commands", () => {
  it("says each command as the page says a command anywhere", () => {
    expect(EVERY.map(draftWords)).toEqual([
      "工單 #12：暫停",
      "工單 #13：接著做",
      "工單 #20：取消",
      "工單 #12：補說明",
      "工單 #9：優先 1",
      "#9、#20：一起做",
      "#13：拿出一起做的組",
      "工單 #12：先別合併",
      "工單 #15：可以合併了",
      "工單 #7：核可",
      "工單 #7：退回",
      "同時做 3 件事",
    ]);
    expect(draftWords(command("priority", { issue: 9, priority: 0 }))).toBe("工單 #9：拿掉優先");
    expect(EVERY.map(ticketsOf)).toEqual([[12], [13], [20], [12], [9], [9, 20], [13], [12], [15], [7], [7], []]);
  });

  it("starts with every command checked but a cancel and an approval, which are the person's own to check", () => {
    const rows = draftRows({ commands: EVERY, explanation: "", going: true });
    expect(rows.filter((r) => !r.checked).map((r) => r.command.kind)).toEqual(["cancel", "approve"]);
    expect(ownChoice("cancel")).toContain("取消收不回來");
    expect(ownChoice("approve")).toContain("最後一關");
    for (const c of EVERY) if (c.kind !== "cancel" && c.kind !== "approve") expect(ownChoice(c.kind), c.kind).toBe("");
    // The note is the command's, to be changed; none is an empty one.
    expect(rows.map((r) => r.note)).toEqual(["不要動 util.go", "", "", "時間一律用 UTC", "", "", "", "", "", "", "版本鎖在 1.4", ""]);
    expect(rows.every((r) => r.result === undefined)).toBe(true);
    expect(EVERY.filter((c) => takesNote(c.kind)).map((c) => c.kind)).toEqual(["pause", "note", "reject"]);
  });

  it("sends what is checked and not taken yet, and nothing while one of them cannot go", () => {
    const rows = draftRows({ commands: EVERY, explanation: "", going: true });
    expect(toSend(rows)).toEqual([0, 1, 3, 4, 5, 6, 7, 8, 10, 11]);
    expect(canSend(rows)).toBe(true);
    expect(allSent(rows)).toBe(false);
    // A note with no text cannot go; unchecked, it does not keep the others.
    const empty = rows.map((r, i) => (i === 3 ? { ...r, note: "  " } : r));
    expect(rowProblem(empty[3])).toBe("補說明要有內容：寫了才能送出。");
    expect(canSend(empty)).toBe(false);
    expect(canSend(empty.map((r, i) => (i === 3 ? { ...r, checked: false } : r)))).toBe(true);
    // A pause and a return go with no note; a note past the most does not.
    expect(rowProblem({ ...rows[0], note: "" })).toBe("");
    expect(rowProblem({ ...rows[10], note: "" })).toBe("");
    expect(rowProblem({ ...rows[0], note: "長".repeat(4000) })).toBe("");
    expect(rowProblem({ ...rows[0], note: "長".repeat(4001) })).toBe("說明最多 4000 字。");
    expect(rowProblem({ ...rows[1], note: "長".repeat(4001) })).toBe("");
    // None checked: nothing to send.
    const none = rows.map((r) => ({ ...r, checked: false }));
    expect(toSend(none)).toEqual([]);
    expect(canSend(none)).toBe(false);
    expect(allSent(none)).toBe(false);

    // Taken rows are not sent again; a refused one is, when it stays checked.
    const ok = { ok: true, title: "t" };
    const after: DraftRow[] = rows.map((r, i) => (i === 0 ? { ...r, result: ok } : i === 1 ? { ...r, result: { ok: false, title: "沒有收下" } } : r));
    expect(toSend(after)).toEqual([1, 3, 4, 5, 6, 7, 8, 10, 11]);
    expect(allSent(after)).toBe(false);
    const all = rows.map((r) => (r.checked ? { ...r, result: ok } : r));
    expect(toSend(all)).toEqual([]);
    expect(allSent(all)).toBe(true);
    expect(canSend(all)).toBe(false);
    // The person checks the cancel after: there is something to send again.
    expect(allSent(all.map((r, i) => (i === 2 ? { ...r, checked: true } : r)))).toBe(false);
  });

  it("says what became of each command as its button says it", () => {
    expect(draftSent(EVERY[0], taken(true, true, "the step it was at is stopped"))).toEqual({
      ok: true,
      title: "#12 暫停了",
      description: "正在做的那一步馬上停下，停好就暫停；接著做時從頭再做那一步。",
    });
    expect(draftSent(EVERY[4], taken(true))).toEqual({ ok: true, title: "#9 的優先改成 1", description: "接下來挑工單、排合併佇列，都照這個順序。" });
    expect(draftSent(command("priority", { issue: 9, priority: 0 }), taken(true)).title).toBe("#9 拿掉了優先");
    expect(draftSent(EVERY[5], taken(true)).title).toBe("#9、#20 一起做");
    // One that waits says that it waits: its row names the command already.
    for (const c of EVERY) {
      expect(draftSent(c, taken(false)), c.kind).toEqual({ ok: true, title: "送出了，等 engine 收下", description: "現在沒有在工作：下一次開始工作時，它一開始就會收下。" });
      expect(draftSent(c, taken(true, false)), c.kind).toEqual({ ok: true, title: "送出了，engine 還沒回覆", description: "它收下之後，下面「每張工單走到哪」會更新。" });
    }
    expect(draftSent(EVERY[11], taken(true)).title).toBe("這一輪同時做 3 件事");
    expect(draftSent(EVERY[9], taken(true))).toEqual({ ok: true, title: "#7 核可了", description: "它進合併佇列了：CI 過了就合併。" });
    expect(draftSent(EVERY[10], taken(true))).toEqual({ ok: true, title: "#7 退回了", description: "它交回執行者了，你寫的說明會交給它。" });

    expect(draftRefused(EVERY[0], new ApiError("the engine did not take it: #12 is paused already", 409))).toEqual({
      ok: false,
      title: "沒有收下",
      description: "engine 沒有收下：#12 is paused already",
    });
    expect(draftRefused(EVERY[9], new ApiError("#7 does not wait for approval", 409)).description).toBe("#7 已經不在等你核可了：可能在別的視窗或終端機處理過。");
    expect(draftRefused(EVERY[2], new ApiError("#20 has no lane, and is no open ticket", 404)).description).toBe("engine 手上沒有這張工單。");
    expect(draftRefused(EVERY[1], "no answer").description).toBe("no answer");
  });

  it("says why words made no draft: the server's reason as it is, and what kept them from being read", () => {
    expect(MAX_WORDS).toBe(1000);
    expect(noDraftWords(new ApiError("不知道你說的是哪一張工單，請說編號。", 422))).toBe("不知道你說的是哪一張工單，請說編號。");
    expect(noDraftWords(new ApiError("another sentence of this project is being read: wait for its draft", 409))).toBe("上一句還在翻：等它翻完再送。");
    expect(noDraftWords(new ApiError("the interpreter (claude-code) gave no answer: it ended timeout", 502))).toBe(
      "翻指令的 AI 沒有回答，這一句沒翻成。再試一次；一直這樣的話，到設定頁「白話指令」看它用的是哪一個 AI。（the interpreter (claude-code) gave no answer: it ended timeout）",
    );
    expect(noDraftWords(new ApiError("the interpreter cannot be set up: agents.interpreter: no provider \"cheap\"", 500))).toBe(
      "這一句沒翻成：the interpreter cannot be set up: agents.interpreter: no provider \"cheap\"",
    );
    expect(noDraftWords(new ApiError("工作台不認得這個瀏覽器了：請用終端機裡 awkit ui 最後印出的網址重新打開。", 401))).toContain("工作台不認得這個瀏覽器了");
    expect(noDraftWords(new TypeError("Failed to fetch"))).toBe("送不出去：Failed to fetch");
  });
});

describe("sending a command of a draft", () => {
  afterEach(() => vi.unstubAllGlobals());

  /** The server takes everything, and keeps what it was sent. */
  function server() {
    const sent: { method: string; url: string; body: unknown; marked: string }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        sent.push({ method: init.method ?? "GET", url, body: JSON.parse(String(init.body)), marked: (init.headers as Record<string, string>)["X-AWK-Workbench"] });
        return new Response(JSON.stringify(taken(true)), { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );
    return sent;
  }

  it("gives each kind by the address its button uses, marked as made of the person's words", async () => {
    const sent = server();
    for (const c of EVERY) await giveDrafted("a b", c, c.note ?? "");
    const at = "/api/projects/a%20b";
    expect(sent.map((s) => [s.url, s.body])).toEqual([
      [`${at}/lanes/12/pause`, { note: "不要動 util.go", words: true }],
      [`${at}/lanes/13/resume`, { words: true }],
      [`${at}/lanes/20/cancel`, { words: true }],
      [`${at}/lanes/12/note`, { note: "時間一律用 UTC", words: true }],
      [`${at}/lanes/9/priority`, { priority: 1, words: true }],
      [`${at}/lanes/pin`, { issues: [9, 20], words: true }],
      [`${at}/lanes/unpin`, { issues: [13], words: true }],
      [`${at}/lanes/12/hold`, { words: true }],
      [`${at}/lanes/15/release`, { words: true }],
      [`${at}/lanes/7/approve`, { words: true }],
      [`${at}/lanes/7/reject`, { note: "版本鎖在 1.4", words: true }],
      [`${at}/engine/parallel`, { parallel: 3, words: true }],
    ]);
    expect(sent.every((s) => s.method === "POST" && s.marked === "1")).toBe(true);
  });

  it("sends the note as the person left it: trimmed, and none for a pause they emptied", async () => {
    const sent = server();
    await giveDrafted("p", EVERY[0], "  只改 parser  ");
    await giveDrafted("p", EVERY[0], "   ");
    await giveDrafted("p", EVERY[10], "");
    await giveDrafted("p", command("priority", { issue: 9, priority: 0 }), "");
    expect(sent.map((s) => s.body)).toEqual([{ note: "只改 parser", words: true }, { words: true }, { note: "", words: true }, { priority: 0, words: true }]);
  });

  it("gives no command of a kind there is none of", async () => {
    const sent = server();
    await expect(giveDrafted("p", command("stop_now"), "")).rejects.toThrow("沒有「stop_now」這種指令。");
    expect(sent).toEqual([]);
  });
});
