import { useEffect, useMemo, useState } from "react";
import { CloudUpload, ExternalLink, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { PageHead, Panel, PanelHead, Problem } from "@/components/bits";
import { useProject } from "@/app/project";
import { href } from "@/lib/router";
import { connectRequest, githubProblems, newProject, slug, trunks, type GitHubView } from "@/lib/newproject";
import { ConnectProgress } from "./ConnectProgress";
import { GitHubPart, type GitHubFields } from "./GitHubPart";
import { useConnection } from "./useConnection";

/**
 * ConnectPage puts a project that is set up on GitHub: the GitHub part of
 * the new project's form, for a project made without it or whose branches
 * are not on origin yet.
 */
export function ConnectPage() {
  const { project, connectMoved } = useProject();
  const connection = useConnection(project.id, connectMoved);
  const view = connection.view;
  const [github, setGitHub] = useState<GitHubView>();
  const [fields, setFields] = useState<GitHubFields>({ github: "later", owner: "", repo: slug(project.name), remote: "", confirmed: false });
  const [problem, setProblem] = useState("");
  const [sending, setSending] = useState(false);
  // The choice the connection on the page was started with.
  const [started, setStarted] = useState<GitHubFields["github"]>();
  // A connection that stopped, put aside to change the choice.
  const [dismissed, setDismissed] = useState<string>();

  useEffect(() => {
    newProject
      .github()
      .then(setGitHub)
      .catch(() => setGitHub({ installed: false, user: "" }));
  }, []);

  // What the form starts with follows what the project and gh say.
  useEffect(() => {
    if (!view) return;
    setFields((f) => {
      if (view.origin) return f.github === "later" ? { ...f, github: "origin" } : f;
      if (github?.user && !f.owner) return { ...f, owner: github.user, github: f.github === "later" ? "create" : f.github };
      return f;
    });
  }, [view, github]);

  const problems = useMemo(() => githubProblems(fields), [fields]);
  const record = view?.record ?? null;
  const release = view?.release ?? "";
  const integration = view?.integration ?? "";
  const body = connectRequest(fields);
  const following = connection.working || (!!record && record.updated !== dismissed);

  async function send() {
    if (!body) return;
    setSending(true);
    setProblem("");
    try {
      await connection.start(body);
      setStarted(fields.github);
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setSending(false);
    }
  }

  // A record from an earlier visit was started with a choice this page does
  // not know: its steps follow what the record did.
  const choice = started ?? (record?.created ? "create" : view?.origin ? "origin" : fields.github);

  return (
    <div className="max-w-[860px]">
      <PageHead title="連上 GitHub" sub="工單是 GitHub 的 issue，程式透過 pull request 合併：開工前，專案要在 GitHub 上有 repo，發版分支與整合分支也要在那裡。" />
      {connection.error && <Problem title="讀不到專案的狀態">{connection.error.message}</Problem>}
      {!view && !connection.error && <Skeleton className="h-40" />}
      {view && view.origin && !following && (
        <Panel className="mb-5" data-origin>
          <PanelHead title="已經接上 GitHub" />
          <div className="px-5 pb-5 text-[14.5px]">
            <p className="break-all">
              origin 是 <span className="font-mono">{view.origin}</span>
              {view.repo && (
                <a href={`https://github.com/${view.repo}`} target="_blank" rel="noreferrer" className="ml-2 inline-flex items-center gap-1 font-bold text-ring underline-offset-4 hover:underline">
                  在 GitHub 上看 <ExternalLink className="size-3.5" aria-hidden />
                </a>
              )}
            </p>
            <p className="mt-2 text-ink2">如果健康檢查說 GitHub 上少了 {trunks(release, integration).join(" 或 ")} 分支，按下面的「推上分支」：只推那裡還沒有的，已經有的不會動。</p>
          </div>
        </Panel>
      )}
      {view && !following && (
        <Panel className="mb-5">
          <PanelHead title={view.origin ? "推上分支" : "怎麼連上"} />
          <div className="grid gap-4 px-5 pb-5">
            <GitHubPart fields={fields} onChange={(c) => setFields((f) => ({ ...f, ...c }))} github={github} origin={view.origin || undefined} problems={problems} laterText="現在不做。這一頁之後隨時可以回來。" />
            {fields.github !== "later" && (
              <div className="flex flex-wrap items-center gap-3">
                <Button onClick={send} disabled={sending || Object.keys(problems).length > 0} data-connect>
                  {sending ? <Loader2 className="animate-spin" aria-hidden /> : <CloudUpload aria-hidden />} {view.origin ? "推上分支" : "連上 GitHub"}
                </Button>
                {Object.values(problems)[0] && <span className="text-[13.5px] text-muted-foreground">{Object.values(problems)[0]}</span>}
              </div>
            )}
            {problem && (
              <p role="alert" className="text-[13.5px] text-destructive">
                沒能開始：{problem}
              </p>
            )}
          </div>
        </Panel>
      )}
      {view && following && (
        <Panel className="mb-5" data-new-progress="connect">
          <PanelHead title={record?.state === "done" ? "連上 GitHub 了" : record?.state === "failed" || record?.state === "stopped" ? "還沒連上 GitHub" : "正在連上 GitHub…"} sub={record?.state === "working" || !record ? "關掉工作台也會繼續做完。" : undefined} />
          <div className="px-5 pb-5">
            <ConnectProgress
              record={record}
              choice={choice}
              release={release}
              integration={integration}
              retrying={sending}
              onRetry={() => {
                // Again as it was asked: a repository made already is not
                // made again, a branch pushed is not pushed again.
                if (record?.created || view.origin) void retryWith({});
                else void send();
              }}
            />
            {(record?.state === "failed" || record?.state === "stopped") && (
              <Button
                variant="outline"
                className="mt-3"
                onClick={() => {
                  setDismissed(record.updated);
                  setStarted(undefined);
                }}
                data-change-choice
              >
                改一下選項
              </Button>
            )}
            {record?.state === "done" && (
              <div className="mt-5 flex flex-wrap gap-2 border-t border-border pt-4">
                <Button asChild>
                  <a href={href({ project: project.id, page: "health", rest: [] })}>到健康檢查看看</a>
                </Button>
                <Button asChild variant="outline">
                  <a href={href({ project: project.id, page: "overview", rest: [] })}>回總覽</a>
                </Button>
              </div>
            )}
          </div>
        </Panel>
      )}
    </div>
  );

  async function retryWith(b: Parameters<typeof connection.start>[0]) {
    setSending(true);
    setProblem("");
    try {
      await connection.start(b);
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setSending(false);
    }
  }
}
