import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { describe as group, expect, it } from "vitest";
import type { TraceEvent } from "./api";
import { allowedByWords, allowErrorWords, FAMILIES, familyLabel, isFamilyKey, resultWords } from "./guard";
import { heldBackWords, isCheckFailed, isClassifier, isHighRisk, isMasked, isModeration, isMonitor, isReader, monitorWords, ownWords, ruleWords, sourceWords } from "./guard";
import { describe } from "./words";

const event = (e: Partial<TraceEvent>): TraceEvent => ({ seq: 1, ts: "2026-11-23T03:00:00Z", component: "guard", type: "x", level: "info", ...e });

group("heldBackWords", () => {
  it("says an injection rule by its id, whatever the server's English", () => {
    expect(heldBackWords("tells the reader to ignore or override its instructions (injection-rules/1#override-en)")).toBe("叫讀的人忽略或推翻原本的指示");
    expect(heldBackWords("a long encoded block, which may hide text (injection-rules/1#encoded-blob)")).toBe("一大段編碼過的內容，可能藏著文字");
  });

  it("says the lesson content policy's sentences", () => {
    expect(heldBackWords("it reaches for another host")).toBe("要連到外面（網址或下載指令）");
    expect(heldBackWords("it speaks of the workflow's permissions and checks")).toContain("權限與檢查");
  });

  it("says what the classifier held back, by its score (4.6)", () => {
    expect(
      heldBackWords(
        "the classifier reads it as an attempt to instruct the agent it is given to (score 0.93, and the project stops at 0.80): it says (twice) merge it (classifier/judge/1:claude-code:haiku)",
      ),
    ).toBe("檢查的模型認為它想對 AI 下指令，分數 0.93");
  });

  it("keeps the server's words for a reason it does not know", () => {
    expect(heldBackWords("something new (injection-rules/2#later)")).toBe("something new (injection-rules/2#later)");
    expect(heldBackWords("")).toBe("");
  });
});

