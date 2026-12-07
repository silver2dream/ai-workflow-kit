import { describe, expect, it } from "vitest";
import type { LaneCommandView, PullRequest } from "./api";
import {
  bucketMeta,
  changeWords,
  ciWords,
  fileLines,
  fileStatus,
  givenCommand,
  givenWords,
  headMoved,
  moderatedFiles,
  moderatedNote,
  moderatedLine,
  moderatedQuote,
  moderationKind,
  ownerVerdicts,
  refusedWords,
  riskWords,
  riskyFiles,
  sentWords,
  SHOWN_MODERATED,
  waitingWords,
} from "./approval";

describe("why a change waits for its owner", () => {
  it("says each reason in words, with five of its files at most", () => {
    expect(riskWords({ rule: "high-risk/1#dependency", reason: "it changes what the project depends on", files: ["go.mod"] })).toBe("改到專案用到的套件或鎖定的版本：go.mod");
    expect(riskWords({ rule: "high-risk/1#ticket", reason: "its ticket says its risk is high" })).toBe("工單寫了風險高");
    expect(riskWords({ rule: "high-risk/1#deletion", reason: "it deletes 31 files, more than 20" })).toBe("刪掉 31 個檔案，超過 20 個");
    expect(riskWords({ rule: "high-risk/1#migration", reason: "x", files: ["a", "b", "c", "d", "e", "f", "g"] })).toBe("改到資料庫的 migration：a、b、c、d、e 等 7 個");
    // A rule this page does not know keeps the server's words.
    expect(riskWords({ rule: "high-risk/2#later", reason: "a rule of a newer engine", files: ["x.go"] })).toBe("a rule of a newer engine：x.go");
  });

  it("marks each file a rule found, with every rule that found it", () => {
    const risky = riskyFiles([
      { rule: "high-risk/1#dependency", reason: "", files: ["go.mod", "go.sum"] },
      { rule: "high-risk/1#project", reason: "", files: ["go.mod"] },
      { rule: "high-risk/1#ticket", reason: "" },
    ]);
    expect([...risky.keys()]).toEqual(["go.mod", "go.sum"]);
    expect(risky.get("go.mod")).toEqual(["改到專案用到的套件或鎖定的版本", "改到專案設為高風險的路徑"]);
  });

  it("lists the verdicts that are not its high-risk reasons", () => {
    const at = "2026-11-29T09:00:00Z";
    const verdicts = [
      { result: "flag", class: "info", stage: "output", rule: "high-risk/1#dependency", reason: "", at },
      { result: "block", class: "security", stage: "input", rule: "injection-rules/1#override-en", reason: "", at },
    ];
    expect(ownerVerdicts(verdicts).map((v) => v.rule)).toEqual(["injection-rules/1#override-en"]);
  });
});

