// What the record of model calls shows of where the time and the money went: what could be done better, how a call's
// time went, when the calls of a meeting or a ticket ran, and what a call read and what became of its answer.
import { useState } from "react";
import { Lightbulb, Loader2 } from "lucide-react";
import { Tag } from "@/components/bits";
import {
  bytesWords,
  DENIED_BY,
  durationWords,
  elapsed,
  fileOutWords,
  findingWords,
  phaseParts,
  share,
  stepWords,
  thinkingShare,
  timeScale,
  timelineLanes,
  GAP_MS,
  tookWords,
  TOOL_STATUSES,
  toolElapsed,
  toolsWords,
  toolTarget,
  WASTE,
  wasteOf,
  type CallFinding,
  type CallRecord,
  type CallTool,
  type PhasePart,
} from "@/lib/calls";
import { cn } from "@/lib/utils";

/** PHASE_COLOR is the color of a part of a call's time. */
export const PHASE_COLOR: Record<PhasePart["key"], string> = {
  thinking: "bg-review",
  writing: "bg-go",
  tools: "bg-signal",
  other: "bg-muted-foreground/35",
};

/** Findings are what the calls show could be done better, each with its numbers and the way to the calls it rests on. */
export function Findings({
  findings,
  kindName,
  onShow,
  limit,
}: {
  findings: CallFinding[];
  kindName: (kind: string) => string;
  onShow: (ids: string[]) => void;
  limit?: number;
}) {
  if (findings.length === 0)
    return (
      <p className="px-5 pb-5 text-[13.5px] text-muted-foreground" data-findings="none">
        這些呼叫看不出要改善的地方：沒有白做的、沒有一步大多在思考、沒有超過 15 分鐘的、沒有整份被反覆帶進題目的文件；工具沒有跑很久的、一直失敗或被擋下的，也沒有一讀再讀的檔案。
      </p>
    );
  const shown = limit ? findings.slice(0, limit) : findings;
  return (
    <ul className="grid gap-2.5 px-5 pb-5" data-findings>
      {shown.map((f) => {
        const words = findingWords(f, kindName);
        return (
          <li
            key={`${f.kind}|${f.key}`}
            className="grid gap-1 rounded-lg bg-muted/50 px-3.5 py-3 ring-1 ring-inset ring-border"
            data-finding={f.kind}
          >
            <div className="flex items-start gap-2">
              <Lightbulb className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
              <span className="min-w-0 flex-1 break-words text-[14px] font-bold">{words.title}</span>
            </div>
            <div className="pl-6 text-[13px] text-muted-foreground tnum">{words.numbers}</div>
            {words.advice && <div className="pl-6 text-[13px] leading-relaxed text-ink2">{words.advice}</div>}
            {f.why && f.why.length > 0 && (
              <ul className="grid gap-0.5 pl-6">
                {f.why.map((why) => (
                  <li key={why} className="break-words font-mono text-[12px] text-ink2">
                    {why}
                  </li>
                ))}
              </ul>
            )}
            <div className="pl-6">
              <button
                type="button"
                onClick={() => onShow(f.calls)}
                className="text-[13px] font-bold text-ring underline-offset-4 hover:underline"
              >
                看這 {f.calls.length} 次
              </button>
            </div>
          </li>
        );
      })}
      {limit && findings.length > limit && (
        <li className="text-[13px] text-muted-foreground">還有 {findings.length - limit} 條，在「AI 呼叫」頁。</li>
      )}
    </ul>
  );
}

/** PhaseBar shows how a call's time went: a bar of its parts, and, unless small, what each took. */
export function PhaseBar({ call, small }: { call: CallRecord; small?: boolean }) {
  const parts = phaseParts(call.ms ?? 0, call.phases);
  if (!parts || !call.ms) return null;
  const total = parts.reduce((sum, p) => sum + p.ms, 0) || 1;
  return (
    <span className={cn("grid gap-1", small ? "w-full max-w-[260px]" : "w-full")} data-phases>
      <span
        className={cn("flex w-full overflow-hidden rounded-full bg-muted", small ? "h-1.5" : "h-2.5")}
        role="img"
        aria-label={parts.map((p) => `${p.label} ${durationWords(p.ms)}`).join("，")}
      >
        {parts
          .filter((p) => p.ms > 0)
          .map((p) => (
            <span key={p.key} className={PHASE_COLOR[p.key]} style={{ width: `${(p.ms / total) * 100}%` }} />
          ))}
      </span>
      {!small && (
        <span className="flex flex-wrap gap-x-3 gap-y-0.5 text-[12.5px] text-muted-foreground tnum">
          {parts.map((p) => (
            <span key={p.key} className="inline-flex items-center gap-1">
              <span className={cn("size-2 rounded-full", PHASE_COLOR[p.key])} aria-hidden />
              {p.label} {durationWords(p.ms)}
              {p.key === "other" && "（啟動、讀題、等回應）"}
            </span>
          ))}
        </span>
      )}
    </span>
  );
}