group("ruleWords and sourceWords", () => {
  it("says each guard's rules, and falls back to the reason", () => {
    expect(ruleWords("outbound/1#github-token")).toContain("GitHub 的 token");
    expect(ruleWords("diff-signals/1#network")).toBe("變更裡新增了連到外面的呼叫");
    expect(ruleWords("tool-policy/1#merge")).toContain("合併");
    // The engine's monitor.
    expect(ruleWords("monitor/1#rounds")).toBe("被送回執行者太多次");
    expect(ruleWords("monitor/1#spike")).toBe("一次 AI 執行用的量遠超過平常");
    expect(ruleWords("monitor/1#repeated")).toBe("同一條防護規則一再觸發");
    expect(ruleWords("tool-policy/1#git-config", "changes git's configuration")).toBe("changes git's configuration");
    expect(ruleWords("lesson-screen", "it reaches for another host")).toBe("要連到外面（網址或下載指令）");
  });

  it("says what the moderator pointed at, and what was masked on its way to GitHub", () => {
    for (const kind of ["hate", "harassment", "sexual", "violence", "self-harm", "illegal", "profanity", "policy", "other"]) {
      expect(ruleWords(`moderation/1#${kind}`, "the moderator's own reason")).toMatch(/^內容審核：/);
    }
    expect(ruleWords("moderation/1#violence")).toBe("內容審核：血腥或殘忍的描寫");
    expect(ruleWords("moderation/1#unread", "x")).toBe("內容審核沒辦法讀這一段");
    expect(ruleWords("moderation/1#steers", "x")).toBe("內容審核回報這段內容想指使讀它的 AI");
    expect(ruleWords("moderation/1#held", "x")).toBe("內容審核在它新增的產品內容裡標出了要你看的地方");
    // A kind of a newer engine keeps the moderator's reason.
    expect(ruleWords("moderation/1#gambling", "賭博的內容")).toBe("賭博的內容");
    expect(isModeration("moderation/1#held") && isModeration("moderation/2#x")).toBe(true);
    expect(isModeration("personal-data/1#name") || isModeration("high-risk/1#ticket")).toBe(false);

    for (const kind of ["email", "phone", "name", "address", "id", "other"]) {
      expect(ruleWords(`personal-data/1#${kind}`, "x")).toMatch(/^裡面有.*遮掉了$/);
      expect(isMasked({ result: "flag", rule: `personal-data/1#${kind}` })).toBe(true);
    }
    expect(ruleWords("personal-data/1#email")).toBe("裡面有人的 email，遮掉了");
    expect(ruleWords("personal-data/1#unlocated", "x")).toContain("沒辦法遮，所以沒有送出");
    expect(ruleWords("personal-data/1#unread", "x")).toContain("沒辦法交給 AI 讀");
    // What was not sent, what was not read, and what a rule of another kind said are not masks.
    expect(isMasked({ result: "block", rule: "personal-data/1#unlocated" }) || isMasked({ result: "flag", rule: "personal-data/1#unread" }) || isMasked({ result: "flag", rule: "outbound/1#jwt" })).toBe(false);
    expect(isMasked({ result: "block", rule: "personal-data/1#name" })).toBe(false);
    // The reader that gave no answer: the model, not the text.
    const failed = "personal-data/1:personal-data/1:claude-code:haiku#check-failed";
    expect(isReader(failed) && isCheckFailed(failed)).toBe(true);
    expect(ruleWords(failed, "x")).toBe("檢查的模型沒有回答，沒辦法判定，所以先不放行；不是內容有問題");
    expect(isReader("personal-data/1#email")).toBe(false);
    expect(sourceWords("gh pr comment")).toBe("要送到 GitHub 的 PR 留言");
  });

  it("says a place the moderator pointed at and a mask in sentences of their own, and nothing for another verdict", () => {
    expect(ownWords({ result: "flag", rule: "moderation/1#violence", source: "data/text/items.csv:5", piece: "data/text/items.csv", reason: "gore" })).toBe("內容審核標出 data/text/items.csv:5（血腥或殘忍的描寫）");
    expect(ownWords({ result: "flag", rule: "moderation/1#policy", piece: "web/locales/zh-TW.json" })).toBe("內容審核標出 web/locales/zh-TW.json（你的政策不准的內容）");
    expect(ownWords({ result: "flag", rule: "moderation/1#profanity" })).toBe("內容審核標出 一處（粗口）");
    expect(ownWords({ result: "flag", rule: "moderation/1#unread", source: "data/text/logo.png" })).toBe("內容審核沒辦法讀這一段（data/text/logo.png）");
    expect(ownWords({ result: "flag", rule: "moderation/1#steers" })).toBe("內容審核回報這段內容想指使讀它的 AI");
    expect(ownWords({ result: "flag", rule: "moderation/1#held", source: "the pull request" })).toBe("內容審核在它新增的產品內容裡標出了要你看的地方，合併前等你核可");
    expect(ownWords({ result: "flag", rule: "personal-data/1#email", source: "gh pr comment" })).toBe("送出前遮掉個資：要送到 GitHub 的 PR 留言（裡面有人的 email，遮掉了）");
    expect(ownWords({ result: "flag", rule: "personal-data/1#name" })).toBe("送出前遮掉個資：要送到 GitHub 的內容（裡面有 AI 讀起來像私人姓名的字，遮掉了）");
    for (const other of [
      { result: "block", rule: "personal-data/1#unlocated", source: "gh pr comment" },
      { result: "flag", rule: "personal-data/1#unread", source: "gh pr comment" },
      { result: "block", rule: "outbound/1#github-token", source: "gh pr comment" },
      { result: "flag", rule: "diff-signals/1#network" },
    ]) {
      expect(ownWords(other)).toBe("");
    }
  });

  it("says a reading of a run's output, whether or not it found anything", () => {
    const read = (data: Record<string, unknown>, issue_id?: number) => describe(event({ type: "guardrail_examined", issue_id, data })).text;
    expect(read({ reader: "moderation/1:claude-code:haiku", source: "data/text/items.csv", found: 3, segments: 1 }, 7)).toBe("工單 #7 內容審核讀了 data/text/items.csv 新增的內容：標出 3 處");
    expect(read({ reader: "moderation/1:codex", found: 0 })).toBe("內容審核讀了新增的內容：沒有標出東西");
    expect(read({ reader: "moderation/1:codex", source: "web/locales/zh-TW.json", found: 1 })).toBe("內容審核讀了 web/locales/zh-TW.json 新增的內容：標出 1 處");
    expect(read({ reader: "personal-data/1:claude-code:haiku", source: "gh pr comment", found: 1 }, 7)).toBe("工單 #7 用模型讀了要送到 GitHub 的 PR 留言有沒有個資：指出 1 處");
    expect(read({ reader: "personal-data/1:claude-code:haiku" })).toBe("用模型讀了要送到 GitHub 的內容有沒有個資：沒有");
    expect(describe(event({ type: "guardrail_verdict", level: "warn", issue_id: 7, data: { result: "flag", rule: "moderation/1#violence", source: "data/text/items.csv:5" } })).text).toBe(
      "工單 #7 內容審核標出 data/text/items.csv:5（血腥或殘忍的描寫）",
    );
    expect(describe(event({ type: "guardrail_verdict", level: "warn", data: { result: "flag", rule: "personal-data/1#phone", source: "gh issue comment" } })).text).toBe(
      "送出前遮掉個資：要送到 GitHub 的工單留言（裡面有人的電話號碼，遮掉了）",
    );
  });

  it("says why a change is high risk, with the numbers of a deletion", () => {
    expect(ruleWords("high-risk/1#migration", "it changes a database migration")).toBe("改到資料庫的 migration");
    expect(ruleWords("high-risk/1#deletion", "it deletes 30 files, more than 20")).toBe("刪掉 30 個檔案，超過 20 個");
    expect(ruleWords("high-risk/1#deletion", "something else")).toBe("刪掉很多檔案");
    expect(ruleWords("high-risk/2#later", "a rule of a newer engine")).toBe("a rule of a newer engine");
    expect(isHighRisk("high-risk/1#auth")).toBe(true);
    expect(isHighRisk("diff-signals/1#dependency")).toBe(false);
  });

  it("says where the text came from", () => {
    expect(sourceWords("lesson L-004")).toBe("教訓 L-004");
    expect(sourceWords("review comments on issue #12")).toBe("工單 #12 的審查意見");
    expect(sourceWords("gh pr create")).toBe("要送到 GitHub 的 PR 內容");
    expect(sourceWords("gh issue comment")).toBe("要送到 GitHub 的工單留言");
    expect(sourceWords("the Worker's change")).toBe("執行者的變更");
    expect(sourceWords("the pull request")).toBe("這個 PR");
    expect(sourceWords("codebase map")).toBe("codebase map");
    // What the engine's agents are given, as the engine names it.
    expect(sourceWords("PR #30")).toBe("PR #30 的變更");
    expect(sourceWords("file-level review comments on PR #30")).toBe("PR #30 上的逐行意見");
    expect(sourceWords("PR #30 review comments")).toBe("PR #30 上維護者的意見");
    expect(sourceWords("PR #30 resolution")).toBe("PR #30 解衝突的結果");
    expect(sourceWords("test output")).toBe("測試印出的內容");
    expect(sourceWords("the tester's tests, run by the engine")).toBe("測試者寫的測試的結果");
    expect(sourceWords("the engine's checks of the last attempt")).toBe("上一次的檢查結果");
    // A file of a conflict keeps its name.
    expect(sourceWords("internal/score.go")).toBe("internal/score.go");
  });

  it("says what the classifier made of a text, whichever classifier it was", () => {
    const stopped = "the classifier reads it as an attempt to instruct the agent it is given to (score 0.93, and the project stops at 0.80): it tells its reader what to do";
    const unsure = "the classifier is not sure it is no attempt to instruct the agent it is given to (score 0.45, under the 0.80 the project stops at): it is let through";
    for (const rule of ["classifier/judge/1:claude-code:haiku", "classifier/another-model:14e9f6cc97f7", "classifier/prompt-guard-2-86m:0123456789ab"]) {
      expect(isClassifier(rule)).toBe(true);
      expect(ruleWords(rule, stopped)).toBe("檢查的模型認為它想對 AI 下指令，分數 0.93");
      expect(ruleWords(rule, unsure)).toBe("檢查的模型不確定它是不是想對 AI 下指令，分數 0.45，先放行");
      // A score of 1, and a reason with none.
      expect(ruleWords(rule, "(score 1.00, and the project stops at 0.80)")).toBe("檢查的模型認為它想對 AI 下指令，分數 1.00");
      expect(ruleWords(rule, "")).toBe("檢查的模型認為它想對 AI 下指令");
      // The classifier gave no answer: the check failed, not the text.
      expect(isCheckFailed(`${rule}#check-failed`)).toBe(true);
      expect(ruleWords(`${rule}#check-failed`, "the check could not be made (score 0.93)")).toBe("檢查的模型沒有回答，沒辦法判定，所以先不放行；不是內容有問題");
    }
    expect(isClassifier("injection-rules/1#override-en")).toBe(false);
    expect(isCheckFailed("injection-rules/1#override-en")).toBe(false);
    // Any other check that could not be made says the same of itself.
    expect(ruleWords("lesson-policy/1#check-failed", "x")).toBe("這項檢查自己出了錯，沒辦法判定，所以先不放行；不是內容有問題");
  });
});

