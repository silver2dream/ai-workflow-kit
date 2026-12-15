// What each check of `awkit doctor` found, said in the page's words
// (docs/developer/specs/setup-checks). The server gives each check's code,
// what it found and the facts (internal/healthcheck); the terminal's English
// message is not shown. What a tool said in its own words (docker, git, the
// configuration) is shown as it said it.
import type { Check } from "@/lib/api";
import { AGENT_ROLES } from "@/lib/calls";

/** The facts a finding is said with, as the server gives them. */
export type Facts = Record<string, unknown>;

/** What the person does about a finding. */
export type Fix =
  /** The page builds the agent image. */
  | { kind: "build-image" }
  /** The page checks again: the person did something outside it. */
  | { kind: "recheck" }
  /** Another page of the workbench does it. */
  | { kind: "page"; page: "connect" | "settings" | "plans"; label: string }
  /** A site to get a program from. */
  | { kind: "link"; href: string; label: string }
  /** Only a terminal does it: the command, and why the page cannot. */
  | { kind: "terminal"; command: string; why: string };

/** A finding in the page's words. */
export interface Said {
  /** What was found, and what it means for the work. */
  text: string;
  /** What else is worth knowing: another way out, and what it costs. */
  note?: string;
  /** The things it names: the paths that have changes, the providers. */
  list?: string[];
  /** What a tool said, as it said it. */
  original?: string;
  fix?: Fix;
}

/** The checks, by their codes. */
export const CHECK_TITLES: Record<string, string> = {
  "gh-cli": "GitHub CLI（gh）",
  "gh-auth": "gh 的登入",
  "claude-cli": "Claude Code",
  "implementer-cli": "執行者用的程式",
  config: "設定檔",
  "repo-paths": "repo 的資料夾",
  "agent-image": "執行環境",
  "container-runtime": "跑容器的 runc",
  "agent-logins": "借給執行環境的登入",
  classifier: "防注入的判讀",
  providers: "其他廠商的模型",
  "agy-cli": "agy",
  "git-remote": "GitHub 的 remote",
  "integration-branch": "整合分支",
  "github-repo": "GitHub 上的 repository",
  "write-access": "寫入權限",
  "git-status": "還沒 commit 的變更",
  "stop-marker": "停止標記",
  lock: "工作的鎖",
  layout: "專案檔案的位置",
  "loop-count": "上一輪的輪數",
  attempts: "工單試過的次數",
  "label-needs-human-review": "等你看的工單",
  "label-review-failed": "審查沒過的工單",
  "label-worker-failed": "執行者失敗的工單",
  "label-in-progress": "標著進行中的工單",
  "deprecated-file": "不再使用的檔案",
  "temp-tickets": "暫存的工單檔",
  "session-files": "舊的工作階段紀錄",
  "orphan-tmp": "沒清掉的暫存檔",
  "config-version": "設定檔的版本",
  "jittest-calibration": "為改動寫的測試",
};

const text = (v: unknown) => (typeof v === "string" ? v : v == null ? "" : String(v));
const num = (v: unknown) => (typeof v === "number" ? v : Number(v) || 0);
const strings = (v: unknown) => (Array.isArray(v) ? v.map(text) : []);

/** USERS name the roles a check says use a backend or a provider. */
const USERS: Record<string, string> = { ...AGENT_ROLES, council: "議會" };
const users = (v: unknown) => strings(v).map((u) => USERS[u] ?? u).join("、");

const BACKENDS: Record<string, string> = { codex: "Codex", "claude-code": "Claude Code", agy: "agy", claude: "Claude Code" };
const backendName = (v: unknown) => BACKENDS[text(v)] ?? text(v);

const SETTINGS: Fix = { kind: "page", page: "settings", label: "到設定頁" };
const CONNECT: Fix = { kind: "page", page: "connect", label: "連上 GitHub" };
const UPGRADE: Fix = { kind: "terminal", command: "awkit upgrade", why: "它會改專案裡的檔案，在終端機跑，先加 --dry-run 看每一步。" };

