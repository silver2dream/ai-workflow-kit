import { useEffect, useState } from "react";
import { Cpu, Loader2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Empty,
  PageHead,
  Panel,
  PanelHead,
  Problem,
  Tag,
} from "@/components/bits";
import { useProject } from "@/app/project";
import {
  AGENT_ROLES,
  BY,
  callsAPI,
  durationWords,
  elapsed,
  forWords,
  groupCost,
  groupTokens,
  isToolBy,
  kindWords,
  SOURCES,
  STATUSES,
  stepWords,
  tokens,
  tookWords,
  TOOL_BY,
  usdWords,
  type BodyView,
  type CallGroup,
  type CallQuery,
  type CallRecord,
  type CallSpan,
  type CallStatus,
  type CallTool,
  type ToolGroup,
} from "@/lib/calls";
import { useResource } from "@/lib/resource";
import { cn } from "@/lib/utils";
import { CallFacts, CallSigns, Findings, PhaseBar, spanWords, thinkingTotal, Timeline, ToolList, ToolNow } from "@/pages/calls/insight";
import { useSeats } from "@/pages/plans/roles";

/** WHEN are the stretches of time a person narrows the calls to. */
const WHEN: { value: string; label: string }[] = [
  { value: "", label: "全部" },
  { value: "1h", label: "過去 1 小時" },
  { value: "today", label: "今天" },
  { value: "24h", label: "過去 24 小時" },
  { value: "7d", label: "過去 7 天" },
];

/** sinceOf is the time a stretch starts at, as the server takes it. */
export function sinceOf(when: string, now = new Date()): string | undefined {
  if (!when) return undefined;
  if (when === "today") {
    const d = new Date(now);
    d.setHours(0, 0, 0, 0);
    return d.toISOString().replace(/\.\d{3}Z$/, "Z");
  }
  return when;
}

/** useRoleName names a role: the engine's by its job, the council's by its seat. */
export function useRoleName(): (id?: string) => string {
  const seat = useSeats();
  return (id?: string) =>
    !id ? "（沒有角色）" : (AGENT_ROLES[id] ?? seat(id).title);
}

/** useNow ticks every second while something runs, so that a running call's time moves. */
function useNow(running: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [running]);
  return now;
}

function Select({
  id,
  label,
  value,
  onChange,
  options,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
}) {
  return (
    <div className="grid min-w-0 gap-1">
      <label
        htmlFor={id}
        className="text-[13px] font-bold text-muted-foreground"
      >
        {label}
      </label>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-9 w-full min-w-0 rounded-lg border border-input bg-card px-2 text-[14px] outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </div>
  );
}

/** Totals say what the calls shown used, added up: what of it was of no use, and, for a meeting's or a ticket's calls
 * (span), how long they took from the first to the end of the last. */
