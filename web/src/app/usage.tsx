// What the agents used, against what they may spend (engine.budget): the
// run's on the run page, a ticket's on its sheet.
import { Gauge } from "lucide-react";
import { Panel, PanelHead } from "@/components/bits";
import { useProject } from "@/app/project";
import type { EngineView, Lane, TraceEvent } from "@/lib/api";
import { budgetUse, budgetWords, ROLES, spendWords, spentWords, type BudgetUse } from "@/lib/engine";
import { href } from "@/lib/router";
import { cn } from "@/lib/utils";
import { eventKey, when } from "@/lib/words";

/** Bars say how much of each bound of a budget was used: amber near it, red at it. */
function Bars({ uses }: { uses: BudgetUse[] }) {
  return (
    <ul className="grid gap-2.5">
      {uses.map((u) => {
        const percent = Math.min(100, Math.round(u.ratio * 100));
        const tone = u.ratio >= 1 ? "bg-destructive" : u.ratio >= 0.8 ? "bg-caution" : "bg-ring";
        return (
          <li key={u.what} className="grid gap-1" data-budget={u.what}>
            <div className="flex items-baseline justify-between gap-2 text-[13.5px]">
              <span className="font-bold">{u.what}</span>
              <span className={cn("tnum", u.ratio >= 1 && "font-bold text-destructive")}>
                {u.used}／{u.bound}
              </span>
            </div>
            <div
              role="meter"
              aria-label={`${u.what}用了多少`}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={percent}
              aria-valuetext={`${u.used}，上限 ${u.bound}`}
              className="h-2 overflow-hidden rounded-full bg-muted"
            >
              <div className={cn("h-full rounded-full", tone)} style={{ width: `${percent}%` }} />
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** RunUsage says what this run's agents used (the last run's, when none goes), against the run's budget. */
export function RunUsage({ view, going }: { view?: EngineView; going: boolean }) {
  const { project } = useProject();
  if (!view?.run) return null;
  const spent = view.run.spent;
  const budget = view.budget;
  const which = going ? "這一輪" : "上一輪";
  const uses = budgetUse(spent, budget?.run_usd ?? 0, budget?.run_minutes ?? 0);
  return (
    <Panel data-usage="run">
      <PanelHead
        title="AI 用量"
        sub={`${which}的執行者、審查與解衝突加起來。`}
        right={
          <a href={href({ project: project.id, page: "calls", rest: [] })} className="text-[13px] font-bold text-ring underline-offset-4 hover:underline">
            每一次 AI 呼叫
          </a>
        }
      />
      <div className="grid gap-3 px-5 pb-5 text-[14px] leading-relaxed">
        {spent && spent.runs > 0 ? (
          <p>
            {which}用了 {spentWords(spent)}。
          </p>
        ) : (
          <p className="text-muted-foreground">{which}還沒有用到 AI。</p>
        )}
        {uses.length > 0 ? (
          <Bars uses={uses} />
        ) : (
          <p className="text-[13px] text-muted-foreground">
            沒有設每一輪的預算。要設，到
            <a href={href({ project: project.id, page: "settings", rest: [] })} className="mx-0.5 text-ring underline-offset-4 hover:underline">
              設定
            </a>
            的「預算與異常」。
          </p>
        )}
      </div>
    </Panel>
  );
}

/** laneUsageWords says shortly what a ticket's agents used, for its row: nothing when none ran. */
export function laneUsageWords(lane: Lane, view: EngineView): string {
  if (!lane.spent || lane.spent.runs === 0) return "";
  const bound = budgetWords(view.budget?.lane_usd ?? 0, view.budget?.lane_minutes ?? 0);
  return `AI 用了 ${spentWords(lane.spent)}${bound ? `（每張工單的預算：${bound}）` : ""}`;
}

/** LaneUsage is a ticket's part of the sheet: what its agents used over its life, against each ticket's budget, and each run of them in the last run. */
export function LaneUsage({ lane, view, history }: { lane: Lane; view?: EngineView; history: TraceEvent[] }) {
  const { project } = useProject();
  const runs = history.filter((e) => e.type === "lane_spend");
  if (!lane.spent && runs.length === 0) return null;
  const uses = budgetUse(lane.spent, view?.budget?.lane_usd ?? 0, view?.budget?.lane_minutes ?? 0);
  return (
    <section className="mb-6 grid gap-3 rounded-lg border border-border p-4" data-usage="lane">
      <div className="flex items-center gap-2 text-[15px] font-extrabold">
        <Gauge className="size-4" aria-hidden />
        AI 用量
        <a href={href({ project: project.id, page: "calls", rest: ["issue", String(lane.issue)] })} className="ml-auto text-[13px] font-bold text-ring underline-offset-4 hover:underline">
          這張工單的每一次 AI 呼叫
        </a>
      </div>
      {lane.spent && <p className="text-[14px] leading-relaxed">這張工單到現在用了 {spentWords(lane.spent)}。</p>}
      {uses.length > 0 && <Bars uses={uses} />}
      {runs.length > 0 && (
        <div>
          <div className="text-[13px] font-bold text-muted-foreground">上一輪的每一次</div>
          <ul className="mt-1.5 grid gap-1.5 text-[13.5px]">
            {runs.map((e) => {
              const role = String(e.data?.role ?? "");
              const tool = [e.data?.backend, e.data?.model].filter(Boolean).join(" ");
              return (
                <li key={eventKey(e)} className="flex flex-wrap items-baseline gap-x-2">
                  <span className="font-bold">{ROLES[role] ?? role}</span>
                  {tool && <span className="text-muted-foreground">{tool}</span>}
                  <span>{spendWords(e.data)}</span>
                  <time dateTime={e.ts} className="ml-auto text-[12.5px] text-muted-foreground tnum">
                    {when(e.ts)}
                  </time>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </section>
  );
}
