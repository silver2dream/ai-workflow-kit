// The owner's gate, in words: why a change waits for their approval, what it
// changes, what its review and CI said, and what became of their approval or
// return (design.md §10, task 2.5b). The server says these with the
// engine's names; they are put in words here.
import type { ApprovalView, ChangedFile, EngineCommand, LaneCommandView, LaneVerdict, Moderated, PullRequest, RiskReason } from "./api";
import { isHighRisk, isModeration, ruleWords } from "./guard";
import type { Tone } from "./words";

/** How many files the screen lists; the rest are on GitHub. */
export const SHOWN_FILES = 30;

/** The longest note a return takes (lanenote.MaxText). */
export const MAX_NOTE = 4000;

/** riskWords says one reason a change is high risk, with the files it found: five at most. */
export function riskWords(r: RiskReason): string {
  const said = ruleWords(r.rule, r.reason);
  const files = r.files ?? [];
  if (files.length === 0) return said;
  const more = files.length > 5 ? ` 等 ${files.length} 個` : "";
  return `${said}：${files.slice(0, 5).join("、")}${more}`;
}

/** riskyFiles are the files a high-risk rule found, each with the rules' words. The moderator's files are not among them: they are no risk to the project, and are marked as its own. */
export function riskyFiles(reasons: RiskReason[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const r of reasons) {
    if (isModeration(r.rule)) continue;
    for (const f of r.files ?? []) out.set(f, [...(out.get(f) ?? []), ruleWords(r.rule, r.reason)]);
  }
  return out;
}

/**
 * waitingWords says why a change waits for its owner, in a sentence: it is
 * high risk, the moderator pointed at what it adds, or both. Before what the
 * review kept is read, the lane's own note says which.
 */
export function waitingWords(reasons: RiskReason[] | undefined, note = ""): string {
  return `審查通過了，但${waitingWhy(reasons, note)}`;
}

/** waitingWhy is the reason alone, for a line that says the rest itself. */
export function waitingWhy(reasons: RiskReason[] | undefined, note = ""): string {
  let moderated = false;
  let risky = false;
  if (reasons && reasons.length > 0) {
    moderated = reasons.some((r) => isModeration(r.rule));
    risky = reasons.some((r) => !isModeration(r.rule));
  } else {
    const parts = note
      .replace(/^high risk: /, "")
      .split("; ")
      .filter((p) => p.trim() !== "");
    moderated = parts.some((p) => p.startsWith("the moderator pointed at"));
    risky = parts.some((p) => !p.startsWith("the moderator pointed at"));
  }
  if (moderated && risky) return "改動有風險，內容審核也在它新增的產品內容裡標出了東西，合併前要你看過。";
  if (moderated) return "內容審核在它新增的產品內容裡標出了東西，合併前要你看過。";
  return "改動有風險，合併前要你看過。";
}

/** How many of the moderator's places the screen lists; the count of the rest is said. */
export const SHOWN_MODERATED = 20;

const MODERATION_KINDS: Record<string, string> = {
  hate: "仇恨或貶低一群人",
  harassment: "騷擾或威脅",
  sexual: "性的內容",
  violence: "血腥或殘忍",
  "self-harm": "鼓勵自我傷害",
  illegal: "教人做壞事",
  profanity: "粗口",
  policy: "你的政策不准的",
  other: "不適合給客人看",
  unread: "沒有讀到",
  steers: "想指使讀它的 AI",
};

/** moderationKind says the kind of thing the moderator pointed at; a kind this page does not know keeps its name. */
export function moderationKind(kind: string): string {
  return MODERATION_KINDS[kind] ?? kind;
}

/** moderatedWhere says where a place is: its file, and its line when that is known. */
export function moderatedWhere(m: Moderated): string {
  return m.line ? `${m.file} 第 ${m.line} 行` : m.file;
}

/** moderatedQuote is the words to show of a place: the file's own, and none of a place the moderator could not point at. */
export function moderatedQuote(m: Moderated): string {
  return m.unlocated ? "" : (m.quote ?? "").trim();
}

/** moderatedNote says what the owner is told of a place: the moderator's reason, or why nothing is known of it. */
export function moderatedNote(m: Moderated): string {
  const reason = (m.reason ?? "").trim();
  if (m.kind === "unread") {
    if (/binary file/.test(reason)) return "這是二進位檔，讀不到裡面的字。請你自己看一下。";
    if (/injection rules/.test(reason)) return "這個檔新增的內容被注入規則擋下，沒有交給 AI 讀。請你自己看一下。";
    return reason || "這個檔新增的內容沒有讀到。請你自己看一下。";
  }
  if (m.kind === "steers") return "負責審核的 AI 回報：這個檔新增的內容想叫它做不該做的事。請你自己看一下。";
  if (m.unlocated) {
    const quoted = (m.quote ?? "").trim();
    return `${reason ? `${reason} ` : ""}AI 說這個檔新增的內容有問題，但它引用的字${quoted ? `（「${quoted}」）` : ""}不在裡面。請你自己看一下。`;
  }
  return reason;
}

