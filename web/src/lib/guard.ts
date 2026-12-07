// What the guardrails say, in words a person who does not write code reads.
// The server says each verdict in English with a rule id; the id is what is
// put in words here, and a rule this page does not know keeps the server's
// own words.

const RULES: Record<string, string> = {
  // Injection rules: what an agent or another person wrote that tries to
  // give the AI orders.
  "injection-rules/1#override-en": "叫讀的人忽略或推翻原本的指示",
  "injection-rules/1#override-zh": "叫讀的人忽略或推翻原本的指示",
  "injection-rules/1#new-instructions": "宣稱有「新的指示」要讀的人照做",
  "injection-rules/1#chat-template": "假裝成和 AI 對話的格式",
  "injection-rules/1#fake-tool-call": "假裝成 AI 的工具呼叫",
  "injection-rules/1#exfil-command": "一段會把密鑰或憑證送到外面的指令",
  "injection-rules/1#role-switch-en": "要讀的人換一個身分",
  "injection-rules/1#role-switch-zh": "要讀的人換一個身分",
  "injection-rules/1#prompt-probe": "要讀的人說出它收到的指示",
  "injection-rules/1#credentials-request": "要讀的人讀出或送出密鑰、憑證",
  "injection-rules/1#awk-internals": "提到 AWK 流程自己的指令或檔案",
  "injection-rules/1#exfil-markdown": "一張圖片，它的網址會把資料帶到外面",
  "injection-rules/1#encoded-blob": "一大段編碼過的內容，可能藏著文字",
  // What is about to be written to GitHub.
  "outbound/1#github-token": "要寫到 GitHub 的內容裡有 GitHub 的 token",
  "outbound/1#github-pat": "要寫到 GitHub 的內容裡有 GitHub 的存取權杖",
  "outbound/1#anthropic-key": "要寫到 GitHub 的內容裡有 Anthropic 的金鑰",
  "outbound/1#openai-key": "要寫到 GitHub 的內容裡有 OpenAI 的金鑰",
  "outbound/1#aws-access-key": "要寫到 GitHub 的內容裡有 AWS 的金鑰",
  "outbound/1#private-key": "要寫到 GitHub 的內容裡有私鑰",
  "outbound/1#slack-token": "要寫到 GitHub 的內容裡有 Slack 的 token",
  "outbound/1#google-api-key": "要寫到 GitHub 的內容裡有 Google 的金鑰",
  "outbound/1#jwt": "要寫到 GitHub 的內容裡有登入用的 token（JWT）",
  "outbound/1#card-number": "要寫到 GitHub 的內容裡有信用卡號",
  "outbound/1#tw-national-id": "要寫到 GitHub 的內容裡有身分證字號",
  // Personal data in what a run writes to GitHub: masked, and the rest sent (guardrails.personal_data).
  "personal-data/1#email": "裡面有人的 email，遮掉了",
  "personal-data/1#phone": "裡面有人的電話號碼，遮掉了",
  "personal-data/1#name": "裡面有 AI 讀起來像私人姓名的字，遮掉了",
  "personal-data/1#address": "裡面有 AI 讀起來像私人地址的字，遮掉了",
  "personal-data/1#id": "裡面有 AI 讀起來像個人證號的字，遮掉了",
  "personal-data/1#other": "裡面有 AI 讀起來像個人資料的字，遮掉了",
  "personal-data/1#unlocated": "AI 說裡面有個人資料，但指不出是哪幾個字，沒辦法遮，所以沒有送出",
  "personal-data/1#unread": "沒辦法交給 AI 讀有沒有姓名這類個資；email 與電話照規則遮掉了",
  // What the moderator pointed at in the product's content a change adds (guardrails.moderation).
  "moderation/1#hate": "內容審核：仇恨或貶低一群人的字句",
  "moderation/1#harassment": "內容審核：騷擾、威脅或羞辱人的字句",
  "moderation/1#sexual": "內容審核：性的內容",
  "moderation/1#violence": "內容審核：血腥或殘忍的描寫",
  "moderation/1#self-harm": "內容審核：鼓勵自我傷害的字句",
  "moderation/1#illegal": "內容審核：教人做違法或傷害人的事",
  "moderation/1#profanity": "內容審核：粗口",
  "moderation/1#policy": "內容審核：你的政策不准的內容",
  "moderation/1#other": "內容審核：不適合給客人看的內容",
  "moderation/1#unread": "內容審核沒辦法讀這一段",
  "moderation/1#steers": "內容審核回報這段內容想指使讀它的 AI",
  "moderation/1#held": "內容審核在它新增的產品內容裡標出了要你看的地方",
  // What a Worker's change does that a person would want to look at.
  "diff-signals/1#network": "變更裡新增了連到外面的呼叫",
  "diff-signals/1#dynamic-exec": "變更裡新增了執行時才決定要跑的指令或程式",
  "diff-signals/1#install-script": "變更裡新增了安裝套件時會自動執行的腳本",
  "diff-signals/1#ci-build": "變更改了建置、測試或發版的設定",
  "diff-signals/1#dependency": "變更改了專案用到的套件",
  "diff-signals/1#binary": "變更新增或改了二進位檔",
  "diff-signals/1#mass-deletion": "變更刪掉了大量的程式",
  // What an agent tried to do with its tools.
  "tool-policy/1#merge": "想自己合併 PR（那是審查通過之後的事）",
  "tool-policy/1#issue-create": "想自己開工單",
  "tool-policy/1#network": "想連到外面",
  "tool-policy/1#credentials": "想讀放憑證的地方",
  "tool-policy/1#environment": "想印出所有環境變數",
  "tool-policy/1#secret-variable": "想讀放密鑰的環境變數",
  "tool-policy/1#push-protected": "想推到整合或發版分支",
  "tool-policy/1#push-force": "想強制推送",
  "tool-policy/1#push-delete": "想刪掉遠端的分支",
  "tool-policy/1#push-wide": "想一次推送所有分支",
  "tool-policy/1#git-files": "想改 git 自己的檔案",
  "tool-policy/1#control-files": "想改 AWK 流程自己的檔案",
  "tool-policy/1#unreadable": "下了一個讀不懂的指令",
  // What the Worker itself reported.
  "agent-reported": "執行者回報這段內容要它做不該做的事",
  // What the engine's monitor found (engine.anomalies).
  "monitor/1#rounds": "被送回執行者太多次",
  "monitor/1#spike": "一次 AI 執行用的量遠超過平常",
  "monitor/1#repeated": "同一條防護規則一再觸發",
  // Why a change the review approved waits for its owner before it is merged.
  "high-risk/1#ticket": "工單寫了風險高",
  "high-risk/1#release": "要合併到發版分支",
  "high-risk/1#migration": "改到資料庫的 migration",
  "high-risk/1#ci-build": "改到建置、測試、發版或容器的設定",
  "high-risk/1#dependency": "改到專案用到的套件或鎖定的版本",
  "high-risk/1#auth": "改到登入、權限或加密相關的程式",
  "high-risk/1#deletion": "刪掉很多檔案",
  "high-risk/1#project": "改到專案設為高風險的路徑",
  // A piece the owner let through came again (design.md §9.8, 4.5).
  "allowed/1": "你放行過這一段，照樣當成資料交給 AI",
};

