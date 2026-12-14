// A new project, and a project put on GitHub: what internal/workbench's
// newproject.go answers, and the words the pages say it in.
import { request } from "@/lib/api";

export interface FolderGit {
  commit: boolean;
  branch: string;
  dirty: boolean;
  origin: string;
  /** The GitHub repository origin is (owner/name), when it is one. */
  repo: string;
  branches: string[];
  origin_branches: string[];
}

export interface PresetView {
  name: string;
  repos: { name: string; path: string }[];
  /** The preset has a project skeleton, and it has room in the folder. */
  skeleton: boolean;
}

export interface NewDefaults {
  name: string;
  preset: string;
  implementer: string;
  integration: string;
  release: string;
}

/** What the workbench sees in a folder named for a new project. */
export interface FolderView {
  path: string;
  exists: boolean;
  empty: boolean;
  git: FolderGit | null;
  /** The folder has AWK's configuration; ready, git is set up for it too: it is only added. */
  awk: boolean;
  ready: boolean;
  /** The id of the project, when the workbench lists it already. */
  listed?: string;
  own_rules: boolean;
  refused?: Refusal;
  problem?: string;
  defaults: NewDefaults;
  presets: PresetView[];
  tools: { claude: boolean; codex: boolean; gh: boolean };
  /** The branches its configuration names, when it has one. */
  branches?: { integration: string; release: string };
}

export type Refusal = "path" | "parent" | "file" | "old" | "config" | "files" | "inside" | "branch" | "detached";

export interface NewRequest {
  path: string;
  name: string;
  preset: string;
  skeleton: boolean;
  implementer: string;
  integration: string;
  release: string;
  decided: Record<string, string>;
  contract: string;
}

export interface GitSetup {
  initialized: boolean;
  committed?: string[];
  commit?: string;
  created?: string;
  /** The integration branch, when the working tree was moved to it. */
  switched?: string;
  /** Why the working tree stayed on the release branch, when git refused the switch. */
  stayed?: string;
}

export interface NewResult {
  project: { id: string; path: string; name: string };
  wrote: boolean;
  git: GitSetup | null;
  warnings: string[];
}

export interface GitHubView {
  installed: boolean;
  user: string;
  problem?: string;
}

export type ConnectState = "working" | "done" | "failed" | "stopped";

/** Where `awkit connect` is, as it writes it. */
export interface ConnectRecord {
  pid: number;
  state: ConnectState;
  step: string;
  why?: string;
  error?: string;
  repo?: string;
  url?: string;
  created?: boolean;
  pushed: string[];
  already: string[];
  differ: string[];
  lines: string[];
  started: string;
  updated: string;
}

export interface ConnectView {
  origin: string;
  repo: string;
  integration: string;
  release: string;
  record: ConnectRecord | null;
}

/** How a project goes on GitHub: a private repository made with the person's gh, one they have, the origin the folder has, or not now. */
export type GitHubChoice = "create" | "remote" | "origin" | "later";

export interface ConnectRequest {
  create?: string;
  confirm?: string;
  remote?: string;
}

export const newProject = {
  inspect: (path: string) => request<FolderView>("POST", "/api/new/inspect", { path }),
  create: (form: NewRequest) => request<NewResult>("POST", "/api/new", form),
  github: () => request<GitHubView>("GET", "/api/github"),
  connectView: (id: string) => request<ConnectView>("GET", `/api/projects/${encodeURIComponent(id)}/connect`),
  connect: (id: string, body: ConnectRequest) => request<void>("POST", `/api/projects/${encodeURIComponent(id)}/connect`, body),
};

