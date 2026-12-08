import { describe, expect, it } from "vitest";
import {
  branchProblem,
  connectFailure,
  connectRequest,
  connectSteps,
  formFrom,
  formProblems,
  nameProblem,
  newRequest,
  plan,
  REFUSAL,
  remoteProblem,
  repoProblem,
  setupFailure,
  slug,
  stepIndex,
  trunks,
  type ConnectRecord,
  type FolderView,
  type NewForm,
} from "./newproject";

const presets = [
  { name: "generic", repos: [{ name: "root", path: "./" }], skeleton: false },
  { name: "godot-go", repos: [{ name: "backend", path: "backend/" }, { name: "frontend", path: "frontend/" }], skeleton: true },
];

function folder(over: Partial<FolderView> = {}): FolderView {
  return {
    path: "D:\\games\\tennis",
    exists: false,
    empty: true,
    git: null,
    awk: false,
    ready: false,
    own_rules: false,
    defaults: { name: "tennis", preset: "generic", implementer: "codex", integration: "develop", release: "main" },
    presets,
    tools: { claude: true, codex: true, gh: true },
    ...over,
  };
}

const git = { commit: true, branch: "main", dirty: false, origin: "", repo: "", branches: ["main"], origin_branches: [] };

function record(over: Partial<ConnectRecord> = {}): ConnectRecord {
  return { pid: 1, state: "working", step: "check", pushed: [], already: [], differ: [], lines: [], started: "", updated: "", ...over };
}

describe("formFrom", () => {
  it("starts a new folder with a private repository of the person's gh, not confirmed", () => {
    const form = formFrom(folder(), "octocat");
    expect(form).toMatchObject({ name: "tennis", preset: "generic", implementer: "codex", integration: "develop", release: "main", github: "create", owner: "octocat", repo: "tennis", confirmed: false });
  });
  it("leaves GitHub for later when gh is not logged in", () => {
    expect(formFrom(folder(), "").github).toBe("later");
  });
  it("pushes to the origin a folder has, and keeps a configuration's branches", () => {
    const form = formFrom(folder({ git: { ...git, origin: "git@github.com:o/r.git" }, awk: true, branches: { integration: "dev", release: "trunk" } }), "octocat");
    expect(form).toMatchObject({ github: "origin", integration: "dev", release: "trunk" });
  });
});

describe("slug", () => {
  it("makes a repository's name of a project's", () => {
    expect(slug("Tennis Arena")).toBe("tennis-arena");
    expect(slug("  --My.Game--  ")).toBe("my.game");
    expect(slug("網球")).toBe("project");
  });
});

describe("the checks of the form", () => {
  it("knows a repository's name as GitHub does", () => {
    expect(repoProblem("octocat/tennis")).toBe("");
    expect(repoProblem("octocat/")).not.toBe("");
    expect(repoProblem("octo cat/tennis")).not.toBe("");
    expect(repoProblem("octocat/tennis.git")).not.toBe("");
    expect(repoProblem("-x/tennis")).not.toBe("");
  });
  it("knows a repository's address", () => {
    expect(remoteProblem("https://github.com/o/r.git")).toBe("");
    expect(remoteProblem("git@github.com:o/r.git")).toBe("");
    expect(remoteProblem("github.com/o/r")).not.toBe("");
    expect(remoteProblem("--upload-pack=x")).not.toBe("");
    expect(remoteProblem("https://github.com/o r")).not.toBe("");
  });
  it("knows a branch's name", () => {
    expect(branchProblem("develop")).toBe("");
    expect(branchProblem("release/1.0")).toBe("");
    for (const bad of ["", "-f", "a..b", "a/", "a.lock", "a b"]) expect(branchProblem(bad)).not.toBe("");
  });
  it("knows a project's name", () => {
    expect(nameProblem("網球 Arena")).toBe("");
    expect(nameProblem(" ")).not.toBe("");
    expect(nameProblem("a/b")).not.toBe("");
  });
  it("makes a repository only when the person ticked it", () => {
    const form = formFrom(folder(), "octocat");
    expect(formProblems(form, folder())).toHaveProperty("confirmed");
    expect(formProblems({ ...form, confirmed: true }, folder())).toEqual({});
    expect(formProblems({ ...form, repo: "", confirmed: true }, folder())).toHaveProperty("repo");
  });
  it("asks for an address to take a repository the person has", () => {
    const form: NewForm = { ...formFrom(folder(), "octocat"), github: "remote" };
    expect(formProblems(form, folder())).toHaveProperty("remote");
    expect(formProblems({ ...form, remote: "https://github.com/o/r.git" }, folder())).toEqual({});
  });
  it("does not check what a folder set up already does not send", () => {
    const form: NewForm = { ...formFrom(folder({ awk: true }), ""), name: "", integration: "" };
    expect(formProblems(form, folder({ awk: true }))).toEqual({});
  });
});

