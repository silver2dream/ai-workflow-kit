import { useEffect, useState } from "react";
import { GitBranch, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { useProject } from "@/app/project";
import { api, type ApiError, type TreeView } from "@/lib/api";

/** The settings files, as a person knows them. */
const SETTINGS_WORDS: Record<string, string> = {
  ".ai/roster.yaml": "議會的角色",
  ".ai/config.yaml": "專案設定",
};

/** What the notice says about a project folder, or null when there is nothing to say. */
export interface TreeWords {
  title: string;
  body: string;
  action: string;
  /** Why the action cannot be taken now, when it cannot. */
  blocked?: string;
}

function settingsWords(view: TreeView): string {
  const words = view.settings.map((file) => SETTINGS_WORDS[file] ?? file);
  return words.length ? `（${words.join("、")}）` : "";
}

/** treeWords says what the page tells about where the project folder is; null when it is where the settings page's changes reach it. */
export function treeWords(view: TreeView): TreeWords | null {
  if (!view.known) return null;
  const on = view.branch || "一個沒有名字的 commit";
  const into = view.integration;
  let words: TreeWords;
  if (view.branch !== into) {
    words = {
      title: `專案資料夾在 ${on}，不在 ${into}`,
      body:
        `設定頁存的修改會合併進 ${into}，但資料夾現在在 ${on}，所以開會、開工讀到的還是 ${on} 上的舊設定${settingsWords(view)}。` +
        `切到 ${into} 之後，新開的會就會用設定頁上的角色；已經開過的會照舊用它開始時的角色。`,
      action: `切到 ${into} 並更新`,
    };
  } else if (view.settings.length > 0) {
    words = {
      title: `${into} 上有新的設定還沒進專案資料夾`,
      body:
        `GitHub 上的 ${into} 有新的設定${settingsWords(view)}，資料夾裡還是舊的，所以開會、開工讀到的還是舊設定。` +
        `更新之後，新開的會就會用新的設定；已經開過的會照舊用它開始時的角色。`,
      action: `更新到最新的 ${into}`,
    };
  } else {
    return null;
  }
  switch (view.busy?.kind) {
    case "run":
      words.blocked = "專案裡有工作正在跑，先停下來才能切換。";
      break;
    case "meeting":
      words.blocked = "議會正在開會，先暫停才能切換。";
      break;
    case "approval":
      words.blocked = "有規劃正在核可，等它做完再切換。";
      break;
    case "settings":
      words.blocked = "設定正在套用，等它做完再切換。";
      break;
  }
  return words;
}

/** syncProblem says why the folder was not brought to the integration branch, by what the workbench answered. */
export function syncProblem(view: TreeView, code: string | undefined): string {
  const on = view.branch || "這個 commit";
  const into = view.integration;
  switch (code) {
    case "ahead":
      return `${on} 上有 ${into} 沒有的 commit，切過去這些檔案會從資料夾裡不見。先用 PR 把它們合併進 ${into}，再切換。`;
    case "switch":
      return `git 沒有切換：資料夾裡有改到一半的檔案，切過去會蓋掉它們。先 commit 或還原這些修改，再試一次。`;
    case "diverged":
      return `這台電腦上的 ${into} 有 GitHub 上沒有的 commit，沒辦法直接更新到 GitHub 上的版本。`;
    case "fetch":
      return "連不上 GitHub，檢查網路後再試一次。";
    case "noorigin":
      return `GitHub 上還沒有 ${into}：先把專案連上 GitHub。`;
    case "busy":
      return "專案裡有工作、會議或設定正在進行，等它停下來再切換。";
    default:
      return "沒有切換成功。";
  }
}

/**
 * TreeNotice tells that the project folder is not where the settings page's
 * changes reach it, and brings it there when the person asks. It reads the
 * folder again each time a page that shows it opens.
 */
export function TreeNotice({ onSynced }: { onSynced?: () => void }) {
  const { project, tree, roster } = useProject();
  const [syncing, setSyncing] = useState(false);
  const [problem, setProblem] = useState<{ text: string; said: string } | null>(null);
  const reloadTree = tree.reload;
  useEffect(() => {
    reloadTree();
  }, [reloadTree]);

  const view = tree.data;
  const words = view ? treeWords(view) : null;
  if (!view || !words) return null;

  async function sync() {
    if (!view) return;
    setSyncing(true);
    setProblem(null);
    try {
      const now = await api.syncTree(project.id);
      toast.success(`專案資料夾在最新的 ${now.integration} 上了`, { description: "新開的會會用設定頁上的角色。" });
      tree.reload();
      roster.reload();
      onSynced?.();
    } catch (e) {
      const error = e as ApiError;
      setProblem({ text: syncProblem(view, error.code), said: error.message });
      tree.reload();
    } finally {
      setSyncing(false);
    }
  }

  return (
    <div role="status" data-tree-notice className="flex gap-2.5 rounded-lg border-l-4 border-caution bg-caution/10 px-4 py-3 text-[14px] leading-relaxed">
      <GitBranch className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
      <div className="grid min-w-0 gap-2">
        <div className="font-bold">{words.title}</div>
        <p className="text-ink2">{words.body}</p>
        <div className="flex flex-wrap items-center gap-3">
          <Button size="sm" onClick={sync} disabled={syncing || !!words.blocked}>
            {syncing ? <Loader2 className="animate-spin" aria-hidden /> : <GitBranch aria-hidden />} {words.action}
          </Button>
          {words.blocked && <span className="text-[13.5px] text-muted-foreground">{words.blocked}</span>}
        </div>
        {problem && (
          <div role="alert" className="grid gap-1">
            <p className="font-bold text-destructive">{problem.text}</p>
            <details className="text-[13px]">
              <summary className="cursor-pointer font-bold text-muted-foreground">原文</summary>
              <pre className="mt-1 whitespace-pre-wrap break-words rounded-md bg-muted px-3 py-2 font-mono text-[12px] text-ink2">{problem.said}</pre>
            </details>
          </div>
        )}
      </div>
    </div>
  );
}