/** What the page says of a folder it will not set up, and what to do instead. */
export const REFUSAL: Record<Refusal, string> = {
  path: "要給資料夾的完整路徑，像檔案總管網址列顯示的那樣，例如 D:\\games\\tennis。",
  parent: "這個資料夾不存在，它的上一層也不存在。工作台只會建最後一層，請先確認路徑。",
  file: "這是一個檔案，不是資料夾。",
  old: "這個資料夾是舊版 awkit 設定的，檔案放在舊的位置。先在那裡的終端機執行 awkit upgrade 搬好，再回來加入。",
  config: "這個資料夾的 AWK 設定檔讀不懂，可能被改壞了。先修好 .ai/config.yaml，或在終端機執行 awkit validate 看哪裡錯。",
  files: "這個資料夾已經有檔案，但還不是 git repo。哪些檔案該放進版本控制、裡面有沒有密碼或金鑰，工作台沒辦法替你判斷：請先在終端機 git init，把要的檔案 commit 好，再回來。",
  inside: "這個資料夾在另一個 git repo 裡面。一個專案要是它自己那個 repo 的最上層，請換一個不在其他 repo 裡的資料夾。",
  branch: "這個 repo 目前在別的分支上。AWK 的檔案要放在發版分支或整合分支，請先在終端機切回去（git checkout main 或 develop）。",
  detached: "這個 repo 目前不在任何分支上（detached HEAD）。請先在終端機切回發版分支或整合分支。",
};

/** What the page says when setting a project up failed, by the code the server gave. */
export function setupFailure(code: string | undefined): string {
  switch (code) {
    case "identity":
      return "git 還不知道你是誰，沒辦法建立 commit。在終端機設定一次就好：git config --global user.name \"你的名字\"，以及 git config --global user.email 你的信箱。設定好再按一次。AWK 的檔案已經寫好了，再按一次會接著做。";
    case "git":
      return "git 那一步沒做完，原因在下面。AWK 的檔案如果已經寫好，再按一次會接著做，不會重寫。";
    case "invalid":
      return "表單有地方不對，原因在下面。";
    case "install":
      return "AWK 的檔案沒寫成功，原因在下面。";
    default:
      if (code && code in REFUSAL) return REFUSAL[code as Refusal];
      return "沒有設定成功，原因在下面。";
  }
}

/** What the page says when putting a project on GitHub stopped, by why it stopped. */
export function connectFailure(why: string | undefined): string {
  switch (why) {
    case "gh":
      return "這台電腦沒有 GitHub 的 gh 工具。到 https://cli.github.com 安裝，再在終端機 gh auth login 登入，然後再試一次。";
    case "login":
      return "gh 還沒登入 GitHub。在終端機執行 gh auth login 登入，然後再試一次。";
    case "exists":
      return "GitHub 上已經有同名的 repo。換一個名字；如果那個就是這個專案的，改選「我已經有一個 repo」並貼上它的網址。";
    case "origin":
      return "這個專案已經接著另一個 repo（origin），和你這次填的不一樣。工作台不會替你換掉它；要換請在終端機處理。";
    case "no-origin":
      return "這個專案還沒有接上任何 repo。選「建一個私人 repo」或「我已經有一個 repo」。";
    case "auth":
      return "git 推不上去：它沒有登入 GitHub 的方式。在終端機執行一次 gh auth setup-git（讓 git 用 gh 的登入），然後再試一次。";
    case "push":
      return "分支沒推上去，原因在下面。網路恢復後再試一次，已經推上去的不會重推。";
    case "branch":
      return "要推的分支在這裡找不到。原因在下面。";
    case "repo":
      return "這個資料夾還不是有 commit 的 git repo，要先完成「在這台電腦上設定好」那一步。";
    case "config":
      return "專案的設定檔讀不懂，原因在下面。";
    case "create":
      return "gh 沒有建好 repo，原因在下面。";
    case "stopped":
      return "做到一半，執行它的程式不見了（可能被關掉，或電腦重開）。再試一次會從沒做完的地方接著做。";
    default:
      return "沒有連上 GitHub，原因在下面。";
  }
}

/** The steps of putting a project on GitHub, in the order `awkit connect` takes them. */
export function connectSteps(choice: GitHubChoice, release: string, integration: string): { key: string; label: string }[] {
  const steps = [{ key: "check", label: "檢查專案與分支" }];
  if (choice === "create") steps.push({ key: "create", label: "在 GitHub 建立私人 repo" });
  if (choice === "remote") steps.push({ key: "remote", label: "接上你的 repo" });
  for (const b of trunks(release, integration)) steps.push({ key: `push ${b}`, label: `推上 ${b}` });
  return steps;
}