/** CallSigns are the short marks of a call in a list: thinking, of no use and why, what it read and changed. */
export function CallSigns({ call }: { call: CallRecord }) {
  const thinking = thinkingShare(call.usage);
  const waste = wasteOf(call);
  const changed = (call.outcome?.files ?? []).filter((f) => f.did === "changed" || f.did === "written").length;
  return (
    <>
      {thinking !== null && <span>思考 {thinking}%</span>}
      {call.files && call.files.length > 0 && <span>讀 {call.files.length} 份文件</span>}
      {changed > 0 && <span>改 {changed} 份</span>}
      {waste === "unused" && (
        <Tag tone="stop" className="max-w-full whitespace-normal">
          答案不能用
        </Tag>
      )}
    </>
  );
}

/** CallFacts are what the record says of a call beyond its fields: how its time went, what its question carried, and
 * what became of its answer. */
export function CallFacts({ call }: { call: CallRecord }) {
  const thinking = thinkingShare(call.usage);
  const o = call.outcome;
  const waste = wasteOf(call);
  return (
    <div className="grid gap-4">
      {(call.phases || thinking !== null) && (
        <section className="grid gap-1.5" data-facts="time">
          <h3 className="text-[14px] font-extrabold">時間怎麼花</h3>
          <PhaseBar call={call} />
          {thinking !== null && call.usage && (
            <p className="text-[13px] text-muted-foreground tnum">
              寫出 {call.usage.output.toLocaleString()} token，其中 {call.usage.thinking?.toLocaleString()} 是思考（{thinking}%）。
            </p>
          )}
        </section>
      )}
      {call.files && call.files.length > 0 && (
        <section className="grid gap-1.5" data-facts="read">
          <h3 className="text-[14px] font-extrabold">題目帶的文件</h3>
          <ul className="grid gap-1">
            {call.files.map((f) => (
              <li key={f.path} className="flex flex-wrap items-baseline gap-x-2 text-[13px]">
                <code className="break-all font-mono text-[12.5px]">{f.path}</code>
                <span className="text-muted-foreground tnum">{bytesWords(f.bytes)}</span>
                {f.cut && <Tag tone="caution">只帶了前面一段</Tag>}
              </li>
            ))}
          </ul>
        </section>
      )}
      {(o || waste) && (
        <section className="grid gap-1.5" data-facts="outcome">
          <h3 className="text-[14px] font-extrabold">答案後來</h3>
          {o?.used ? (
            <p className="text-[13.5px]">用上了。</p>
          ) : waste ? (
            <p className="text-[13.5px]">
              <Tag tone="stop">{WASTE[waste] ?? waste}</Tag>
              <span className="ml-2 break-words">{o?.why ?? call.error ?? ""}</span>
            </p>
          ) : null}
          {o?.files && o.files.length > 0 && (
            <ul className="grid gap-1">
              {o.files.map((f) => (
                <li key={f.path} className="flex flex-wrap items-baseline gap-x-2 text-[13px]">
                  <code className="break-all font-mono text-[12.5px]">{f.path}</code>
                  <span className={cn(f.not_made || f.did === "missing" || f.did === "left" ? "text-destructive" : "text-muted-foreground")}>
                    {fileOutWords(f)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}

/** TOOLS_SHOWN is how many of a call's tools are shown before the rest is asked for. */
export const TOOLS_SHOWN = 40;

/** ToolRow is one use of a tool: its place, the tool, how it ended and what refused it, how long it took, what it was
 * given, and what it said when it failed or was refused. */
function ToolRow({ tool: t, now }: { tool: CallTool; now: number }) {
  const status = TOOL_STATUSES[t.status] ?? { label: t.status, tone: "muted" as const };
  const took = toolElapsed(t, now);
  const target = toolTarget(t);
  return (
    <li className="grid gap-0.5 border-t border-border py-2 first:border-t-0" data-tool={t.seq} data-tool-status={t.status}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]">
        <span className="w-7 shrink-0 text-right text-[12px] text-muted-foreground tnum">{t.seq}</span>
        <span className="font-bold">{t.tool}</span>
        {t.native && t.native !== t.tool && <span className="font-mono text-[11.5px] text-muted-foreground">{t.native}</span>}
        <Tag tone={status.tone}>
          {t.status === "running" && <Loader2 className="size-3 animate-spin" aria-hidden />}
          {status.label}
          {t.denied_by ? `：${DENIED_BY[t.denied_by] ?? t.denied_by}` : ""}
        </Tag>
        {t.exit !== undefined && t.exit !== 0 && <span className="text-[12px] text-muted-foreground tnum">結束碼 {t.exit}</span>}
        {t.parent && <span className="text-[12px] text-muted-foreground">子代理的</span>}
        <span className="ml-auto shrink-0 text-muted-foreground tnum">
          {new Date(t.at).toLocaleTimeString("zh-TW", { hour12: false })} · {took === null ? "時間不明" : tookWords(took)}
        </span>
      </div>
      {target && <code className="block whitespace-pre-wrap break-all pl-9 font-mono text-[12px] text-ink2">{target}</code>}
      {t.error && <p className="whitespace-pre-wrap break-words pl-9 font-mono text-[12px] text-destructive">{t.error}</p>}
    </li>
  );
}

/**
 * ToolList is the tools a call used: in the order it used them, or the longest first, which shows where its time went;
 * each with what it was given, how long it took and how it ended.
 */
export function ToolList({ tools, now }: { tools: CallTool[]; now: number }) {
  const [order, setOrder] = useState<"seq" | "long">("seq");
  const [all, setAll] = useState(false);
  if (tools.length === 0) return null;
  const sorted =
    order === "long" ? [...tools].sort((a, b) => (toolElapsed(b, now) ?? -1) - (toolElapsed(a, now) ?? -1)) : tools;
  const shown = all ? sorted : sorted.slice(0, TOOLS_SHOWN);
  return (
    <section className="grid gap-1.5" data-facts="tools">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-[14px] font-extrabold">用了哪些工具</h3>
        <div className="flex gap-1" role="group" aria-label="工具怎麼排">
          {(
            [
              ["seq", "照順序"],
              ["long", "最久的在前"],
            ] as const
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              aria-pressed={order === key}
              onClick={() => setOrder(key)}
              className={cn(
                "rounded-md px-2 py-0.5 text-[12.5px] font-bold",
                order === key ? "bg-foreground text-background" : "bg-muted text-ink2 ring-1 ring-inset ring-border hover:bg-muted/70",
              )}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      <p className="text-[13px] text-muted-foreground tnum" data-tools-summary>
        {toolsWords(tools)}
      </p>
      <ol className="grid">
        {shown.map((t) => (
          <ToolRow key={t.seq} tool={t} now={now} />
        ))}
      </ol>
      {!all && tools.length > TOOLS_SHOWN && (
        <button type="button" onClick={() => setAll(true)} className="justify-self-start text-[13px] font-bold text-ring underline-offset-4 hover:underline">
          再顯示 {tools.length - TOOLS_SHOWN} 個
        </button>
      )}
    </section>
  );
}

/** ToolNow says the tool a call under way is using now, what it was given, and for how long. */
export function ToolNow({ tool, now }: { tool: CallTool; now: number }) {
  const target = toolTarget(tool);
  return (
    <span className="flex min-w-0 max-w-full items-baseline gap-1.5 text-[12.5px] text-ink2" data-tool-now={tool.seq}>
      <span className="shrink-0 font-bold text-live">正在用 {tool.tool}</span>
      {target && (
        <code className="min-w-0 truncate font-mono text-[12px]" title={target}>
          {target}
        </code>
      )}
      <span className="shrink-0 text-muted-foreground tnum">{tookWords(toolElapsed(tool, now) ?? 0)}</span>
    </span>
  );
}



/**
 * Timeline shows when calls ran: a lane a role, a bar a call, from when it began to when it ended (or now). It shows
 * which ran at once, where nothing ran, and which took longest. A bar opens its call.
 */
export function Timeline({
  calls,
  now,
  roleName,
  onOpen,
  compact,
}: {
  calls: CallRecord[];
  now: number;
  roleName: (id?: string) => string;
  onOpen: (id: string) => void;
  compact?: boolean;
}) {
  const timed = calls.filter((c) => c.status !== "lost");
  if (timed.length === 0) return null;
  const endOf = (c: CallRecord) => Date.parse(c.at) + elapsed(c, now);
  const scale = timeScale(timed.map((c) => ({ from: Date.parse(c.at), to: endOf(c) })));
  const { start, end } = scale;
  const lanes = timelineLanes(timed, roleName);
  const at = (t: number) => `${scale.x(t)}%`;
  const paused = scale.gaps.reduce((sum, g) => sum + (g.to - g.from), 0);
  const toneOf = (c: CallRecord) =>
    c.status === "running" ? "bg-live" : wasteOf(c) ? "bg-destructive/80" : "bg-go";
  const clock = (t: number) => new Date(t).toLocaleTimeString("zh-TW", { hour: "2-digit", minute: "2-digit", hour12: false });
  return (
    <div className={cn("grid gap-2", compact ? "px-5 pb-4" : "px-5 pb-5")} data-timeline>
      <div className="flex justify-between text-[12px] text-muted-foreground tnum">
        <span>{clock(start)}</span>
        <span>經過 {durationWords(end - start)}</span>
        <span>{clock(end)}</span>
      </div>
      {scale.gaps.length > 0 && (
        <p className="text-[12px] text-muted-foreground" data-timeline-gaps={scale.gaps.length}>
          中間有 {scale.gaps.length} 段超過 {durationWords(GAP_MS)}沒有呼叫在跑（共 {durationWords(paused)}），收成虛線的窄格：
          {scale.gaps.map((g) => `${clock(g.from)}–${clock(g.to)}`).join("、")}
        </p>
      )}
      <ul className="grid gap-1.5">
        {lanes.map((lane) => (
          <li key={lane.key} className={cn("grid items-center gap-x-3 gap-y-0.5", compact ? "grid-cols-1" : "grid-cols-[minmax(0,9rem)_minmax(0,1fr)]")} data-lane={lane.key}>
            <span className="truncate text-[12.5px] font-bold text-ink2" title={lane.name}>
              {lane.name}
            </span>
            <span className="relative h-5 rounded bg-muted/70">
              {scale.gaps.map((g) => (
                <span
                  key={g.from}
                  aria-hidden
                  data-gap={g.from}
                  title={`沒有呼叫在跑：${durationWords(g.to - g.from)}`}
                  className="absolute top-0 bottom-0 border-x border-dashed border-muted-foreground/50 bg-background/70"
                  style={{ left: `${g.x}%`, width: `${g.width}%` }}
                />
              ))}
              {lane.calls.map((c) => {
                const from = Date.parse(c.at);
                const width = Math.max(scale.x(endOf(c)) - scale.x(from), 0.6);
                const label = `${c.for.step ? stepWords(c.for.step, (r) => roleName(r)) : roleName(c.for.role)}：${durationWords(elapsed(c, now))}${wasteOf(c) ? `，${WASTE[wasteOf(c)!] ?? ""}` : ""}`;
                return (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => onOpen(c.id)}
                    title={label}
                    aria-label={label}
                    data-bar={c.id}
                    className={cn("absolute top-0.5 bottom-0.5 cursor-pointer rounded-sm ring-1 ring-inset ring-black/10 hover:brightness-110", toneOf(c))}
                    style={{ left: at(from), width: `${width}%` }}
                  />
                );
              })}
            </span>
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-x-3 text-[12px] text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-sm bg-go" aria-hidden />
          用上了
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-sm bg-destructive/80" aria-hidden />
          白做
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-sm bg-live" aria-hidden />
          進行中
        </span>
        {scale.gaps.length > 0 && (
          <span className="inline-flex items-center gap-1">
            <span className="h-2 w-2.5 border-x border-dashed border-muted-foreground/60" aria-hidden />
            收起來的空檔
          </span>
        )}
      </div>
    </div>
  );
}

/** spanWords says how long calls took from the first to the end of the last, and how many ran at once at most. */
export function spanWords(ms: number, most: number): string {
  return most > 1 ? `經過 ${durationWords(ms)}，同時最多 ${most} 個` : `經過 ${durationWords(ms)}`;
}

/** thinkingTotal says the share of thinking of a group of calls; null when none said. */
export function thinkingTotal(g: { thinking: number; thinking_of: number }): number | null {
  return share(g.thinking, g.thinking_of);
}