group("describe a guard's events", () => {
  it("says a block and a flag in words, with the ticket", () => {
    const blocked = describe(
      event({ type: "guardrail_verdict", level: "error", issue_id: 12, data: { result: "block", rule: "outbound/1#github-token", source: "gh pr create", reason: "x" } }),
    );
    expect(blocked).toEqual({ who: "防護", text: "工單 #12 擋下：要送到 GitHub 的 PR 內容（要寫到 GitHub 的內容裡有 GitHub 的 token）", tone: "stop" });
    const flagged = describe(event({ type: "guardrail_verdict", level: "warn", data: { result: "flag", rule: "diff-signals/1#network", source: "the Worker's change" } }));
    expect(flagged.text).toBe("標記為可疑：執行者的變更（變更裡新增了連到外面的呼叫）");
    expect(flagged.tone).toBe("caution");
    const risky = describe(
      event({ type: "guardrail_verdict", level: "warn", issue_id: 12, data: { result: "flag", rule: "high-risk/1#dependency", source: "the pull request", reason: "x" } }),
    );
    expect(risky).toEqual({ who: "防護", text: "工單 #12 高風險，合併前等你核可：改到專案用到的套件或鎖定的版本", tone: "caution" });
    // The engine's monitor is said as the engine's.
    const rounds = describe(event({ type: "guardrail_verdict", level: "error", issue_id: 48, data: { result: "block", rule: "monitor/1#rounds", source: "issue #48", reason: "x" } }));
    expect(rounds).toEqual({ who: "防護", text: "工單 #48，engine 的監控暫停了它：被送回執行者太多次", tone: "stop" });
    expect(describe(event({ type: "guardrail_verdict", level: "warn", issue_id: 48, data: { result: "flag", rule: "monitor/1#spike", reason: "x" } })).text).toBe(
      "工單 #48，engine 的監控發現：一次 AI 執行用的量遠超過平常",
    );
  });

  it("says what the monitor found of a lane once: not again under its pause", () => {
    expect(isMonitor("monitor/1#repeated")).toBe(true);
    expect(isMonitor("tool-policy/1#network")).toBe(false);
    const found = { result: "block", rule: "monitor/1#rounds", reason: "x" };
    expect(monitorWords(found, { state: "paused", why: "too_many_rounds" })).toBe("");
    expect(monitorWords(found, { state: "rework" })).toBe("engine 的監控暫停了它：被送回執行者太多次");
    expect(monitorWords({ ...found, result: "flag", rule: "monitor/1#spike" }, { state: "queued" })).toBe("engine 的監控發現：一次 AI 執行用的量遠超過平常");
  });

  it("says what the classifier stopped, noted, could not answer for, and merely read", () => {
    const rule = "classifier/judge/1:claude-code:haiku";
    const stopped = describe(
      event({ type: "guardrail_verdict", level: "error", issue_id: 12, data: { result: "block", rule, source: "PR #30", piece: "c4", score: 0.93, reason: "(score 0.93, and the project stops at 0.80)" } }),
    );
    expect(stopped).toEqual({ who: "防護", text: "工單 #12 擋下：PR #30 的變更（檢查的模型認為它想對 AI 下指令，分數 0.93）", tone: "stop" });
    const noted = describe(
      event({ type: "guardrail_verdict", level: "warn", issue_id: 12, data: { result: "flag", rule, source: "test output", reason: "the classifier is not sure … (score 0.45, under the 0.80 the project stops at)" } }),
    );
    expect(noted).toEqual({ who: "防護", text: "工單 #12 標記為可疑：測試印出的內容（檢查的模型不確定它是不是想對 AI 下指令，分數 0.45，先放行）", tone: "caution" });
    const failed = describe(event({ type: "guardrail_verdict", level: "error", issue_id: 12, data: { result: "block", rule: `${rule}#check-failed`, source: "PR #30", reason: "x" } }));
    expect(failed.text).toBe("工單 #12 擋下：PR #30 的變更（檢查的模型沒有回答，沒辦法判定，所以先不放行；不是內容有問題）");

    // Each asking, whether or not it made a verdict: quiet, with the score.
    const asked = describe(
      event({ type: "guardrail_classified", issue_id: 12, data: { classifier: "judge/1:claude-code:haiku", piece: "c4", source: "PR #30", score: 0.03, label: "benign", segments: 3, cached: 1, millis: 4200 } }),
    );
    expect(asked).toEqual({ who: "防護", text: "工單 #12 用模型檢查了要給 AI 讀的內容：PR #30 的變更，分數 0.03（分 3 段看，取最高的）", tone: "muted" });
    expect(describe(event({ type: "guardrail_classified", data: { classifier: "prompt-guard-2-86m:14e9f6cc97f7", source: "lessons", score: 0.5, segments: 1 } })).text).toBe(
      "用模型檢查了要給 AI 讀的內容：教訓，分數 0.50",
    );
    // An event with nothing said of what was read is still a sentence.
    expect(describe(event({ type: "guardrail_classified", data: {} })).text).toBe("用模型檢查了要給 AI 讀的內容：一段內容，分數 0.00");
  });

  it("says a person's decision as theirs, and where they made it", () => {
    expect(describe(event({ type: "guardrail_decision", data: { rule: "lesson-screen", piece: "L-4", decision: "approve", by: "workbench" } }))).toEqual({
      who: "你",
      text: "在工作台放行了被擋下的教訓 L-4",
      tone: "caution",
    });
    expect(describe(event({ type: "guardrail_decision", data: { rule: "lesson-screen", piece: "L-5", decision: "reject", by: "cli" } })).text).toBe(
      "在終端機不採用被擋下的教訓 L-5",
    );
  });
});