/** The release branch, then the integration branch when it is another. */
export function trunks(release: string, integration: string): string[] {
  const list = [release || integration];
  if (integration && integration !== list[0]) list.push(integration);
  return list.filter(Boolean);
}

/** stepIndex says where a record is among the steps: the step it is on, or past the last when it is done. */
export function stepIndex(record: ConnectRecord, steps: { key: string }[]): number {
  if (record.state === "done") return steps.length;
  const at = steps.findIndex((s) => s.key === record.step);
  return at < 0 ? 0 : at;
}

const REPO = /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9._-]{1,100}$/;
const BRANCH = /^[A-Za-z0-9][A-Za-z0-9._/-]*$/;
const NAME_FORBIDDEN = /[/\\$"';|&><`]/;

/** repoProblem says what is wrong with an owner/name, as the server checks it; "" when nothing is. */
export function repoProblem(name: string): string {
  if (!name) return "填上 repo 的名字";
  if (!REPO.test(name) || name.endsWith(".git") || name.includes("..")) return "名字只能有英文字母、數字和 - . _，像 octocat/tennis-arena";
  return "";
}

/** remoteProblem says what is wrong with a repository's address; "" when nothing is. */
export function remoteProblem(url: string): string {
  if (!url) return "貼上 repo 的網址";
  if (/\s/.test(url)) return "網址裡不能有空白";
  if (!["https://", "ssh://", "git@", "file://"].some((p) => url.startsWith(p) && url.length > p.length)) {
    return "貼上 GitHub 在 Code 按鈕下顯示的網址，像 https://github.com/octocat/tennis.git";
  }
  return "";
}

/** branchProblem says what is wrong with a branch's name; "" when nothing is. */
export function branchProblem(name: string): string {
  if (!name) return "填上分支的名字";
  if (!BRANCH.test(name) || name.includes("..") || name.includes("//") || name.endsWith("/") || name.endsWith(".") || name.endsWith(".lock") || name.includes("/.")) {
    return "分支名字只能有英文字母、數字和 . _ / -，像 develop、main";
  }
  return "";
}

/** nameProblem says what is wrong with a project's name; "" when nothing is. */
export function nameProblem(name: string): string {
  if (!name.trim()) return "專案要有名字";
  if (NAME_FORBIDDEN.test(name)) return "名字不能有 / \\ $ \" ' ; | & < > 和反引號";
  return "";
}

/** The form of a new project, with the GitHub part. */
export interface NewForm extends NewRequest {
  github: GitHubChoice;
  owner: string;
  repo: string;
  remote: string;
  /** The person ticked "make <owner>/<repo> on GitHub". */
  confirmed: boolean;
}

/** formFrom starts the form from what the workbench saw and who gh is logged in as. */
export function formFrom(view: FolderView, user: string): NewForm {
  const d = view.defaults;
  return {
    path: view.path,
    name: d.name,
    preset: d.preset,
    skeleton: false,
    implementer: d.implementer,
    integration: view.branches?.integration ?? d.integration,
    release: view.branches?.release ?? d.release,
    decided: {},
    contract: "",
    github: view.git?.origin ? "origin" : user ? "create" : "later",
    owner: user,
    repo: slug(d.name),
    remote: "",
    confirmed: false,
  };
}

/** slug makes a repository's name of a project's: lowercase, words joined by -. */
export function slug(name: string): string {
  return (
    name
      .normalize("NFKD")
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, "-")
      .replace(/^[-.]+|[-.]+$/g, "")
      .slice(0, 100) || "project"
  );
}

/** formProblems lists what keeps the form from being sent, by field. */
export function formProblems(form: NewForm, view: FolderView): Record<string, string> {
  const problems: Record<string, string> = {};
  if (!view.awk) {
    const name = nameProblem(form.name);
    if (name) problems.name = name;
    for (const key of ["integration", "release"] as const) {
      const p = branchProblem(form[key].trim());
      if (p) problems[key] = p;
    }
  }
  Object.assign(problems, githubProblems(form));
  return problems;
}

