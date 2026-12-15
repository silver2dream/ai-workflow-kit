import { useEffect } from "react";
import { CircleCheck, CircleX, RefreshCw, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PageHead, Panel, PanelHead, Problem, Tag } from "@/components/bits";
import { useProject } from "@/app/project";
import { useOnboarding } from "@/onboarding/state";
import { api } from "@/lib/api";
import { useResource } from "@/lib/resource";
import { cn } from "@/lib/utils";
import { Checks } from "@/pages/health/CheckList";

/** Health is `awkit doctor`, both halves: what a run needs, and what earlier runs left behind. */
export function HealthPage() {
  const { project } = useProject();
  const { mark } = useOnboarding();
  const health = useResource(() => api.health(project.id), [project.id]);
  useEffect(() => {
    if (health.data) mark("health");
  }, [health.data, mark]);

  const all = [...(health.data?.setup ?? []), ...(health.data?.state ?? [])];
  const bad = all.filter((c) => c.status === "error").length;
  const warn = all.filter((c) => c.status === "warning").length;

  return (
    <>
      <PageHead
        title="健康檢查"
        sub="開工前，工作需要的東西都在嗎：GitHub、Claude Code、執行環境、設定、分支；以及之前的工作留下了什麼。和終端機的 awkit doctor 是同一套檢查。"
        right={
          <Button variant="outline" onClick={health.reload} disabled={health.loading}>
            <RefreshCw className={cn(health.loading && "animate-spin")} aria-hidden /> 重新檢查
          </Button>
        }
      />
      {health.error && <Problem title="檢查跑不完">{health.error.message}</Problem>}
      {health.loading && !health.data && <p className="mb-4 text-[14px] text-muted-foreground">檢查中，要問 GitHub 和 Docker，可能要十幾秒…</p>}
      {health.data && (
        <div className="mb-4 flex flex-wrap items-center gap-2">
          {bad === 0 && warn === 0 && (
            <Tag tone="go" icon={CircleCheck}>
              全部正常，可以開始工作
            </Tag>
          )}
          {bad > 0 && (
            <Tag tone="stop" icon={CircleX}>
              {bad} 個要先處理，工作才能開始
            </Tag>
          )}
          {warn > 0 && (
            <Tag tone="caution" icon={TriangleAlert}>
              {warn} 個提醒
            </Tag>
          )}
        </div>
      )}
      <div className="grid gap-5" data-tour="health">
        <Panel>
          <PanelHead title="工作需要的" sub="工具、執行環境、設定、GitHub 上的 repository 與分支" />
          <Checks checks={health.data?.setup} loading={health.loading} onChanged={health.reload} />
        </Panel>
        <Panel>
          <PanelHead title="之前的工作留下的" sub="上一輪沒收拾的東西；能清的，每一項都有「清掉」" />
          <Checks checks={health.data?.state} loading={health.loading} onChanged={health.reload} />
        </Panel>
      </div>
    </>
  );
}