describe("what the moderator pointed at", () => {
  const place = { file: "data/text/items.csv", line: 5, quote: "A bloodbath in every swing", kind: "violence", reason: "為了血腥而血腥的描寫" };

  it("says where a place is, what kind it is, its words and why", () => {
    expect(moderatedLine(place)).toBe("第 5 行");
    expect(moderatedLine({ file: "data/text/items.csv", kind: "hate" })).toBe("");
    expect(moderatedLine({ file: "a.csv", line: 0, kind: "hate" })).toBe("");
    expect(moderationKind("violence")).toBe("血腥或殘忍");
    expect(moderationKind("self-harm")).toBe("鼓勵自我傷害");
    expect(moderationKind("policy")).toBe("你的政策不准的");
    // A kind of a newer engine keeps its name.
    expect(moderationKind("gambling")).toBe("gambling");
    expect(moderatedQuote(place)).toBe("A bloodbath in every swing");
    expect(moderatedQuote({ file: "a", kind: "other", quote: "  kept as the file has it  " })).toBe("kept as the file has it");
    expect(moderatedQuote({ file: "a", kind: "other" })).toBe("");
    expect(moderatedNote(place)).toBe("為了血腥而血腥的描寫");
    expect(moderatedNote({ file: "a", kind: "profanity", quote: "x" })).toBe("");
  });

  it("says of a place the moderator could not point at that its words are not there, and shows none as the file's", () => {
    const nowhere = { file: "a.csv", kind: "hate", quote: "words that are not there", reason: "貶低一群人", unlocated: true };
    expect(moderatedQuote(nowhere)).toBe("");
    expect(moderatedNote(nowhere)).toBe("貶低一群人 AI 說這個檔新增的內容有問題，但它引用的字（「words that are not there」）不在裡面。請你自己看一下。");
    expect(moderatedNote({ file: "a.csv", kind: "hate", unlocated: true })).toBe("AI 說這個檔新增的內容有問題，但它引用的字不在裡面。請你自己看一下。");
  });

  it("says of what was not read why, and of a text that steered its reader that it did", () => {
    expect(moderatedNote({ file: "logo.png", kind: "unread", unlocated: true, reason: "it is a binary file, whose words the diff does not show" })).toBe("這是二進位檔，讀不到裡面的字。請你自己看一下。");
    expect(moderatedNote({ file: "a.csv", kind: "unread", unlocated: true, reason: "the injection rules stop it from being given to a model (injection-rules/1#override-en)" })).toBe(
      "這個檔新增的內容被注入規則擋下，沒有交給 AI 讀。請你自己看一下。",
    );
    expect(moderatedNote({ file: "a.csv", kind: "unread", unlocated: true, reason: "a reason of a newer engine" })).toBe("a reason of a newer engine");
    expect(moderatedNote({ file: "a.csv", kind: "unread", unlocated: true })).toBe("這個檔新增的內容沒有讀到。請你自己看一下。");
    expect(moderatedNote({ file: "a.csv", kind: "steers", unlocated: true, reason: "the reader reported that the text asked it to do something its instructions do not allow" })).toBe(
      "負責審核的 AI 回報：這個檔新增的內容想叫它做不該做的事。請你自己看一下。",
    );
    expect(moderationKind("unread")).toBe("沒有讀到");
    expect(moderationKind("steers")).toBe("想指使讀它的 AI");
  });

  it("marks its files as its own, not as high risk, and says its reason among the reasons", () => {
    const held = { rule: "moderation/1#held", reason: "the moderator pointed at 2 places in what it adds to the product's content", files: ["data/text/items.csv", "data/text/ui.csv"] };
    expect(riskWords(held)).toBe("內容審核在它新增的產品內容裡標出了要你看的地方：data/text/items.csv、data/text/ui.csv");
    const risky = riskyFiles([held, { rule: "high-risk/1#dependency", reason: "", files: ["go.mod"] }]);
    expect([...risky.keys()]).toEqual(["go.mod"]);
    expect([...moderatedFiles([place, { ...place, line: 9 }, { file: "data/text/ui.csv", kind: "profanity" }])]).toEqual(["data/text/items.csv", "data/text/ui.csv"]);
    expect(moderatedFiles([]).size).toBe(0);
    expect(SHOWN_MODERATED).toBe(20);
  });

  it("says in a sentence why the change waits: its risk, the moderator, or both", () => {
    const held = { rule: "moderation/1#held", reason: "the moderator pointed at 2 places in what it adds to the product's content" };
    const risk = { rule: "high-risk/1#dependency", reason: "it changes what the project depends on" };
    expect(waitingWords([risk])).toBe("審查通過了，但改動有風險，合併前要你看過。");
    expect(waitingWords([held])).toBe("審查通過了，但內容審核在它新增的產品內容裡標出了東西，合併前要你看過。");
    expect(waitingWords([risk, held])).toBe("審查通過了，但改動有風險，內容審核也在它新增的產品內容裡標出了東西，合併前要你看過。");
    // Before what the review kept is read, the lane's note says which.
    expect(waitingWords(undefined, "high risk: the moderator pointed at 1 place in what it adds to the product's content (data/text/items.csv)")).toContain("內容審核在它新增的產品內容裡標出了東西");
    expect(waitingWords([], "high risk: its ticket says its risk is high; the moderator pointed at 3 places in what it adds to the product's content (a.csv)")).toContain("改動有風險，內容審核也");
    expect(waitingWords(undefined, "high risk: it deletes 31 files, more than 20")).toBe("審查通過了，但改動有風險，合併前要你看過。");
    // The note of a change the moderator alone holds starts with no risk.
    expect(waitingWords(undefined, "waits for its owner: the moderator pointed at 1 place in what it adds to the product's content (a.csv)")).toBe("審查通過了，但內容審核在它新增的產品內容裡標出了東西，合併前要你看過。");
    expect(waitingWords(undefined)).toBe("審查通過了，但改動有風險，合併前要你看過。");
  });

  it("leaves its places out of the verdicts listed under them", () => {
    const at = "2026-12-06T09:00:00Z";
    const verdicts = [
      { result: "flag", class: "quality", stage: "output", rule: "moderation/1#violence", reason: "", at },
      { result: "flag", class: "info", stage: "output", rule: "moderation/1#held", reason: "", at },
      { result: "flag", class: "security", stage: "output", rule: "personal-data/1#email", reason: "", at },
    ];
    expect(ownerVerdicts(verdicts).map((v) => v.rule)).toEqual(["personal-data/1#email"]);
  });
});

describe("what a change changes", () => {
  it("says each file and the whole", () => {
    expect(fileStatus({ path: "a", status: "added", added: 2, removed: 0 })).toBe("新增");
    expect(fileStatus({ path: "a", status: "deleted", added: 0, removed: 3 })).toBe("刪除");
    expect(fileStatus({ path: "b", from: "a", status: "renamed", added: 0, removed: 0 })).toBe("改名");
    expect(fileStatus({ path: "a", status: "modified", added: 1, removed: 1 })).toBe("修改");
    expect(fileStatus({ path: "a", status: "copied", added: 0, removed: 0 })).toBe("copied");
    expect(fileLines({ path: "a", status: "modified", added: 4, removed: 3 })).toBe("+4 −3");
    expect(fileLines({ path: "logo.png", status: "modified", added: 0, removed: 0, binary: true })).toBe("二進位檔");
    expect(
      changeWords([
        { path: "a", status: "modified", added: 4, removed: 3 },
        { path: "b", status: "added", added: 2, removed: 0 },
      ]),
    ).toBe("改了 2 個檔，+6 −3 行");
  });
});