describe("what is sent", () => {
  it("confirms a repository by its name, as the server checks it", () => {
    const form = { ...formFrom(folder(), "octocat"), owner: " octocat ", repo: "tennis ", confirmed: true };
    expect(connectRequest(form)).toEqual({ create: "octocat/tennis", confirm: "octocat/tennis" });
    expect(connectRequest({ ...form, confirmed: false })).toEqual({ create: "octocat/tennis", confirm: "" });
    expect(connectRequest({ ...form, github: "remote", remote: " https://github.com/o/r.git " })).toEqual({ remote: "https://github.com/o/r.git" });
    expect(connectRequest({ ...form, github: "origin" })).toEqual({});
    expect(connectRequest({ ...form, github: "later" })).toBeNull();
  });
  it("trims the form, and leaves out what is decided of nothing", () => {
    const form: NewForm = { ...formFrom(folder(), "octocat"), name: " Tennis ", integration: " develop ", decided: { root: "  ", backend: " Go " }, contract: " api/ " };
    expect(newRequest(form)).toMatchObject({ name: "Tennis", integration: "develop", decided: { backend: "Go" }, contract: "api/" });
    expect(newRequest(form)).not.toHaveProperty("github");
  });
});

describe("plan", () => {
  it("says every step from nothing to GitHub", () => {
    const form = { ...formFrom(folder(), "octocat"), confirmed: true };
    const steps = plan(form, folder());
    expect(steps[0]).toContain("建立資料夾");
    expect(steps.some((s) => s.includes("git repo，第一個分支叫 main"))).toBe(true);
    expect(steps.some((s) => s.includes("從 main 建出 develop"))).toBe(true);
    expect(steps.some((s) => s.includes("私人 repo octocat/tennis"))).toBe(true);
    expect(steps.at(-1)).toBe("推上 main 和 develop");
  });
  it("says a person's own changes are not touched, and a skeleton is written", () => {
    const view = folder({ exists: true, empty: false, git: { ...git, dirty: true, branches: ["main", "develop"] } });
    const steps = plan({ ...formFrom(view, ""), preset: "godot-go", skeleton: true }, view);
    expect(steps.some((s) => s.includes("骨架：backend/、frontend/"))).toBe(true);
    expect(steps.some((s) => s.includes("還沒 commit 的改動不會動"))).toBe(true);
    expect(steps.some((s) => s.includes("建出 develop"))).toBe(false);
    expect(steps.at(-1)).toContain("先不連 GitHub");
  });
  it("only adds a folder that is ready", () => {
    const view = folder({ exists: true, awk: true, ready: true, git: { ...git, origin: "https://github.com/o/r.git" } });
    const steps = plan(formFrom(view, "octocat"), view);
    expect(steps[0]).toContain("直接加進工作台");
    expect(steps.at(-1)).toContain("origin 還沒有的分支");
  });
});

describe("the steps of a connection", () => {
  it("are the ones the choice takes", () => {
    expect(connectSteps("create", "main", "develop").map((s) => s.key)).toEqual(["check", "create", "push main", "push develop"]);
    expect(connectSteps("remote", "main", "main").map((s) => s.key)).toEqual(["check", "remote", "push main"]);
    expect(connectSteps("origin", "main", "develop").map((s) => s.key)).toEqual(["check", "push main", "push develop"]);
    expect(trunks("", "develop")).toEqual(["develop"]);
  });
  it("say where a record is", () => {
    const steps = connectSteps("create", "main", "develop");
    expect(stepIndex(record({ step: "push main" }), steps)).toBe(2);
    expect(stepIndex(record({ state: "done", step: "done" }), steps)).toBe(4);
    expect(stepIndex(record({ step: "elsewhere" }), steps)).toBe(0);
  });
});

describe("the words of a failure", () => {
  it("has words for every refusal and every way a connection stops", () => {
    for (const code of ["path", "parent", "file", "old", "config", "files", "inside", "branch", "detached"] as const) expect(REFUSAL[code]).toBeTruthy();
    expect(setupFailure("identity")).toContain("git config --global user.name");
    expect(setupFailure("files")).toBe(REFUSAL.files);
    expect(connectFailure("auth")).toContain("gh auth setup-git");
    expect(connectFailure("login")).toContain("gh auth login");
    for (const why of ["gh", "exists", "origin", "no-origin", "push", "branch", "repo", "config", "create", "stopped", "error"]) expect(connectFailure(why)).toBeTruthy();
  });
});
