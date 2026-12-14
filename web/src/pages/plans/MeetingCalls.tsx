import { useEffect, useState } from "react";
import { ArrowRight, Loader2 } from "lucide-react";
import { Panel, PanelHead } from "@/components/bits";
import { useProject } from "@/app/project";
import { callsAPI, durationWords, elapsed, groupCost, kindWords, stepWords, tokens, usdWords, type CallRecord } from "@/lib/calls";
import { useResource } from "@/lib/resource";
import { href, navigate } from "@/lib/router";
import { cn } from "@/lib/utils";
import { CallSheet, callsRest, GroupTable, useRoleName } from "@/pages/calls/CallsPage";
import { Findings, spanWords, thinkingTotal, Timeline } from "@/pages/calls/insight";

/** BY_MEETING are how the meeting's calls are added up on its page. */
const BY_MEETING = [
  { key: "kind", label: "每種步驟" },
  { key: "role", label: "每個角色" },
  { key: "step", label: "每一步" },
] as const;

/**
 * MeetingCalls is what a plan's meeting used of the AI: the cost, the time and the tokens so far, how long it took from
 * its first call to its last, what of it was of no use; what could be done better; when its calls ran; by kind of step,
 * by role or by step; and the calls under way, which say what the meeting is doing now. It reads the project's record of
 * model calls, which holds the calls of meetings held since the record began.
 */