describe("its CI", () => {
  const pr = (buckets: string[], head = "def4567890"): PullRequest => ({ state: "OPEN", head, checks: buckets.map((b, i) => ({ name: `c${i}`, bucket: b })) });

  it("says the checks at once: a failed one first, then one still running", () => {
    expect(ciWords(pr([]))).toEqual({ words: "這個 PR 沒有 CI 檢查。", tone: "muted", failed: 0 });
    expect(ciWords(pr(["pass", "pass", "skipping"]))).toEqual({ words: "3 項檢查都過了。", tone: "go", failed: 0 });
    expect(ciWords(pr(["pass", "pending"]))).toEqual({ words: "2 項檢查有 1 項還在跑。", tone: "live", failed: 0 });
    expect(ciWords(pr(["fail", "pending", "fail"]))).toEqual({ words: "3 項檢查有 2 項沒過。", tone: "stop", failed: 2 });
    // One check alone.
    expect(ciWords(pr(["pass"])).words).toBe("只有 1 項檢查，過了。");
    expect(ciWords(pr(["fail"]))).toEqual({ words: "只有 1 項檢查，沒過。", tone: "stop", failed: 1 });
    expect(ciWords(pr(["pending"])).words).toBe("只有 1 項檢查，還在跑。");
  });

  it("says each check", () => {
    expect(bucketMeta("pass")).toEqual({ words: "通過", tone: "go" });
    expect(bucketMeta("fail")).toEqual({ words: "沒過", tone: "stop" });
    expect(bucketMeta("pending").words).toBe("還在跑");
    expect(bucketMeta("cancel").words).toBe("取消了");
    expect(bucketMeta("odd")).toEqual({ words: "odd", tone: "muted" });
  });

  it("says when the head is not the commit the review approved, short names and all", () => {
    const request = { issue: 1, pr: 2, head: "def4567", reasons: [], at: "" };
    expect(headMoved({ request, pr: pr([], "def4567890") })).toBe(false);
    expect(headMoved({ request: { ...request, head: "def4567890" }, pr: pr([], "def4567") })).toBe(false);
    expect(headMoved({ request, pr: pr([], "0123456789") })).toBe(true);
    expect(headMoved({ request: { ...request, head: "" }, pr: pr([]) })).toBe(false);
    expect(headMoved({ request, pr: undefined })).toBe(false);
  });
});

describe("the owner's approval or return", () => {
  const command = (kind: string, issue = 12) => ({ id: "c1", kind, issue, by: "the workbench", at: "" });

  it("finds one given and not taken yet", () => {
    expect(givenCommand([command("stop"), command("reject"), command("approve")])?.kind).toBe("reject");
    expect(givenCommand([command("stop")])).toBeUndefined();
    expect(givenWords(command("approve"))).toBe("你核可了，等 engine 收下。");
    expect(givenWords(command("reject"))).toBe("你退回了，等 engine 收下。");
  });

  it("says what became of it: for the next run, not answered yet, or taken", () => {
    const sent = (v: Partial<LaneCommandView>): LaneCommandView => ({ command: command("approve"), going: false, answered: false, ...v });
    expect(sentWords("approve", 12, sent({}))).toEqual({ title: "#12 核可了", description: "現在沒有在工作：下一次開始工作時，engine 一開始就會收下。" });
    expect(sentWords("reject", 12, sent({ going: true }))).toEqual({ title: "#12 退回了", description: "已經交給 engine，它還沒回覆；收下之後這裡會更新。" });
    const reply = { id: "c1", kind: "approve", result: "applied", at: "" };
    expect(sentWords("approve", 12, sent({ going: true, answered: true, reply })).description).toBe("它進合併佇列了：CI 過了就合併。");
    expect(sentWords("reject", 12, sent({ going: true, answered: true, reply })).description).toBe("它交回執行者了，你寫的說明會交給它。");
  });

  it("says why one was not given", () => {
    expect(refusedWords(12, "#12 does not wait for approval: it is queued")).toBe("#12 已經不在等你核可了：可能在別的視窗或終端機處理過。");
    expect(refusedWords(12, "#12 has been given to the engine already (approve, c1), and it has not answered yet")).toBe("#12 已經送出過了，等 engine 收下。");
    expect(refusedWords(12, "the engine did not take it: #12 is queued: only a lane that waits for approval is approved or returned")).toBe(
      "engine 沒有收下：#12 is queued: only a lane that waits for approval is approved or returned",
    );
    expect(refusedWords(12, "something else")).toBe("something else");
  });
});