export function Totals({
  totals,
  running,
  span,
}: {
  totals: CallGroup;
  running?: number;
  span?: CallSpan;
}) {
  const thinking = thinkingTotal(totals);
  const tiles = [
    {
      label: "呼叫",
      value: `${totals.calls} 次`,
      sub: totals.errors
        ? `${totals.errors} 次沒成功`
        : running
          ? `${running} 次進行中`
          : undefined,
    },
    {
      label: "花費",
      value: groupCost(totals).split("，")[0],
      sub: groupCost(totals).split("，")[1],
    },
    {
      label: "AI 跑的時間",
      value: durationWords(totals.ms),
      sub: span ? spanWords(span.ms, span.most) : "每次呼叫的時間加起來",
    },
    {
      label: "token",
      value: `${tokens(totals.input + totals.cached)} 進 · ${tokens(totals.output)} 出`,
      sub:
        thinking !== null
          ? `寫出的有 ${thinking}% 是思考`
          : totals.cached
            ? `其中 ${tokens(totals.cached)} 讀自快取`
            : undefined,
    },
    {
      label: "白做",
      value: `${totals.wasted ?? 0} 次`,
      sub: totals.wasted
        ? `${durationWords(totals.wasted_ms)}、${usdWords(totals.wasted_usd)}${totals.unused ? `；${totals.unused} 次答案不能用` : ""}`
        : "每一次的答案都用上了",
    },
  ];
  return (
    <div className="grid grid-cols-2 gap-3 lg:grid-cols-5" data-totals>
      {tiles.map((t) => (
        <div
          key={t.label}
          className="min-w-0 rounded-lg bg-card p-4 ring-1 ring-inset ring-border"
        >
          <div className="text-[12.5px] font-bold text-muted-foreground">
            {t.label}
          </div>
          <div className="mt-1 break-words text-[20px] font-black leading-tight tnum">
            {t.value}
          </div>
          {t.sub && (
            <div className="mt-1 text-[12.5px] text-muted-foreground">
              {t.sub}
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

/** GroupTable adds the calls up by a key: what each role, step or model used. compact is a narrow column's: a list. */
export function GroupTable({
  groups,
  by,
  nameOf,
  compact,
}: {
  groups: CallGroup[];
  by: string;
  nameOf: (key: string) => string;
  compact?: boolean;
}) {
  if (groups.length === 0)
    return (
      <p className="px-5 pb-5 text-[14px] text-muted-foreground">沒有呼叫。</p>
    );
  const list = (
    <ul
      className={cn("grid px-5 pb-4", !compact && "md:hidden")}
      data-groups={by}
    >
      {groups.map((g) => (
        <li
          key={g.key}
          className="grid gap-0.5 border-b border-border py-2 last:border-0"
          data-group={g.key}
        >
          <div className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 break-words text-[13.5px] font-bold">
              {g.key === "(none)" ? "（沒有記到）" : nameOf(g.key)}
            </span>
            <span className="shrink-0 text-[13.5px] font-bold tnum">
              {groupCost(g).split("，")[0]}
            </span>
          </div>
          <div className="flex flex-wrap gap-x-3 text-[12.5px] text-muted-foreground tnum">
            <span>{g.calls} 次</span>
            <span>{durationWords(g.ms)}</span>
            <span>{groupTokens(g)}</span>
            {thinkingTotal(g) !== null && <span>思考 {thinkingTotal(g)}%</span>}
            {g.wasted > 0 && (
              <span className="font-bold text-destructive" data-group-wasted>
                白做 {g.wasted} 次
              </span>
            )}
            {g.unfinished > 0 && <span>{g.unfinished} 次進行中或中斷</span>}
          </div>
        </li>
      ))}
    </ul>
  );
  if (compact) return list;
  // A narrow window gets the list; a wide one, the table.
  return (
    <>
      {list}
      <div
        className="hidden overflow-x-auto px-5 pb-5 md:block"
        data-groups={by}
      >
        <table className="w-full min-w-[720px] text-left text-[13.5px]">
          <thead>
            <tr className="border-b border-border text-[12.5px] text-muted-foreground">
              <th className="py-2 pr-3 font-bold">{BY[by] ?? by}</th>
              <th className="py-2 pr-3 text-right font-bold">次數</th>
              <th className="py-2 pr-3 text-right font-bold">時間</th>
              <th className="py-2 pr-3 text-right font-bold">token 進</th>
              <th className="py-2 pr-3 text-right font-bold">token 出</th>
              <th className="py-2 pr-3 text-right font-bold">思考</th>
              <th className="py-2 pr-3 text-right font-bold">白做</th>
              <th className="py-2 text-right font-bold">花費</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <tr
                key={g.key}
                className="border-b border-border last:border-0"
                data-group={g.key}
              >
                <td className="max-w-[320px] py-2 pr-3 align-top">
                  <span className="break-words font-bold">
                    {g.key === "(none)" ? "（沒有記到）" : nameOf(g.key)}
                  </span>
                  {g.unfinished > 0 && (
                    <span className="ml-1.5 text-[12px] text-muted-foreground">
                      {g.unfinished} 次進行中或中斷
                    </span>
                  )}
                </td>
                <td className="py-2 pr-3 text-right align-top tnum">
                  {g.calls}
                </td>
                <td className="py-2 pr-3 text-right align-top tnum">
                  {durationWords(g.ms)}
                </td>
                <td className="py-2 pr-3 text-right align-top tnum">
                  {tokens(g.input + g.cached)}
                </td>
                <td className="py-2 pr-3 text-right align-top tnum">
                  {tokens(g.output)}
                </td>
                <td className="py-2 pr-3 text-right align-top tnum">
                  {thinkingTotal(g) === null ? "—" : `${thinkingTotal(g)}%`}
                </td>
                <td className={cn("py-2 pr-3 text-right align-top tnum", g.wasted > 0 && "font-bold text-destructive")} data-group-wasted={g.wasted || undefined}>
                  {g.wasted > 0 ? `${g.wasted} 次` : "—"}
                </td>
                <td className="py-2 text-right align-top tnum">
                  {groupCost(g)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

/** ToolGroupTable adds the tools of the calls up by the tool, the command or the file: how often each was used, in how
 * many calls, how often it failed or was refused, and how long it took in all and at the longest. */
export function ToolGroupTable({ groups, by }: { groups: ToolGroup[]; by: string }) {
  if (groups.length === 0)
    return (
      <p className="px-5 pb-5 text-[14px] text-muted-foreground" data-tool-groups="none">
        {by === "tool" ? "這些呼叫沒有用到工具。" : by === "command" ? "這些呼叫沒有跑指令。" : "這些呼叫沒有用工具讀寫檔案。"}
      </p>
    );
  const name = (g: ToolGroup) => (by === "tool" ? <span className="font-bold">{g.key}</span> : <code className="break-all font-mono text-[12.5px] font-bold">{g.key}</code>);
  return (
    <>
      <ul className="grid px-5 pb-4 md:hidden" data-tool-groups={by}>
        {groups.map((g) => (
          <li key={g.key} className="grid gap-0.5 border-b border-border py-2 last:border-0" data-tool-group={g.key}>
            <div className="flex items-baseline gap-2">
              <span className="min-w-0 flex-1 break-words text-[13.5px]">{name(g)}</span>
              <span className="shrink-0 text-[13.5px] font-bold tnum">{tookWords(g.ms)}</span>
            </div>
            <div className="flex flex-wrap gap-x-3 text-[12.5px] text-muted-foreground tnum">
              <span>{g.uses} 次</span>
              <span>{g.calls} 次呼叫</span>
              <span>最久 {tookWords(g.longest)}</span>
              {g.failed > 0 && <span className="font-bold text-destructive">失敗 {g.failed} 次</span>}
              {g.denied > 0 && <span className="font-bold text-destructive">被擋下 {g.denied} 次</span>}
            </div>
          </li>
        ))}
      </ul>
      <div className="hidden overflow-x-auto px-5 pb-5 md:block" data-tool-groups={by}>
        <table className="w-full min-w-[640px] text-left text-[13.5px]">
          <thead>
            <tr className="border-b border-border text-[12.5px] text-muted-foreground">
              <th className="py-2 pr-3 font-bold">{TOOL_BY[by] ?? by}</th>
              <th className="py-2 pr-3 text-right font-bold">次數</th>
              <th className="py-2 pr-3 text-right font-bold">呼叫</th>
              <th className="py-2 pr-3 text-right font-bold">失敗</th>
              <th className="py-2 pr-3 text-right font-bold">被擋下</th>
              <th className="py-2 pr-3 text-right font-bold">時間</th>
              <th className="py-2 text-right font-bold">最久</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <tr key={g.key} className="border-b border-border last:border-0" data-tool-group={g.key}>
                <td className="max-w-[360px] py-2 pr-3 align-top">{name(g)}</td>
                <td className="py-2 pr-3 text-right align-top tnum">{g.uses}</td>
                <td className="py-2 pr-3 text-right align-top tnum">{g.calls}</td>
                <td className={cn("py-2 pr-3 text-right align-top tnum", g.failed > 0 && "font-bold text-destructive")}>{g.failed || "—"}</td>
                <td className={cn("py-2 pr-3 text-right align-top tnum", g.denied > 0 && "font-bold text-destructive")}>{g.denied || "—"}</td>
                <td className="py-2 pr-3 text-right align-top tnum">{tookWords(g.ms)}</td>
                <td className="py-2 text-right align-top tnum">{tookWords(g.longest)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

/** CallRow is one call in the list. */
function CallRow({
  call,
  tool,
  now,
  roleName,
  onOpen,
}: {
  call: CallRecord;
  /** The tool the call is using now, while it runs. */
  tool?: CallTool;
  now: number;
  roleName: (id?: string) => string;
  onOpen: () => void;
}) {
  const status = STATUSES[(call.status ?? "running") as CallStatus] ?? {
    label: call.status ?? "",
    tone: "muted" as const,
  };
  const at = new Date(call.at);
  const u = call.usage;
  return (
    <li className="border-t border-border first:border-t-0">
      <button
        type="button"
        onClick={onOpen}
        className="grid w-full cursor-pointer gap-1 px-5 py-3 text-left hover:bg-muted/50"
        data-call={call.id}
      >
        <span className="flex flex-wrap items-center gap-2 text-[13.5px]">
          <span className="text-muted-foreground tnum">
            {at.toLocaleString("zh-TW", {
              month: "numeric",
              day: "numeric",
              hour: "2-digit",
              minute: "2-digit",
              second: "2-digit",
              hour12: false,
            })}
          </span>
          <Tag tone={status.tone}>
            {call.status === "running" && (
              <Loader2 className="size-3 animate-spin" aria-hidden />
            )}
            {status.label}
          </Tag>
          <span className="font-bold">{roleName(call.for.role)}</span>
          <span className="text-muted-foreground">{forWords(call.for)}</span>
        </span>
        {call.for.step && (
          <span className="grid gap-0.5">
            <span className="break-words text-[13.5px] text-ink2">
              {stepWords(call.for.step, (r) => roleName(r))}
            </span>
            {stepWords(call.for.step) !== call.for.step && (
              <span className="break-all font-mono text-[11.5px] text-muted-foreground">
                {call.for.step}
              </span>
            )}
          </span>
        )}
        <span className="flex flex-wrap gap-x-4 gap-y-0.5 text-[13px] text-muted-foreground tnum">
          <span>
            {call.provider} {call.answered_by || call.model || "（自己的預設）"}
            {call.effort ? ` · ${call.effort}` : ""}
          </span>
          <span>
            {call.status === "lost"
              ? "時間不明"
              : durationWords(elapsed(call, now))}
          </span>
          {u && (
            <span>
              token {tokens(u.input + u.cached)} 進 · {tokens(u.output)} 出
            </span>
          )}
          {call.status !== "running" && (
            <span>{u ? usdWords(u.usd, u.usd_known) : "金額不明"}</span>
          )}
          {call.tools && call.tools.count > 0 && (
            <span>工具 {call.tools.count} 次</span>
          )}
          <CallSigns call={call} />
        </span>
        {tool && call.status === "running" && <ToolNow tool={tool} now={now} />}
        <PhaseBar call={call} small />
      </button>
    </li>
  );
}

function Body({ title, body }: { title: string; body?: BodyView }) {
  if (!body) return null;
  return (
    <section className="grid gap-1.5">
      <div className="flex flex-wrap items-baseline gap-2">
        <h3 className="text-[14px] font-extrabold">{title}</h3>
        <code className="break-all font-mono text-[12px] text-muted-foreground">
          {body.path}
        </code>
      </div>
      {body.missing ? (
        <p className="text-[13.5px] text-muted-foreground">
          這個檔案已經不在了（清掉了紀錄，或刪了會議的資料夾）。
        </p>
      ) : (
        <pre className="max-h-[50vh] overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted px-3 py-2 font-mono text-[12px] leading-relaxed text-ink2">
          {body.text}
        </pre>
      )}
      {body.cut && (
        <p className="text-[12.5px] text-muted-foreground">
          太長了，只顯示前 512 KB；完整的在上面那個檔案。
        </p>
      )}
    </section>
  );
}

/** CallSheet is one call: every field, and what it was asked and answered. */
export function CallSheet({
  id,
  onClose,
}: {
  id: string | null;
  onClose: () => void;
}) {
  const { project, callsMoved } = useProject();
  const roleName = useRoleName();
  const one = useResource(
    () => (id ? callsAPI.one(project.id, id) : Promise.resolve(undefined)),
    [project.id, id],
  );
  // A call under way moves: its tools begin and end, and it ends.
  const reloadOne = one.reload;
  useEffect(() => {
    if (callsMoved === 0 || id === null) return;
    reloadOne();
  }, [callsMoved, id, reloadOne]);
  const call = one.data?.call;
  const now = useNow(call?.status === "running");
  const fields: [string, string][] = call
    ? ([
        ["為了什麼", forWords(call.for)],
        ["角色", roleName(call.for.role)],
        [
          "步驟",
          call.for.step ? stepWords(call.for.step, (r) => roleName(r)) : "",
        ],
        [
          "步驟（原文）",
          call.for.step && stepWords(call.for.step) !== call.for.step
            ? call.for.step
            : "",
        ],
        ["議題", call.for.topic ?? ""],
        ["第幾次", call.for.try ? String(call.for.try) : ""],
        ["誰回答", call.provider],
        [
          "模型",
          [
            call.model || "（自己的預設）",
            call.answered_by && call.answered_by !== call.model
              ? `實際是 ${call.answered_by}`
              : "",
          ]
            .filter(Boolean)
            .join("，"),
        ],
        ["想多深", call.effort ?? ""],
        ["開始", new Date(call.at).toLocaleString("zh-TW", { hour12: false })],
        [
          "花了",
          call.status === "lost"
            ? "不知道：它的程序不在了，沒有說它什麼時候結束"
            : durationWords(elapsed(call, now)),
        ],
        [
          "token",
          call.usage
            ? `進 ${call.usage.input.toLocaleString()}（另有 ${call.usage.cached.toLocaleString()} 讀自快取）、出 ${call.usage.output.toLocaleString()}`
            : "",
        ],
        [
          "花費",
          call.usage
            ? usdWords(call.usage.usd, call.usage.usd_known)
            : call.status === "running"
              ? ""
              : "金額不明",
        ],
        [
          "工具",
          call.tools
            ? `${call.tools.count} 次${call.tools.denied ? `，擋下 ${call.tools.denied} 次` : ""}${call.tools.failed ? `，失敗 ${call.tools.failed} 次` : ""}`
            : "",
        ],
        ["程序", `${call.by.command} · ${call.by.pid}`],
        ["編號", call.id],
      ] as [string, string][])
    : [];
  return (
    <Sheet open={id !== null} onOpenChange={(o) => !o && onClose()}>
      <SheetContent className="w-full gap-0 overflow-y-auto p-0 sm:max-w-[720px]">
        <SheetHeader className="border-b border-border px-6 pb-4 pt-5">
          <SheetTitle className="text-[19px] font-extrabold leading-snug">
            {call
              ? `${roleName(call.for.role)}${/[A-Za-z0-9)]$/.test(roleName(call.for.role)) ? " " : ""}的一次呼叫`
              : "一次呼叫"}
          </SheetTitle>
          <SheetDescription className="text-[13.5px]">
            {call?.for.step
              ? stepWords(call.for.step, (r) => roleName(r))
              : one.loading
                ? "讀取中…"
                : ""}
          </SheetDescription>
        </SheetHeader>
        <div className="grid gap-5 px-6 py-5">
          {one.error && (
            <Problem title="讀不到這次呼叫">{one.error.message}</Problem>
          )}
          {call && (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <Tag
                  tone={
                    STATUSES[(call.status ?? "running") as CallStatus]?.tone ??
                    "muted"
                  }
                >
                  {STATUSES[(call.status ?? "running") as CallStatus]?.label ??
                    call.status}
                </Tag>
                {call.redacted ? (
                  <span className="text-[12.5px] text-muted-foreground">
                    錯誤訊息裡遮掉了 {call.redacted} 處憑證或個資
                  </span>
                ) : null}
              </div>
              {call.error && (
                <p className="break-words rounded-md bg-destructive/5 px-3 py-2 font-mono text-[12.5px] text-ink2">
                  {call.error}
                </p>
              )}
              <dl
                className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-[13.5px]"
                data-fields
              >
                {fields
                  .filter(([, v]) => v)
                  .map(([k, v]) => (
                    <div key={k} className="contents">
                      <dt className="font-bold text-muted-foreground">{k}</dt>
                      <dd className="min-w-0 break-words">{v}</dd>
                    </div>
                  ))}
              </dl>
              <CallFacts call={call} />
              <ToolList key={call.id} tools={one.data?.tools ?? []} now={now} />
              <Body title="問與答" body={one.data?.both} />
              <Body title="問了什麼" body={one.data?.prompt} />
              <Body title="答了什麼" body={one.data?.answer} />
              {!one.data?.both && !one.data?.prompt && !one.data?.answer && (
                <p className="text-[13.5px] text-muted-foreground">
                  這次呼叫沒有留下問與答的檔案。
                </p>
              )}
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}

/**
 * CallsPage is every call the project made to an AI model, the newest first: what for, who answered and on what model,
 * how long it took, the tokens and the cost; added up, and by role, step or model. A call opens with what it was asked
 * and answered.
 */
export function CallsPage({ initial = {} }: { initial?: CallQuery }) {
  const { project, callsMoved } = useProject();
  const roleName = useRoleName();
  const [source, setSource] = useState(initial.source ?? "");
  const [plan, setPlan] = useState(initial.plan ?? "");
  const [role, setRole] = useState(initial.role ?? "");
  const [status, setStatus] = useState(initial.status ?? "");
  const [when, setWhen] = useState("");
  const [ticketText, setTicketText] = useState(
    initial.issue ? String(initial.issue) : "",
  );
  const [by, setBy] = useState(initial.plan ? "kind" : "source");
  const [open, setOpen] = useState<string | null>(null);
  // Some calls by their ids: the ones a finding rests on.
  const [ids, setIds] = useState<string[]>(initial.ids ? initial.ids.split(",").filter(Boolean) : []);
  const issue = /^#?\d+$/.test(ticketText.trim())
    ? Number(ticketText.trim().replace("#", ""))
    : undefined;
  const badTicket = ticketText.trim() !== "" && issue === undefined;
  const query: CallQuery = {
    source,
    plan,
    role,
    status,
    issue,
    since: sinceOf(when),
    ids: ids.join(","),
  };
  const key = JSON.stringify(query);
  // A meeting's or a ticket's calls are read whole: the timeline shows all of them.
  const whole = Boolean(plan || issue);

  const list = useResource(
    () => callsAPI.list(project.id, query, whole ? 2000 : 200),
    [project.id, key],
  );
  const ofTools = isToolBy(by);
  const stats = useResource(
    () => (ofTools ? Promise.resolve(undefined) : callsAPI.stats(project.id, query, by)),
    [project.id, key, by],
  );
  const toolStats = useResource(
    () => (ofTools ? callsAPI.tools(project.id, query, by) : Promise.resolve(undefined)),
    [project.id, key, by],
  );
  const reloadList = list.reload;
  const reloadStats = stats.reload;
  const reloadToolStats = toolStats.reload;
  useEffect(() => {
    if (callsMoved === 0) return;
    reloadList();
    reloadStats();
    reloadToolStats();
  }, [callsMoved, reloadList, reloadStats, reloadToolStats]);

  const view = list.data;
  const running = (view?.calls ?? []).filter(
    (c) => c.status === "running",
  ).length;
  const now = useNow(running > 0);
  const filtered = source || plan || role || status || when || ticketText || ids.length > 0;
  const clear = () => {
    setSource("");
    setPlan("");
    setRole("");
    setStatus("");
    setWhen("");
    setTicketText("");
    setIds([]);
  };
  const kindName = (k: string) => kindWords(k, (r) => roleName(r));
  const choices = view?.choices;
  const keep = (values: string[] = [], picked: string) =>
    picked && !values.includes(picked) ? [...values, picked] : values;
  const nameOf = (k: string) => {
    if (by === "role") return roleName(k);
    if (by === "source") return SOURCES[k] ?? k;
    if (by === "status") return STATUSES[k as CallStatus]?.label ?? k;
    if (by === "issue") return `#${k}`;
    if (by === "step") return stepWords(k, (r) => roleName(r));
    if (by === "kind") return kindName(k);
    return k;
  };

  return (
    <>
      <PageHead
        title="AI 呼叫"
        sub="這個專案每一次用到 AI 的紀錄：誰問的、為了什麼、用哪個模型、花多久、多少 token、多少錢。點一列看它問了什麼、答了什麼。"
      />

      <Panel className="mb-5" data-section="filters">
        <div className="grid grid-cols-2 gap-3 p-5 sm:grid-cols-3 xl:grid-cols-6">
          <Select
            id="calls-source"
            label="來源"
            value={source}
            onChange={setSource}
            options={[
              { value: "", label: "全部" },
              ...keep(choices?.sources, source).map((s) => ({
                value: s,
                label: SOURCES[s] ?? s,
              })),
            ]}
          />
          <Select
            id="calls-plan"
            label="規劃"
            value={plan}
            onChange={setPlan}
            options={[
              { value: "", label: "全部" },
              ...keep(choices?.plans, plan).map((p) => ({
                value: p,
                label: p,
              })),
            ]}
          />
          <Select
            id="calls-role"
            label="角色"
            value={role}
            onChange={setRole}
            options={[
              { value: "", label: "全部" },
              ...keep(choices?.roles, role).map((r) => ({
                value: r,
                label: roleName(r),
              })),
            ]}
          />
          <Select
            id="calls-status"
            label="結果"
            value={status}
            onChange={setStatus}
            options={[
              { value: "", label: "全部" },
              ...(Object.keys(STATUSES) as CallStatus[]).map((s) => ({
                value: s,
                label: STATUSES[s].label,
              })),
            ]}
          />
          <Select
            id="calls-when"
            label="時間"
            value={when}
            onChange={setWhen}
            options={WHEN}
          />
          <div className="grid min-w-0 gap-1">
            <label
              htmlFor="calls-ticket"
              className="text-[13px] font-bold text-muted-foreground"
            >
              工單
            </label>
            <div className="flex items-center gap-1">
              <Input
                id="calls-ticket"
                inputMode="numeric"
                value={ticketText}
                placeholder="全部"
                aria-invalid={badTicket ? true : undefined}
                onChange={(e) => setTicketText(e.target.value)}
                className="h-9 min-w-0 text-[14px] tnum"
              />
              {ticketText && (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="看全部工單"
                  onClick={() => setTicketText("")}
                >
                  <X aria-hidden />
                </Button>
              )}
            </div>
          </div>
          {ids.length > 0 && (
            <div className="col-span-full flex flex-wrap items-center gap-2" data-ids>
              <Tag tone="review">只看 {ids.length} 次：可以改善的地方說的那幾次</Tag>
              <Button size="sm" variant="ghost" onClick={() => setIds([])}>
                看全部
              </Button>
            </div>
          )}
          {filtered && (
            <div className="col-span-full">
              <Button size="sm" variant="ghost" onClick={clear}>
                清除篩選
              </Button>
            </div>
          )}
        </div>
      </Panel>

      {list.error && !view && (
        <Problem title="讀不到 AI 呼叫的紀錄">{list.error.message}</Problem>
      )}
      {!view && !list.error && (
        <div className="grid gap-4">
          <Skeleton className="h-24" />
          <Skeleton className="h-64" />
        </div>
      )}
      {view && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
          <Totals totals={view.totals} running={running} span={whole ? view.span : undefined} />

          {ids.length === 0 && (
            <Panel data-section="findings">
              <PanelHead
                title="可以改善的地方"
                sub="照固定的規則從這些呼叫整理出來：白做的、大多在思考的、超過 15 分鐘的、文件被整份反覆帶進題目的、要重問或補問的；工具跑很久的、一直失敗的、被擋下的、同一個檔案一讀再讀的。"
              />
              <Findings
                findings={view.findings ?? []}
                kindName={kindName}
                onShow={(calls) => {
                  setIds(calls);
                  window.scrollTo({ top: 0, behavior: "smooth" });
                }}
              />
            </Panel>
          )}

          {whole && view.calls.length > 0 && (
            <Panel data-section="timeline">
              <PanelHead
                title="時間軸"
                sub="每個角色一列，每次呼叫一條：看得出同時有哪些在跑、中間有沒有空檔、哪一次最久。點一條看那一次。"
              />
              <Timeline calls={view.calls} now={now} roleName={roleName} onOpen={(id) => setOpen(id)} />
            </Panel>
          )}

          <Panel data-section="groups">
            <PanelHead
              title="加起來看"
              sub={
                ofTools
                  ? "這些呼叫用的工具，照下面選的分組：用了幾次、失敗或被擋下幾次、花了多久，最久的在前。"
                  : "照下面選的分組，看每一組用了多少。"
              }
              right={
                <select
                  aria-label="分組"
                  value={by}
                  onChange={(e) => setBy(e.target.value)}
                  className="h-8 rounded-lg border border-input bg-card px-2 text-[13.5px] outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
                >
                  <optgroup label="呼叫">
                    {Object.entries(BY).map(([k, label]) => (
                      <option key={k} value={k}>
                        依{label}
                      </option>
                    ))}
                  </optgroup>
                  <optgroup label="呼叫裡用的工具">
                    {Object.entries(TOOL_BY).map(([k, label]) => (
                      <option key={k} value={k}>
                        依{label}
                      </option>
                    ))}
                  </optgroup>
                </select>
              }
            />
            {ofTools ? (
              toolStats.data && toolStats.data.by === by ? (
                <ToolGroupTable groups={toolStats.data.groups} by={by} />
              ) : (
                <p className="px-5 pb-5 text-[14px] text-muted-foreground">
                  {toolStats.error ? toolStats.error.message : "讀取中…"}
                </p>
              )
            ) : stats.data ? (
              <GroupTable groups={stats.data.groups} by={by} nameOf={nameOf} />
            ) : (
              <p className="px-5 pb-5 text-[14px] text-muted-foreground">
                {stats.error ? stats.error.message : "讀取中…"}
              </p>
            )}
          </Panel>

          <Panel data-section="calls">
            <PanelHead
              title={`${filtered ? "符合的呼叫" : "所有呼叫"}：${view.totals.calls} 次`}
              sub={
                view.more > 0
                  ? `顯示最新的 ${view.calls.length} 次`
                  : "新的在前"
              }
            />
            {view.calls.length === 0 ? (
              filtered ? (
                <Empty icon={Cpu} title="沒有符合的呼叫">
                  <Button
                    size="sm"
                    variant="outline"
                    className="mt-3"
                    onClick={clear}
                  >
                    清除篩選
                  </Button>
                </Empty>
              ) : (
                <Empty icon={Cpu} title="還沒有用到 AI 的紀錄">
                  開會、開始工作、或濃縮教訓之後，每一次用到 AI 都會出現在這裡。
                </Empty>
              )
            ) : (
              <ul>
                {view.calls.map((c) => (
                  <CallRow
                    key={c.id}
                    call={c}
                    tool={view.now?.[c.id]}
                    now={now}
                    roleName={roleName}
                    onOpen={() => setOpen(c.id)}
                  />
                ))}
              </ul>
            )}
          </Panel>
        </div>
      )}
      <CallSheet id={open} onClose={() => setOpen(null)} />
    </>
  );
}

/** callsRest is the address of the page of a project's calls, narrowed: to a plan's, or a ticket's, and to some calls
 * of them by their ids (the ones a finding rests on). */
export function callsRest(q: { plan?: string; issue?: number; ids?: string[] }): string[] {
  const rest: string[] = [];
  if (q.plan) rest.push("plan", q.plan);
  else if (q.issue) rest.push("issue", String(q.issue));
  if (q.ids && q.ids.length > 0) rest.push("ids", q.ids.join(","));
  return rest;
}

/** callsQueryOf reads what the page's address narrows the calls to. */
export function callsQueryOf(rest: string[]): CallQuery {
  const q: CallQuery = {};
  for (let i = 0; i + 1 < rest.length; i += 2) {
    const [kind, value] = [rest[i], rest[i + 1]];
    if (kind === "plan" && value) q.plan = value;
    if (kind === "issue" && /^\d+$/.test(value)) q.issue = Number(value);
    if (kind === "ids" && value) q.ids = value;
  }
  return q;
}