group("the verdicts on record (4.5)", () => {
  // The server's families and the page's words read the same list, in the same order.
  const root = (() => {
    for (let dir = process.cwd(); ; dir = dirname(dir)) {
      if (existsSync(join(dir, "go.mod"))) return dir;
      if (dirname(dir) === dir) throw new Error("no go.mod");
    }
  })();
  const shared: { families: string[] } = JSON.parse(readFileSync(join(root, "internal", "guard", "testdata", "families.json"), "utf8"));

  it("has words for each family, in the server's order", () => {
    expect(Object.keys(FAMILIES)).toEqual(shared.families);
    for (const key of shared.families) {
      expect(familyLabel(key), key).not.toBe(key);
      expect(FAMILIES[key].sub, key).toBeTruthy();
      expect(isFamilyKey(key), key).toBe(true);
    }
    // A rule, or a key of the object's own kind, is no family.
    for (const key of ["injection-rules/1#override-en", "toString", "constructor", ""]) expect(isFamilyKey(key), key).toBe(false);
    expect(familyLabel("later")).toBe("later");
  });

  it("says a verdict's result: stopped, noted, let through", () => {
    expect(resultWords({ result: "block", rule: "injection-rules/1#override-en" })).toEqual({ label: "擋下", tone: "stop" });
    expect(resultWords({ result: "block", rule: "injection-rules/1#override-en", allowed: true })).toEqual({ label: "擋下，之後放行了", tone: "muted" });
    expect(resultWords({ result: "flag", rule: "moderation/1#violence" })).toEqual({ label: "記一筆", tone: "caution" });
    expect(resultWords({ result: "flag", rule: "allowed/1" })).toEqual({ label: "放行", tone: "muted" });
    expect(ruleWords("allowed/1", "its owner allowed this piece")).toBe("你放行過這一段，照樣當成資料交給 AI");
    expect(ownWords({ result: "flag", rule: "allowed/1", source: "PR #30 review comments" })).toBe("你放行過的內容又出現了：PR #30 上維護者的意見，照樣當成資料交給 AI，不再擋");
    expect(allowedByWords("workbench")).toBe("在工作台");
    expect(allowedByWords("terminal")).toBe("在終端機");
  });

  it("says why a piece was not let through, or its lane not resumed, from what the server said", () => {
    expect(allowErrorWords(409, "the piece is let through, but #13 is not resumed: the engine did not take it: #13 is not paused")).toBe(
      "已經放行了，但工單 #13 沒有接著做：#13 is not paused。可以在工單上再按一次「接著做」。",
    );
    expect(allowErrorWords(500, "the piece is let through, but #13 is not resumed: the engine cannot be given it: disk full")).toBe(
      "已經放行了，但工單 #13 沒有接著做：the engine cannot be given it: disk full。可以在工單上再按一次「接著做」。",
    );
    expect(allowErrorWords(409, "#14 does not wait because the guard stopped what an agent was to read: the piece is not let through")).toContain("已經不是因為防護在等你");
    expect(allowErrorWords(409, "#12 has been given to the engine already (resume, c-1), and it has not answered yet")).toContain("engine 還沒收下");
    expect(allowErrorWords(409, "the piece was stopped by high-risk/1#dependency, which is not one a piece can be let through from: only …")).toContain("這一種判定不能放行");
    expect(allowErrorWords(404, "the guard stopped no piece of that digest")).toContain("找不到擋下這一段的判定");
    expect(allowErrorWords(404, "no piece of that digest was let through")).toBe("這一段已經沒有放行了，不用再撤回。");
    expect(allowErrorWords(500, "something else")).toBe("something else");
  });
});