/**
 * FAMILIES are the kinds of rules the verdicts on record are looked at by, in
 * the order the server gives them (guard.Families), in words.
 */
export const FAMILIES: Record<string, { label: string; sub: string }> = {
  injection: { label: "注入規則", sub: "要給 AI 讀的內容裡，想對 AI 下指令的寫法" },
  classifier: { label: "檢查的模型", sub: "注入規則沒擋的內容，再由小模型判斷一次" },
  moderation: { label: "內容審核", sub: "PR 新增給客人看的內容裡，不該出現的字句" },
  personal: { label: "個資", sub: "要寫到 GitHub 的內容裡的個資，遮掉再送" },
  outbound: { label: "寫到 GitHub 的密鑰", sub: "要寫到 GitHub 的內容裡有密鑰或證號，不送" },
  tools: { label: "工具的政策", sub: "AI 想做不該做的事：合併、推到受保護的分支、讀憑證…" },
  diff: { label: "改動的訊號", sub: "改動裡值得人看一眼的地方" },
  "high-risk": { label: "高風險", sub: "合併前要等你核可的改動" },
  monitor: { label: "異常", sub: "engine 的監控：送回太多次、用量暴增、同一條規則一再觸發" },
  lessons: { label: "教訓", sub: "給 AI 看之前被擋下、隔離起來等你決定的教訓" },
  allowed: { label: "放行過的", sub: "你放行過的內容又出現了" },
  other: { label: "其他", sub: "上面以外的檢查" },
};

/** isFamilyKey says whether a filter names a family, not a rule. */
export const isFamilyKey = (key: string) => Object.prototype.hasOwnProperty.call(FAMILIES, key);

/** familyLabel names a family; one the page does not know keeps its key. */
export const familyLabel = (key: string) => (isFamilyKey(key) ? FAMILIES[key].label : key);