/** minutesWords says a number of minutes: "3 小時 5 分". */
function minutesWords(m: number): string {
  if (m < 60) return `${m} 分鐘`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} 小時 ${m % 60} 分` : `${h} 小時`;
}

const issueList = (v: unknown) => (Array.isArray(v) ? v.map((n) => `#${num(n)}`).join("、") : "");

/** LOGIN_KINDS say a login a run borrows. */
function loginWords(l: Facts): string {
  switch (text(l.kind)) {
    case "subscription":
      return text(l.plan) ? `你的 ${text(l.plan)} 訂閱` : "你的訂閱";
    case "api-key":
      return `API 金鑰（${text(l.from)}）`;
    case "chatgpt":
      return "你的 ChatGPT 登入";
    case "google":
      return "agy 的 Google 登入（用到時由 agy 自己出示）";
    case "":
      return "沒有可以借的登入";
  }
  return `${text(l.kind)} 的登入`;
}
/** LOGIN_WHO name the backends whose logins a run borrows, by the codes of internal/egress. */
const LOGIN_WHO: Record<string, string> = { "claude-code": "Claude Code", codex: "Codex", agy: "agy" };
const logins = (v: unknown) => (Array.isArray(v) ? (v as Facts[]) : []);

const providers = (v: unknown) => (Array.isArray(v) ? (v as Facts[]) : []);
function providerLine(p: Facts): string {
  const used = strings(p.users).length ? `${users(p.users)}用它` : "沒有角色用它";
  return `${text(p.name)}（金鑰在 ${text(p.key_env)}）：${used}，${text(p.error) ? "問不通" : "問得通"}`;
}
const providerErrors = (v: unknown) =>
  providers(v)
    .filter((p) => text(p.error))
    .map((p) => `${text(p.name)}: ${text(p.error)}`)
    .join("\n") || undefined;

/** HOST is the other way out of an agent image: no image, and no isolation. */
const HOST_NOTE = "也可以改成讓執行者直接在這台電腦上跑（在 .ai/config.yaml 設 isolation: host），就不需要執行環境；但那樣它碰得到這台電腦所有的檔案和網路，不建議。";

/**
 * FINDINGS say each kind a check can find, by "check/found": the facts it is
 * said with, and how the check stands (a missing image is an error where the
 * agents run in containers, and nothing to do where they run on this
 * computer).
 */
