import { useState } from "react";
import { CircleCheck, CircleX, Copy, Eraser, ExternalLink, HeartPulse, RefreshCw, TriangleAlert } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Empty } from "@/components/bits";
import { useProject } from "@/app/project";
import { api, type Check } from "@/lib/api";
import { checkSaid, checkTitle, type Fix } from "@/lib/checks";
import { href } from "@/lib/router";
import { cn } from "@/lib/utils";
import { ImageBuild } from "@/pages/health/ImageBuild";

const ORDER: Record<string, number> = { error: 0, warning: 1, ok: 2 };
const worstFirst = (checks: Check[]) => [...checks].sort((a, b) => (ORDER[a.status] ?? 3) - (ORDER[b.status] ?? 3));

/** LIST_SHOWN is how many things of a list show before the person asks for the rest. */
const LIST_SHOWN = 8;

/**
 * Checks lists what the checks found, the worst first: each in the page's
 * words, with what a tool said as it said it, and what the person does about
 * it, on the page where the page can do it. onChanged asks the checks again:
 * after something was done about one.
 */
export function Checks({ checks, loading, onChanged }: { checks?: Check[]; loading: boolean; onChanged: () => void }) {
  if (loading && !checks) {
    return (
      <div className="grid gap-3 px-5 pb-5">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-10" />
        ))}
      </div>
    );
  }
  if (!checks || checks.length === 0) return <Empty icon={HeartPulse} title="沒有檢查結果" />;
  return (
    <ul>
      {worstFirst(checks).map((c, i) => (
        <CheckItem key={`${c.id}-${c.found}-${i}`} check={c} onChanged={onChanged} />
      ))}
    </ul>
  );
}

function CheckItem({ check: c, onChanged }: { check: Check; onChanged: () => void }) {
  const said = checkSaid(c);
  const [all, setAll] = useState(false);
  const list = said.list ?? [];
  const shown = all ? list : list.slice(0, LIST_SHOWN);
  return (
    <li className="flex items-start gap-4 border-t border-border px-5 py-3.5" data-check={c.id} data-found={c.found} data-status={c.status}>
      <span
        className={cn(
          "mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg",
          c.status === "ok" ? "bg-go/10 text-go" : c.status === "warning" ? "bg-caution/15 text-caution-ink" : "bg-destructive/10 text-destructive",
        )}
      >
        {c.status === "ok" ? <CircleCheck className="size-4" aria-label="正常" /> : c.status === "warning" ? <TriangleAlert className="size-4" aria-label="提醒" /> : <CircleX className="size-4" aria-label="要處理" />}
      </span>
      <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-1 [overflow-wrap:anywhere]">
        <div className="text-[15px] font-bold">{checkTitle(c)}</div>
        <p className="text-[14px] leading-relaxed text-ink2">{said.text}</p>
        {list.length > 0 && (
          <ul className="grid gap-0.5 pl-1 text-[13.5px] text-ink2" data-check-list>
            {shown.map((item, i) => (
              <li key={i} className="before:mr-1.5 before:text-muted-foreground before:content-['·']">
                {item}
              </li>
            ))}
            {list.length > LIST_SHOWN && (
              <li>
                <button type="button" className="text-[13px] font-bold text-ring underline-offset-4 hover:underline" onClick={() => setAll((a) => !a)}>
                  {all ? "收起來" : `還有 ${list.length - LIST_SHOWN} 項，全部顯示`}
                </button>
              </li>
            )}
          </ul>
        )}
        {said.original && (
          <div className="mt-0.5 grid gap-0.5" data-check-original>
            <span className="text-[12px] font-bold text-muted-foreground">原文</span>
            <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-md bg-muted px-2.5 py-1.5 font-mono text-[12.5px] text-ink2">{said.original}</pre>
          </div>
        )}
        {said.note && <p className="text-[13px] leading-relaxed text-muted-foreground">{said.note}</p>}
        {c.status !== "ok" && said.fix && <FixAction fix={said.fix} onChanged={onChanged} />}
        {c.can_clean && c.clean_key && <Clean cleanKey={c.clean_key} onChanged={onChanged} />}
      </div>
    </li>
  );
}

/** FixAction is what the person does about a finding: here, on another page, at a site, or in a terminal. */
function FixAction({ fix, onChanged }: { fix: Fix; onChanged: () => void }) {
  const { project } = useProject();
  switch (fix.kind) {
    case "build-image":
      return <ImageBuild onDone={onChanged} />;
    case "recheck":
      return (
        <div className="mt-1">
          <Button variant="outline" size="sm" onClick={onChanged} data-fix="recheck">
            <RefreshCw aria-hidden /> 重新檢查
          </Button>
        </div>
      );
    case "page":
      return (
        <a href={href({ project: project.id, page: fix.page, rest: [] })} className="mt-0.5 inline-block justify-self-start text-[14px] font-bold text-ring underline-offset-4 hover:underline" data-fix={fix.page}>
          {fix.label}
        </a>
      );
    case "link":
      return (
        <a href={fix.href} target="_blank" rel="noreferrer" className="mt-0.5 inline-flex items-center gap-1 justify-self-start text-[14px] font-bold text-ring underline-offset-4 hover:underline" data-fix="link">
          {fix.label} <ExternalLink className="size-3.5" aria-hidden />
        </a>
      );
    case "terminal":
      return <Terminal command={fix.command} why={fix.why} />;
  }
}

/** Terminal is a command to run in a terminal, to copy, and why the page cannot run it. */
function Terminal({ command, why }: { command: string; why: string }) {
  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      toast.success("複製好了", { description: command });
    } catch {
      toast.error("複製不了", { description: "請自己選取指令複製。" });
    }
  }
  return (
    <div className="mt-1 grid gap-1" data-fix="terminal">
      <div className="flex min-w-0 items-center gap-2">
        <code className="min-w-0 truncate rounded-md bg-muted px-2 py-1 font-mono text-[13px]">{command}</code>
        <Button variant="ghost" size="sm" onClick={copy} aria-label={`複製 ${command}`}>
          <Copy aria-hidden />
        </Button>
      </div>
      <span className="text-[12.5px] text-muted-foreground">在終端機執行：{why}</span>
    </div>
  );
}

/** Clean clears what a check found that earlier runs left behind, as awkit reset does. */
function Clean({ cleanKey, onChanged }: { cleanKey: string; onChanged: () => void }) {
  const { project } = useProject();
  const [busy, setBusy] = useState(false);
  const label = cleanKey.startsWith("label:") ? "把標籤改回 pr-ready" : "清掉";
  async function clean() {
    setBusy(true);
    try {
      const done = await api.clean(project.id, cleanKey);
      const failed = done.results.filter((r) => !r.done);
      if (failed.length === 0) toast.success("清掉了");
      else toast.error(`有 ${failed.length} 項沒清掉`, { description: failed.map((r) => `${r.name}: ${r.message}`).join("\n") });
      onChanged();
    } catch (e) {
      toast.error("清不掉", { description: (e as Error).message });
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-1">
      <Button variant="outline" size="sm" onClick={clean} disabled={busy} data-clean={cleanKey}>
        <Eraser aria-hidden /> {busy ? "清除中…" : label}
      </Button>
    </div>
  );
}