export function MeetingCalls({ planId, topics = [] }: { planId: string; topics?: { id: string; title: string }[] }) {
  const { project, callsMoved } = useProject();
  const roleName = useRoleName();
  const topicName = (id: string) => topics.find((t) => t.id === id)?.title ?? id;
  const say = (step: string) => stepWords(step, (r) => roleName(r), topicName);
  const kindName = (k: string) => kindWords(k, (r) => roleName(r));
  const [by, setBy] = useState<(typeof BY_MEETING)[number]["key"]>("kind");
  const [open, setOpen] = useState<string | null>(null);
  const stats = useResource(() => callsAPI.stats(project.id, { plan: planId }, by), [project.id, planId, by]);
  const list = useResource(() => callsAPI.list(project.id, { plan: planId }, 2000), [project.id, planId]);
  const reloadStats = stats.reload;
  const reloadList = list.reload;
  useEffect(() => {
    if (callsMoved === 0) return;
    reloadStats();
    reloadList();
  }, [callsMoved, reloadStats, reloadList]);
  const all = list.data?.calls ?? [];
  const under = all.filter((c) => c.status === "running");
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (under.length === 0) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [under.length]);

  const totals = stats.data?.totals;
  const span = list.data?.span;
  const thinking = totals ? thinkingTotal(totals) : null;
  // The page of calls, narrowed to the ones a finding rests on.
  const callsOf = (ids: string[]) => navigate(href({ project: project.id, page: "calls", rest: callsRest({ plan: planId, ids }) }));
  return (
    <Panel data-section="meeting-calls">
      <PanelHead
        title="這場會用的 AI"
        sub={totals && totals.calls > 0 ? `${totals.calls} 次呼叫` : undefined}
        right={
          <a href={href({ project: project.id, page: "calls", rest: ["plan", planId] })} className="inline-flex items-center gap-1 text-[13px] font-bold text-ring underline-offset-4 hover:underline">
            每一次 <ArrowRight className="size-3.5" aria-hidden />
          </a>
        }
      />
      {stats.error && !stats.data ? (
        <p className="px-5 pb-5 text-[13.5px] text-destructive">讀不到呼叫的紀錄：{stats.error.message}</p>
      ) : !totals ? (
        <p className="px-5 pb-5 text-[13.5px] text-muted-foreground">讀取中…</p>
      ) : totals.calls === 0 ? (
        <p className="px-5 pb-5 text-[13.5px] leading-relaxed text-muted-foreground">還沒有這場會的呼叫紀錄。接著開會之後，每一次問角色都會記在這裡：花多久、多少 token、多少錢。</p>
      ) : (
        <div className="grid gap-4 pb-1">
          <dl className="grid grid-cols-3 gap-2 px-5 text-center" data-meeting-totals>
            {[
              ["花費", groupCost(totals).split("，")[0]],
              ["AI 跑的時間", durationWords(totals.ms)],
              ["token", `${tokens(totals.input + totals.cached + totals.output)}`],
            ].map(([label, value]) => (
              <div key={label} className="min-w-0 rounded-lg bg-muted/60 px-2 py-2.5">
                <dd className="break-words text-[16px] font-black leading-tight tnum">{value}</dd>
                <dt className="mt-0.5 text-[12px] text-muted-foreground">{label}</dt>
              </div>
            ))}
          </dl>
          <ul className="grid gap-0.5 px-5 text-[13px] text-ink2" data-meeting-facts>
            {span && <li>{spanWords(span.ms, span.most)}</li>}
            {thinking !== null && <li>寫出的 token 有 {thinking}% 是思考</li>}
            <li className={cn(totals.wasted > 0 && "font-bold text-destructive")}>
              {totals.wasted > 0
                ? `白做 ${totals.wasted} 次：${durationWords(totals.wasted_ms)}、${usdWords(totals.wasted_usd)}`
                : "每一次的答案都用上了"}
            </li>
          </ul>
          {under.length > 0 && (
            <div className="grid gap-1.5 px-5" data-under-way>
              <div className="text-[13px] font-bold text-muted-foreground">現在在跑</div>
              <ul className="grid gap-1">
                {under.map((c: CallRecord) => (
                  <li key={c.id}>
                    <button type="button" onClick={() => setOpen(c.id)} className="flex w-full cursor-pointer items-start gap-2 rounded-md px-1 py-0.5 text-left text-[13px] hover:bg-muted/60">
                      <Loader2 className="mt-0.5 size-3.5 shrink-0 animate-spin text-live" aria-hidden />
                      <span className="min-w-0 flex-1">
                        <span className="font-bold">{roleName(c.for.role)}</span>
                        <span className="block break-words text-[12.5px] text-muted-foreground">{c.for.step ? say(c.for.step) : ""}</span>
                      </span>
                      <span className="shrink-0 text-muted-foreground tnum">{durationWords(elapsed(c, now))}</span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {list.data && list.data.findings.length > 0 && (
            <div className="grid gap-1.5" data-meeting-findings>
              <div className="px-5 text-[13px] font-bold text-muted-foreground">可以改善的地方</div>
              <Findings findings={list.data.findings} kindName={kindName} onShow={callsOf} limit={3} />
            </div>
          )}
          {all.length > 0 && (
            <div className="grid gap-1.5" data-meeting-timeline>
              <div className="px-5 text-[13px] font-bold text-muted-foreground">時間軸</div>
              <Timeline calls={all} now={now} roleName={roleName} onOpen={(id) => setOpen(id)} compact />
            </div>
          )}
          <div className="flex flex-wrap gap-1 px-5" role="group" aria-label="怎麼加起來看">
            {BY_MEETING.map((k) => (
              <button
                key={k.key}
                type="button"
                aria-pressed={by === k.key}
                onClick={() => setBy(k.key)}
                className={cn("rounded-md px-2.5 py-1 text-[13px] font-bold", by === k.key ? "bg-foreground text-background" : "bg-muted text-ink2 ring-1 ring-inset ring-border hover:bg-muted/70")}
              >
                {k.label}
              </button>
            ))}
          </div>
          {stats.data && (
            <GroupTable
              compact
              groups={stats.data.groups}
              by={by}
              nameOf={(k) => (by === "role" ? roleName(k) : by === "kind" ? kindName(k) : say(k))}
            />
          )}
        </div>
      )}
      <CallSheet id={open} onClose={() => setOpen(null)} />
    </Panel>
  );
}