/** githubProblems lists what keeps the GitHub part from being sent. */
export function githubProblems(form: Pick<NewForm, "github" | "owner" | "repo" | "remote" | "confirmed">): Record<string, string> {
  const problems: Record<string, string> = {};
  if (form.github === "create") {
    const p = repoProblem(`${form.owner.trim()}/${form.repo.trim()}`);
    if (p) problems.repo = p;
    else if (!form.confirmed) problems.confirmed = "勾選確認之後，才會在 GitHub 建立 repo";
  }
  if (form.github === "remote") {
    const p = remoteProblem(form.remote.trim());
    if (p) problems.remote = p;
  }
  return problems;
}

/** connectRequest is what the GitHub part asks of `awkit connect`; null when it asks nothing. */
export function connectRequest(form: Pick<NewForm, "github" | "owner" | "repo" | "remote" | "confirmed">): ConnectRequest | null {
  switch (form.github) {
    case "create": {
      const name = `${form.owner.trim()}/${form.repo.trim()}`;
      return { create: name, confirm: form.confirmed ? name : "" };
    }
    case "remote":
      return { remote: form.remote.trim() };
    case "origin":
      return {};
    default:
      return null;
  }
}

/** The request of the first part: the folder and the form, the GitHub part left out. */
export function newRequest(form: NewForm): NewRequest {
  const decided: Record<string, string> = {};
  for (const [repo, what] of Object.entries(form.decided)) if (what.trim()) decided[repo] = what.trim();
  return {
    path: form.path,
    name: form.name.trim(),
    preset: form.preset,
    skeleton: form.skeleton,
    implementer: form.implementer,
    integration: form.integration.trim(),
    release: form.release.trim(),
    decided,
    contract: form.contract.trim(),
  };
}

/** plan lists what creating the project will do, in the order it does it, in the person's words. */
export function plan(form: NewForm, view: FolderView): string[] {
  const steps: string[] = [];
  const release = form.release.trim();
  const integration = form.integration.trim();
  if (view.ready) {
    steps.push("這個資料夾已經設定好 AWK，git 也準備好了：直接加進工作台。");
  } else {
    if (!view.exists) steps.push(`建立資料夾 ${view.path}`);
    if (!view.awk) {
      const preset = view.presets.find((p) => p.name === form.preset);
      steps.push(`寫入 AWK 的檔案：設定（.ai/config.yaml）、議會名冊、規則、說明（CLAUDE.md、AGENTS.md）${preset && preset.repos.some((r) => r.path !== "./") ? "、CI 流程" : ""}`);
      if (form.skeleton) steps.push(`寫入專案骨架：${preset?.repos.map((r) => r.path).join("、")}`);
    } else {
      steps.push("AWK 的設定已經在了，不會重寫。");
    }
    if (!view.git) steps.push(`把資料夾變成 git repo，第一個分支叫 ${release}`);
    steps.push(`建立一個 commit，只放 AWK 的檔案${form.skeleton ? "與骨架" : ""}${view.git?.dirty ? "；你自己還沒 commit 的改動不會動" : ""}`);
    if (integration && integration !== release && !view.git?.branches.includes(integration)) steps.push(`從 ${release} 建出 ${integration} 分支`);
  }
  steps.push("把專案加進工作台");
  const branches = trunks(release, integration).join(" 和 ");
  switch (form.github) {
    case "create":
      steps.push(`在 GitHub 建立私人 repo ${form.owner.trim()}/${form.repo.trim()}，接成 origin`);
      steps.push(`推上 ${branches}`);
      break;
    case "remote":
      steps.push(`接上 ${form.remote.trim()} 當 origin`);
      steps.push(`推上 ${branches}（origin 已經有的不會推，也不會覆蓋）`);
      break;
    case "origin":
      steps.push(`推上 origin 還沒有的分支（${branches}）；已經有的不會動`);
      break;
    default:
      steps.push("先不連 GitHub：之後可以從專案的總覽連上");
  }
  return steps;
}