export const FINDINGS: Record<string, (f: Facts, status: Check["status"]) => Said> = {
  "gh-cli/installed": () => ({ text: "gh 裝好了。" }),
  "gh-cli/missing": () => ({
    text: "這台電腦沒有 GitHub CLI（gh）。工單是 GitHub 的 issue，開 issue、開 PR、合併都經過它。安裝好後重新檢查。",
    fix: { kind: "link", href: "https://cli.github.com/", label: "到 cli.github.com 安裝" },
  }),
  "gh-auth/signed-in": () => ({ text: "gh 登入了。" }),
  "gh-auth/signed-out": () => ({
    text: "gh 還沒登入。登入後重新檢查。",
    fix: { kind: "terminal", command: "gh auth login", why: "登入要在瀏覽器裡確認，工作台沒辦法代勞。" },
  }),
  "claude-cli/installed": () => ({ text: "Claude Code 裝好了。" }),
  "claude-cli/missing": () => ({
    text: "這台電腦找不到 Claude Code（claude）。審查和其他幾個角色都用它。裝好、在終端機打 claude 跑得起來之後，重新檢查。",
    fix: { kind: "terminal", command: "npm install -g @anthropic-ai/claude-code", why: "安裝程式要在終端機跑。" },
  }),
  "implementer-cli/installed": (f) => ({ text: `執行者用 ${backendName(f.backend)}，${text(f.program)} 裝好了。` }),
  "implementer-cli/missing": (f) => ({
    text: `執行者用 ${backendName(f.backend)}，但這台電腦找不到 ${text(f.program)}；每一張工單都要用它來寫程式。安裝它，或到設定頁換一個執行者。`,
    fix: SETTINGS,
  }),

  "config/valid": (f) => {
    const more = [
      num(f.unread) ? `有 ${num(f.unread)} 個設定沒有東西讀（awkit validate 會列出來）。` : "",
      num(f.renamed) ? `有 ${num(f.renamed)} 個設定換了名字，在終端機跑 awkit upgrade 會搬到新名字。` : "",
    ].join("");
    return { text: `設定檔沒問題（專案 ${text(f.project)}）。${more}` };
  },
  "config/invalid": (f) => ({ text: "設定檔有錯，工作開不了。到設定頁改正。", original: text(f.error), fix: SETTINGS }),
  "config/unreadable": (f) => ({ text: "設定檔讀不了，工作開不了。", original: text(f.error), fix: SETTINGS }),
  "repo-paths/exist": () => ({ text: "設定裡每個 repo 的資料夾都在。" }),
  "repo-paths/missing": (f) => ({ text: "設定裡有 repo 的資料夾不存在。到設定頁改正。", original: text(f.error), fix: SETTINGS }),
  "repo-paths/unchecked": () => ({ text: "設定檔還沒讀進來，沒檢查 repo 的資料夾。" }),

  "agent-image/built": (f) => {
    const tools = strings(f.tools);
    return { text: `${text(f.image)} 建好了${tools.length ? `，裡面有 ${tools.join("、")}` : ""}。` };
  },
  "agent-image/built-untried": (f) => ({ text: `${text(f.image)} 建好了。` }),
  "agent-image/not-built": (f, status) =>
    status === "error"
      ? {
          text: `執行者在隔離的容器裡寫程式，這個專案的執行環境（${text(f.image)}）還沒建，所以工作開不了。按「建立執行環境」建一次：第一次要下載和安裝工具，大約幾分鐘。`,
          note: HOST_NOTE,
          fix: { kind: "build-image" },
        }
      : { text: `執行環境（${text(f.image)}）還沒建；這個專案的執行者直接在這台電腦上跑，用不到它。` },
  "agent-image/no-docker": (f, status) =>
    status === "error"
      ? {
          text: "Docker 沒有回應。執行者在容器裡寫程式，需要它：打開 Docker Desktop，等它啟動好，再重新檢查。",
          note: HOST_NOTE,
          original: text(f.error),
          fix: { kind: "recheck" },
        }
      : { text: "Docker 沒有回應；這個專案的執行者直接在這台電腦上跑，用不到它。", original: text(f.error) },
  "agent-image/unplanned": (f, status) => ({
    text: status === "error" ? "照這個專案的設定做不出執行環境，工作開不了。" : "照這個專案的設定做不出執行環境；執行者直接在這台電腦上跑，用不到它。",
    original: text(f.error),
    fix: status === "error" ? SETTINGS : undefined,
  }),
  "agent-image/config-unreadable": (f) => ({ text: "設定檔讀不了，看不出要哪一個執行環境。", original: text(f.error), fix: SETTINGS }),

  "container-runtime/runc-fixed": (f) => ({
    text: `Docker ${text(f.engine)} 用的 runc ${text(f.runc)} 修好了已知的容器逃脫漏洞（清單到 ${text(f.reviewed)}）。`,
  }),
  "container-runtime/runc-behind": (f) => ({
    text: `Docker ${text(f.engine)} 用的 runc ${text(f.runc)} 比修好下面這些容器逃脫漏洞的版本舊，執行者有機會從容器跑出來。更新 Docker Desktop。（清單到 ${text(f.reviewed)}）`,
    list: (Array.isArray(f.escapes) ? (f.escapes as Facts[]) : []).map(
      (e) => `${text(e.cve)}：${text(e.needs) ? `runc ${text(e.needs)} 修好` : "這一版線還沒有修好的版本"}`,
    ),
  }),
  "container-runtime/runc-unreadable": (f) => ({
    text: `看不懂 Docker ${text(f.engine)} 說的 runc 版本（${text(f.runc)}），不知道已知的容器逃脫漏洞修好了沒。`,
  }),
  "container-runtime/runc-unsaid": (f) => ({
    text: `Docker ${text(f.engine)} 沒說它用哪一版 runc，不知道已知的容器逃脫漏洞修好了沒。`,
  }),

  "agent-logins/borrowed": (f) => ({
    text: "執行環境裡的執行者借用這台電腦的登入：",
    list: logins(f.logins).map((l) => `${LOGIN_WHO[text(l.backend)] ?? text(l.backend)}：${loginWords(l)}`),
  }),
  "agent-logins/missing": (f) => {
    const missing = logins(f.logins).filter((l) => !text(l.kind));
    return {
      text: `${missing.map((l) => LOGIN_WHO[text(l.backend)] ?? text(l.backend)).join("、")} 沒有可以借的登入，執行環境裡用它的執行者會失敗。在這台電腦上用那個 CLI 登入一次，再重新檢查。`,
      list: logins(f.logins).map((l) => `${LOGIN_WHO[text(l.backend)] ?? text(l.backend)}：${loginWords(l)}`),
      original: missing.map((l) => text(l.problem)).filter(Boolean).join("\n") || undefined,
      fix: { kind: "recheck" },
    };
  },
  "agent-logins/config-unreadable": (f) => ({ text: "設定檔讀不了，看不出要借哪些登入。", original: text(f.error), fix: SETTINGS }),

  "classifier/judge": (f) => ({
    text: `交給 agent 的內容，先由 ${backendName(f.backend)}${text(f.model) ? ` ${text(f.model)}` : ""} 判讀有沒有注入（它沒有工具）；${text(f.block_at)} 分以上的擋下來。`,
  }),
  "classifier/off": () => ({ text: "防注入的判讀關掉了：其他 agent 和外人寫的內容，只用規則檢查。" }),
  "classifier/removed": (f) => ({
    text: `設定的判讀方式「${text(f.kind)}」已經從 awkit 拿掉了，工作開不了。到設定頁改成 ${strings(f.choices).join(" 或 ")}。`,
    original: text(f.why),
    fix: SETTINGS,
  }),
  "classifier/unknown": (f) => ({
    text: `設定的判讀方式「${text(f.kind)}」不存在，工作開不了。可以用的有 ${strings(f.choices).join("、")}。`,
    fix: SETTINGS,
  }),
  "classifier/agents-unreadable": (f) => ({ text: "讀不到各個 agent 的設定，看不出由誰判讀。", original: text(f.error), fix: SETTINGS }),
  "classifier/judge-unreadable": (f) => ({ text: "判讀者的設定有問題。", original: text(f.error), fix: SETTINGS }),
  "classifier/config-unreadable": (f) => ({ text: "設定檔讀不了，看不出由誰判讀。", original: text(f.error), fix: SETTINGS }),

  "providers/answer": (f) => ({ text: "其他廠商的模型都問得通：", list: providers(f.providers).map(providerLine) }),
  "providers/unused": (f) => ({
    text: "設定了沒有角色用的廠商；用得到的都問得通。",
    list: providers(f.providers).map(providerLine),
    original: providerErrors(f.providers),
  }),
  "providers/failing": (f) => ({
    text: "有角色用的廠商問不通，那個角色的每一次提問都會失敗。檢查金鑰的環境變數，或到設定頁換一家。",
    list: providers(f.providers).map(providerLine),
    original: providerErrors(f.providers),
    fix: SETTINGS,
  }),
  "providers/invalid": (f) => ({ text: "其他廠商的設定有錯。", original: text(f.error), fix: SETTINGS }),
  "providers/config-unreadable": (f) => ({ text: "設定檔讀不了，看不出用了哪些廠商。", original: text(f.error), fix: SETTINGS }),

  "agy-cli/installed": (f) => ({ text: `agy 裝好了（${users(f.users)}用它）；沒登入的話，用到時會說。` }),
  "agy-cli/missing": (f) => ({
    text: `${users(f.users)}用 agy，但這台電腦找不到 agy。安裝後打開 agy 登入一次，再重新檢查。`,
    fix: { kind: "link", href: "https://antigravity.google/download", label: "下載 agy" },
  }),
  "agy-cli/outdated": (f) => ({
    text: `這個 agy 太舊，沒有 awkit 要用的 ${strings(f.lacks).join("、")}（${users(f.users)}用它）。更新後重新檢查。`,
    fix: { kind: "terminal", command: "agy update", why: "更新程式要在終端機跑。" },
  }),

  "git-remote/origin": (f) => ({ text: `origin 是 ${text(f.url)}。` }),
  "git-remote/no-origin": () => ({
    text: "這個 repo 沒有叫 origin 的 remote。工單是 GitHub 的 issue，每張工單的分支都推到那裡：先接上 GitHub。",
    fix: CONNECT,
  }),
  "git-remote/not-a-repository": () => ({ text: "專案資料夾還不是 git repo：先接上 GitHub。", fix: CONNECT }),
  "integration-branch/on-origin": (f) => ({ text: `PR 都開到 ${text(f.branch)}。` }),
  "integration-branch/not-pushed": (f) => ({
    text: `整合分支 ${text(f.branch)} 只在這台電腦上，GitHub 上沒有；每張工單的 PR 都要開到它。把它推上 GitHub。`,
    fix: CONNECT,
  }),
  "integration-branch/missing": (f) => ({
    text: `整合分支 ${text(f.branch)} 不存在，每張工單都從它開分支。建立它，或到設定頁改成 PR 該開到的分支。`,
    fix: CONNECT,
  }),
  "integration-branch/unasked-here": (f) => ({ text: `問不到 GitHub 有沒有 ${text(f.branch)}（離線？）。這台電腦上有；開始工作前，GitHub 上也要有。` }),
  "integration-branch/unasked-missing": (f) => ({
    text: `這台電腦上沒有 ${text(f.branch)}，也問不到 GitHub（離線？）；開始工作前，GitHub 上要有它。`,
    fix: CONNECT,
  }),
  "integration-branch/unchecked": () => ({ text: "設定檔還沒讀進來，沒檢查整合分支。" }),
  "integration-branch/unset": () => ({ text: "設定檔沒寫整合分支（git.integration_branch）。", fix: SETTINGS }),
  "github-repo/repo": (f) => ({ text: `GitHub 上的 repository 是 ${text(f.repo)}。` }),
  "github-repo/unknown": () => ({ text: "問不到 GitHub 上是哪個 repository（離線，或還沒有 remote）。" }),
  "github-repo/no-gh": () => ({ text: "沒有 gh，沒檢查 GitHub 上的 repository。" }),
  "write-access/can-write": (f) => ({ text: `${text(f.login) || "gh 登入的帳號"} 可以寫入 ${text(f.repo)}。` }),
  "write-access/read-only": (f) => ({
    text: `${text(f.login) || "gh 登入的帳號"} 對 ${text(f.repo)} 只有讀取權限。工作要開 issue、審查和合併 PR、改標籤，唯讀的帳號每一步都會被 GitHub 拒絕。請 repo 的擁有者把這個帳號加成 collaborator，或改用有寫入權限的帳號登入 gh。`,
    fix: { kind: "terminal", command: "gh auth login", why: "登入要在瀏覽器裡確認，工作台沒辦法代勞。" },
  }),
  "write-access/unasked": (f) => ({ text: `問不到對 ${text(f.repo)} 有沒有寫入權限（離線？），先不擋。` }),
  "write-access/unknown-repo": () => ({ text: "問不到是哪個 repository，沒檢查寫入權限。" }),
  "write-access/no-gh": () => ({ text: "沒有 gh，沒檢查寫入權限。" }),

  "git-status/clean": () => ({ text: "沒有還沒 commit 的變更。" }),
  "git-status/changes": (f) => ({
    text: `專案資料夾有 ${strings(f.files).length} 處還沒 commit 的變更，工作要從乾淨的資料夾開始。議會寫的文件，到規劃頁按「核可」就會送進整合分支；其他的請自己 commit 或 stash。`,
    list: strings(f.files),
    fix: { kind: "page", page: "plans", label: "到規劃與議會" },
  }),
  "git-status/unreadable": (f) => ({ text: "問不到 git 專案資料夾有沒有變更。", original: text(f.error) }),

  "stop-marker/none": () => ({ text: "沒有停止標記。" }),
  "stop-marker/left": (f) => ({ text: "上一輪留下了停止標記；下一輪開始時會自己清掉。", original: text(f.reason) || undefined }),
  "lock/free": () => ({ text: "沒有別的工作在跑。" }),
  "lock/none": () => ({ text: "沒有鎖。" }),
  "lock/stale-cleared": () => ({ text: "有一個過期的鎖，開始時會清掉。" }),
  "lock/stale": (f) => ({ text: `有一個 ${minutesWords(num(f.minutes))}前留下的鎖，那一輪已經不在了。` }),
  "lock/present": () => ({ text: "有一個鎖：可能有一輪工作正在跑這個專案。" }),
  "lock/held": (f) => ({ text: "有一輪工作正在跑這個專案。", original: text(f.error) }),
  "layout/old": () => ({ text: "專案的檔案還放在舊版 awkit 的位置，大部分功能讀不到。", fix: UPGRADE }),
  "config-version/old": (f) => ({ text: `設定檔是 ${text(f.version)} 版，最新是 ${text(f.latest)} 版。`, fix: UPGRADE }),
  "loop-count/left": (f) => ({ text: `上一輪跑到第 ${num(f.count)} 輪的紀錄還在。` }),
  "attempts/left": (f) => {
    const issue = /^issue-(\d+)$/.exec(text(f.file));
    return { text: `${issue ? `工單 #${issue[1]}` : text(f.file)} 試過 ${num(f.count)} 次的紀錄還在。` };
  },
  "label-needs-human-review/open": (f) => ({ text: `${num(f.count)} 張工單等你看：${issueList(f.issues)}。看過後關掉，或合併。` }),
  "label-review-failed/open": (f) => ({ text: `${num(f.count)} 張工單的審查沒過：${issueList(f.issues)}。清掉會把標籤改回 pr-ready，讓審查再看一次。` }),
  "label-worker-failed/open": (f) => ({ text: `${num(f.count)} 張工單的執行者失敗了：${issueList(f.issues)}。看過原因後重試，或關掉。` }),
  "label-in-progress/open": (f) => ({ text: `${num(f.count)} 張工單標著進行中：${issueList(f.issues)}。等它做完；確定沒在做了，再拿掉標籤。` }),
  "deprecated-file/left": (f) => ({ text: `${text(f.file)} 已經不再使用，可以刪掉。` }),
  "temp-tickets/many": (f) => ({ text: `暫存資料夾裡有 ${num(f.count)} 個工單檔。` }),
  "session-files/many": (f) => ({ text: `有 ${num(f.count)} 個舊的工作階段紀錄。` }),
  "orphan-tmp/left": (f) => ({ text: `有 ${num(f.count)} 個放了一小時以上、沒清掉的暫存檔。` }),
  "jittest-calibration/suggest-block": (f) => ({
    text: `為改動寫的測試跑了 ${num(f.runs)} 次，誤報率 ${text(f.rate)}%，已經夠準：可以在設定頁把它沒過時的處理改成擋下。`,
    fix: SETTINGS,
  }),
};

/** checkTitle names a check. */
export function checkTitle(c: Pick<Check, "id" | "name">): string {
  return CHECK_TITLES[c.id] ?? c.name;
}

/** checkSaid says what a check found. A check the page has no words for says the terminal's. */
export function checkSaid(c: Pick<Check, "id" | "found" | "facts" | "status" | "message">): Said {
  const say = FINDINGS[`${c.id}/${c.found}`];
  return say ? say(c.facts ?? {}, c.status) : { text: c.message };
}

/** blocking are the checks that keep a run from starting: what fails, and changes in the working tree, which the doctor only warns of. */
export function blocking(checks: Check[]): Check[] {
  return checks.filter((c) => c.status === "error" || (c.status === "warning" && c.id === "git-status"));
}

/** blockedWords say how many checks keep the run from starting. */
export function blockedWords(n: number): string {
  return `開工前還有 ${n} 項要先處理，處理好才能開始。`;
}