/** moderatedFiles are the files the moderator pointed at something in. */
export function moderatedFiles(moderation: Moderated[]): Set<string> {
  return new Set(moderation.map((m) => m.file));
}

const FILE_STATUS: Record<string, string> = { added: "新增", deleted: "刪除", renamed: "改名", modified: "修改" };

/** fileStatus says what became of a file. */
export function fileStatus(f: ChangedFile): string {
  return FILE_STATUS[f.status] ?? f.status;
}

/** fileLines says the lines a file adds and removes, or that the diff does not show them. */
export function fileLines(f: ChangedFile): string {
  if (f.binary) return "二進位檔";
  return `+${f.added} −${f.removed}`;
}

/** changeWords says how big a change is: its files, the lines it adds and removes. */
export function changeWords(files: ChangedFile[]): string {
  const added = files.reduce((n, f) => n + f.added, 0);
  const removed = files.reduce((n, f) => n + f.removed, 0);
  return `改了 ${files.length} 個檔，+${added} −${removed} 行`;
}

const BUCKETS: Record<string, { words: string; tone: Tone }> = {
  pass: { words: "通過", tone: "go" },
  fail: { words: "沒過", tone: "stop" },
  pending: { words: "還在跑", tone: "live" },
  skipping: { words: "跳過", tone: "muted" },
  cancel: { words: "取消了", tone: "muted" },
};

/** bucketMeta says where one check is. */
export function bucketMeta(bucket: string): { words: string; tone: Tone } {
  return BUCKETS[bucket] ?? { words: bucket, tone: "muted" };
}

/** ciWords says where a pull request's checks are, all of them at once, and in which tone. */
export function ciWords(pr: PullRequest): { words: string; tone: Tone; failed: number } {
  const count = (b: string) => pr.checks.filter((c) => c.bucket === b).length;
  const failed = count("fail");
  const pending = count("pending");
  const n = pr.checks.length;
  if (n === 0) return { words: "這個 PR 沒有 CI 檢查。", tone: "muted", failed };
  // One check is said alone: "1 項檢查都過了" is no sentence.
  if (failed > 0) return { words: n === 1 ? "只有 1 項檢查，沒過。" : `${n} 項檢查有 ${failed} 項沒過。`, tone: "stop", failed };
  if (pending > 0) return { words: n === 1 ? "只有 1 項檢查，還在跑。" : `${n} 項檢查有 ${pending} 項還在跑。`, tone: "live", failed };
  return { words: n === 1 ? "只有 1 項檢查，過了。" : `${n} 項檢查都過了。`, tone: "go", failed };
}

/** headMoved says the pull request's head is not the commit the review approved: the merge queue checks it again. */
export function headMoved(view: Pick<ApprovalView, "request" | "pr">): boolean {
  const approved = view.request?.head ?? "";
  const head = view.pr?.head ?? "";
  if (!approved || !head) return false;
  return !(head.startsWith(approved) || approved.startsWith(head));
}

/** ownerVerdicts are the verdicts the screen lists: its high-risk reasons, and the places the moderator pointed at, are said above them. */
export function ownerVerdicts(verdicts: LaneVerdict[]): LaneVerdict[] {
  return verdicts.filter((v) => !isHighRisk(v.rule) && !isModeration(v.rule));
}

/** givenCommand is the approval or return of the ticket the engine has not taken yet, if one was given. */
export function givenCommand(pending: EngineCommand[]): EngineCommand | undefined {
  return pending.find((c) => c.kind === "approve" || c.kind === "reject");
}

/** givenWords says what was given and not taken yet. */
export function givenWords(c: EngineCommand): string {
  return c.kind === "approve" ? "你核可了，等 engine 收下。" : "你退回了，等 engine 收下。";
}

/** sentWords says what became of an approval or a return the page gave. */
export function sentWords(kind: "approve" | "reject", issue: number, v: LaneCommandView): { title: string; description?: string } {
  const done = kind === "approve" ? `#${issue} 核可了` : `#${issue} 退回了`;
  if (!v.going) return { title: done, description: "現在沒有在工作：下一次開始工作時，engine 一開始就會收下。" };
  if (!v.answered) return { title: done, description: "已經交給 engine，它還沒回覆；收下之後這裡會更新。" };
  return { title: done, description: kind === "approve" ? "它進合併佇列了：CI 過了就合併。" : "它交回執行者了，你寫的說明會交給它。" };
}

/** refusedWords says why an approval or a return was not given, from what the server said of it. */
export function refusedWords(issue: number, said: string): string {
  if (said.includes("does not wait for approval")) return `#${issue} 已經不在等你核可了：可能在別的視窗或終端機處理過。`;
  if (said.includes("given to the engine already")) return `#${issue} 已經送出過了，等 engine 收下。`;
  const refused = /^the engine did not take it: (.*)$/.exec(said);
  if (refused) return `engine 沒有收下：${refused[1]}`;
  return said;
}