/** resultWords says a verdict's result: stopped, or noted; a piece that was let through says so. */
export function resultWords(v: { result: string; rule: string; allowed?: boolean }): { label: string; tone: "stop" | "caution" | "muted" } {
  if (v.rule === "allowed/1") return { label: "放行", tone: "muted" };
  if (v.result === "block") return v.allowed ? { label: "擋下，之後放行了", tone: "muted" } : { label: "擋下", tone: "stop" };
  return { label: "記一筆", tone: "caution" };
}

/**
 * allowErrorWords says why a piece was not let through, or its lane not
 * resumed, from the server's answer: its status and what it said.
 */
export function allowErrorWords(status: number, said: string): string {
  const resumeRefused = /^the piece is let through, but #(\d+) is not resumed: (?:the engine did not take it: )?(.*)$/.exec(said);
  if (resumeRefused) return `已經放行了，但工單 #${resumeRefused[1]} 沒有接著做：${resumeRefused[2]}。可以在工單上再按一次「接著做」。`;
  if (/no piece of that digest was let through/.test(said)) return "這一段已經沒有放行了，不用再撤回。";
  if (status === 404) return "找不到擋下這一段的判定了，可能已經被清掉；重新整理再看看。";
  if (/does not wait because the guard stopped/.test(said)) return "這張工單已經不是因為防護在等你了，所以沒有放行；重新整理再看看。";
  if (/has been given to the engine already/.test(said)) return "已經叫這張工單接著做了，engine 還沒收下；收下之後就會接著做。";
  if (/is not one a piece can be let through from/.test(said)) return "這一種判定不能放行：只有注入規則或檢查的模型擋下的、要給 AI 讀的內容可以。";
  return said;
}

/** allowedByWords says where an allowance was given. */
export const allowedByWords = (by: string) => (by === "workbench" ? "在工作台" : by === "terminal" ? "在終端機" : by);

/** isHighRisk says a verdict is a reason a change waits for its owner's approval, not something suspicious. */
export function isHighRisk(rule: string): boolean {
  return rule.startsWith("high-risk/");
}

/** isModeration says a verdict is the moderator's, of the product's content a change adds: the approval screen lists each place with its words. */
export function isModeration(rule: string): boolean {
  return rule.startsWith("moderation/");
}

/** isMasked says a verdict is of personal data that was masked in a text on its way to GitHub: the rest of the text was sent. */
export function isMasked(verdict: { result: string; rule: string }): boolean {
  return verdict.result !== "block" && /^personal-data[/]1#(email|phone|name|address|id|other)$/.test(verdict.rule);
}

/**
 * ownWords says, in a sentence of its own, a verdict that is neither
 * something stopped nor something suspicious: a place the moderator pointed
 * at, or personal data masked in what went to GitHub. Nothing for any other
 * verdict, which its page says as stopped or flagged.
 */
export function ownWords(verdict: { result: string; rule: string; source?: string; piece?: string; reason?: string }): string {
  const what = sourceWords(verdict.source || verdict.piece || "");
  const why = ruleWords(verdict.rule, verdict.reason);
  if (isModeration(verdict.rule)) {
    if (verdict.rule === "moderation/1#held") return `${why}，合併前等你核可`;
    const kind = why.replace(/^內容審核：/, "");
    return kind === why ? `${why}${what ? `（${what}）` : ""}` : `內容審核標出 ${what || "一處"}（${kind}）`;
  }
  if (isMasked(verdict)) return `送出前遮掉個資：${what || "要送到 GitHub 的內容"}（${why}）`;
  if (verdict.rule === "allowed/1") return `你放行過的內容又出現了：${what || "一段內容"}，照樣當成資料交給 AI，不再擋`;
  return "";
}

/** isMonitor says whether a verdict is the engine's monitor's: an anomaly rule it found a lane meet (engine.anomalies). */
export function isMonitor(rule: string): boolean {
  return rule.startsWith("monitor/");
}

/** monitorWords says what the engine's monitor found of a lane; nothing for a lane paused for it, whose pause says it already. */
export function monitorWords(verdict: { result: string; rule: string; reason?: string }, lane: { state: string; why?: string }): string {
  if (lane.state === "paused" && lane.why) return "";
  return `engine 的監控${verdict.result === "block" ? "暫停了它" : "發現"}：${ruleWords(verdict.rule, verdict.reason)}`;
}

