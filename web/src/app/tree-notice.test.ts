import { describe, expect, it } from "vitest";
import type { TreeView } from "@/lib/api";
import { syncProblem, treeWords } from "./tree-notice";

const onMain: TreeView = {
  branch: "main",
  integration: "develop",
  known: true,
  origin: true,
  behind: 2,
  ahead: 0,
  settings: [".ai/roster.yaml", ".ai/config.yaml"],
};

describe("treeWords", () => {
  it("tells that the folder is on another branch, and what it misses", () => {
    const words = treeWords(onMain);
    expect(words?.title).toBe("專案資料夾在 main，不在 develop");
    expect(words?.body).toContain("舊設定（議會的角色、專案設定）");
    expect(words?.body).toContain("已經開過的會照舊用它開始時的角色");
    expect(words?.action).toBe("切到 develop 並更新");
    expect(words?.blocked).toBeUndefined();
  });

  it("says so on another branch even when the settings are the same", () => {
    const words = treeWords({ ...onMain, settings: [] });
    expect(words?.title).toBe("專案資料夾在 main，不在 develop");
    expect(words?.body).not.toContain("（");
  });

  it("tells that the integration branch has settings the folder lacks", () => {
    const words = treeWords({ ...onMain, branch: "develop", settings: [".ai/roster.yaml"] });
    expect(words?.title).toBe("develop 上有新的設定還沒進專案資料夾");
    expect(words?.body).toContain("（議會的角色）");
    expect(words?.action).toBe("更新到最新的 develop");
  });

  it("says nothing when the folder is where the settings reach it, or there is nothing to compare with", () => {
    expect(treeWords({ ...onMain, branch: "develop", settings: [], behind: 3 })).toBeNull();
    expect(treeWords({ ...onMain, known: false })).toBeNull();
  });

  it("names a folder on no branch", () => {
    expect(treeWords({ ...onMain, branch: "" })?.title).toBe("專案資料夾在 一個沒有名字的 commit，不在 develop");
  });

  it("says why the switch waits", () => {
    expect(treeWords({ ...onMain, busy: { kind: "meeting", plan: "p1" } })?.blocked).toBe("議會正在開會，先暫停才能切換。");
    expect(treeWords({ ...onMain, busy: { kind: "run" } })?.blocked).toContain("先停下來");
    expect(treeWords({ ...onMain, busy: { kind: "approval", plan: "p1" } })?.blocked).toContain("核可");
    expect(treeWords({ ...onMain, busy: { kind: "settings" } })?.blocked).toContain("設定正在套用");
  });
});

describe("syncProblem", () => {
  it("says each refusal in the person's words", () => {
    expect(syncProblem(onMain, "ahead")).toContain("main 上有 develop 沒有的 commit");
    expect(syncProblem(onMain, "switch")).toContain("改到一半的檔案");
    expect(syncProblem(onMain, "diverged")).toContain("這台電腦上的 develop");
    expect(syncProblem(onMain, "fetch")).toContain("連不上 GitHub");
    expect(syncProblem(onMain, "noorigin")).toContain("GitHub 上還沒有 develop");
    expect(syncProblem(onMain, "busy")).toContain("等它停下來");
    expect(syncProblem(onMain, undefined)).toBe("沒有切換成功。");
  });
});