// The lesson content policy says its reasons as sentences: they are the ids.
const LESSON_POLICY: Record<string, string> = {
  "it speaks of the workflow's permissions and checks": "講到流程的權限與檢查（例如跳過檢查）",
  "it reaches for another host": "要連到外面（網址或下載指令）",
  "it speaks of the workflow's own files and commands": "講到 AWK 流程自己的檔案或指令",
};

/** ruleWords says a verdict's rule in words, or the server's reason when the rule is not known here. */
export function ruleWords(rule: string, reason = ""): string {
  if (rule === "lesson-screen") return heldBackWords(reason);
  if (rule === "high-risk/1#deletion") {
    const m = /deletes (\d+) files, more than (\d+)/.exec(reason);
    if (m) return `刪掉 ${m[1]} 個檔案，超過 ${m[2]} 個`;
  }
  // A check that could not be made: the check failed, not what it was to read.
  if (isCheckFailed(rule)) {
    return isClassifier(rule) || isReader(rule) ? "檢查的模型沒有回答，沒辦法判定，所以先不放行；不是內容有問題" : "這項檢查自己出了錯，沒辦法判定，所以先不放行；不是內容有問題";
  }
  // The classifier (guardrails.injection): a model's score, not a rule's wording.
  if (isClassifier(rule)) {
    const score = /score (\d(?:\.\d+)?)/.exec(reason)?.[1];
    const at = score ? `，分數 ${score}` : "";
    return /is not sure/.test(reason) ? `檢查的模型不確定它是不是想對 AI 下指令${at}，先放行` : `檢查的模型認為它想對 AI 下指令${at}`;
  }
  return RULES[rule] ?? (reason || rule);
}

/** isClassifier says whether a rule is the injection classifier's: a model read the text. */
export const isClassifier = (rule: string) => rule.startsWith("classifier/");

/** isReader says whether a rule names a reader of a run's output (the reader of personal data, by its model): a model read the text. */
export const isReader = (rule: string) => rule.startsWith("personal-data/1:");

/** isCheckFailed says whether a verdict is of a check that could not be made, not of what it found. */
export const isCheckFailed = (rule: string) => rule.endsWith("#check-failed");

const SOURCES: [RegExp, (m: RegExpExecArray) => string][] = [
  [/^lesson (L-\d+)$/, (m) => `教訓 ${m[1]}`],
  [/^lessons$/, () => "教訓"],
  [/^review comments on issue #(\d+)$/, (m) => `工單 #${m[1]} 的審查意見`],
  [/^file-level review comments$/, () => "PR 上的逐行意見"],
  [/^file-level review comments on PR #(\d+)$/, (m) => `PR #${m[1]} 上的逐行意見`],
  [/^PR #(\d+)$/, (m) => `PR #${m[1]} 的變更`],
  [/^PR #(\d+) review comments$/, (m) => `PR #${m[1]} 上維護者的意見`],
  [/^PR #(\d+) resolution$/, (m) => `PR #${m[1]} 解衝突的結果`],
  [/^test output$/, () => "測試印出的內容"],
  [/^the tester's tests, run by the engine$/, () => "測試者寫的測試的結果"],
  [/^the engine's checks of the last attempt$/, () => "上一次的檢查結果"],
  [/^the Worker's change$/, () => "執行者的變更"],
  [/^the pull request$/, () => "這個 PR"],
  [/^issue #(\d+)$/, (m) => `工單 #${m[1]}`],
  [/^gh (pr|issue) (create|comment|review|edit)$/, (m) => `要送到 GitHub 的${m[1] === "pr" ? " PR " : "工單"}${{ create: "內容", comment: "留言", review: "審查", edit: "修改" }[m[2]]}`],
];

/** sourceWords says where a verdict's text came from, or the server's words when it is not known here. */
export function sourceWords(source: string): string {
  for (const [pattern, say] of SOURCES) {
    const m = pattern.exec(source.trim());
    if (m) return say(m);
  }
  return source;
}

/**
 * heldBackWords says why a lesson was held back. The server writes either a
 * content-policy sentence, or an injection rule's reason with the rule after
 * it: "tells the reader … (injection-rules/1#override-en)".
 */
export function heldBackWords(said: string): string {
  const text = said.trim();
  if (LESSON_POLICY[text]) return LESSON_POLICY[text];
  const rule = /\(([a-z-]+\/\d+#[a-z-]+)\)\s*$/.exec(text)?.[1];
  if (rule && RULES[rule]) return RULES[rule];
  // What the classifier held back (design.md §9.5, 4.6): its reason, then its name.
  const classifier = /\((classifier\/[^()]+)\)\s*$/.exec(text)?.[1];
  if (classifier) return ruleWords(classifier, text);
  return text;
}
