import { Check, CircleX, Loader2, RotateCw, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { connectFailure, connectSteps, stepIndex, type ConnectRecord, type GitHubChoice } from "@/lib/newproject";
import { cn } from "@/lib/utils";

/** Step is one step of a list of steps: done, the one it is on, broken there, or still to come. */
export function Step({ state, label, sub, last }: { state: "done" | "here" | "broke" | "todo"; label: string; sub?: React.ReactNode; last?: boolean }) {
  return (
    <li className="relative flex gap-3 pb-3.5 last:pb-0" aria-current={state === "here" || state === "broke" ? "step" : undefined} data-step-state={state}>
      {!last && <span aria-hidden className={cn("absolute bottom-0 left-[11px] top-6 w-[3px] rounded", state === "done" ? "bg-go" : "bg-border")} />}
      <span
        className={cn(
          "relative grid size-[25px] shrink-0 place-items-center rounded-full",
          state === "done" && "bg-go text-white",
          state === "here" && "bg-live text-white",
          state === "broke" && "bg-signal text-[#231a00]",
          state === "todo" && "border-[3px] border-border bg-card",
        )}
      >
        {state === "done" ? <Check className="size-3.5" aria-hidden /> : state === "broke" ? <CircleX className="size-3.5" aria-hidden /> : state === "here" ? <Loader2 className="size-3.5 animate-spin" aria-hidden /> : null}
      </span>
      <div className="min-w-0 pt-0.5">
        <div className={cn("text-[14.5px] font-bold", state === "todo" && "text-muted-foreground")}>{label}</div>
        {sub && <div className="text-[13px] text-muted-foreground">{sub}</div>}
      </div>
    </li>
  );
}

/** What a step of `awkit connect` says once it is done. */
function doneWords(key: string, record: ConnectRecord): string | undefined {
  if (key === "create" && record.repo) return `建好了 ${record.repo}`;
  if (key === "remote" && record.url) return `origin 是 ${record.url}`;
  if (key.startsWith("push ")) {
    const b = key.slice(5);
    if (record.differ.includes(b)) return "GitHub 上的這條分支和這裡不一樣，沒有動它";
    if (record.already.includes(b)) return "GitHub 上本來就有了";
    if (record.pushed.includes(b)) return "推上去了";
  }
  return undefined;
}

/**
 * ConnectProgress follows `awkit connect`: each of its steps, why it stopped
 * when it did, and a way to try again from there.
 */
export function ConnectProgress({
  record,
  choice,
  release,
  integration,
  onRetry,
  retrying,
}: {
  /** null until the process writes its first record. */
  record: ConnectRecord | null;
  choice: GitHubChoice;
  release: string;
  integration: string;
  onRetry: () => void;
  retrying: boolean;
}) {
  // A repository taken already (origin there) skips the step that makes it.
  const steps = connectSteps(choice, release, integration);
  const failed = record?.state === "failed" || record?.state === "stopped";
  const at = record ? stepIndex(record, steps) : 0;
  return (
    <div aria-live="polite" data-connect-progress={record?.state ?? "starting"}>
      <ol aria-label="連上 GitHub 的步驟">
        {steps.map((s, i) => {
          const state = i < at ? "done" : i === at && record?.state !== "done" ? (failed ? "broke" : "here") : "todo";
          const sub = state === "done" && record ? doneWords(s.key, record) : state === "here" && !record ? "開始中…" : undefined;
          return <Step key={s.key} state={state} label={s.label} sub={sub} last={i === steps.length - 1} />;
        })}
      </ol>
      {record?.state === "done" && record.differ.length > 0 && (
        <div className="mt-4 flex gap-2 rounded-lg border-l-4 border-caution bg-caution/10 px-4 py-3 text-[14px]">
          <TriangleAlert className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
          <p>
            GitHub 上的 {record.differ.join("、")} 和你電腦上的不一樣，工作台沒有覆蓋它。開工前要讓兩邊一致：在終端機用 <code className="rounded bg-muted px-1 font-mono text-[13px]">git pull</code> 把 GitHub 上的拿下來。
          </p>
        </div>
      )}
      {failed && record && (
        <div className="mt-4 grid gap-3 border-t border-border pt-4" data-connect-failure={record.why}>
          <p className="text-[14.5px] leading-relaxed">{connectFailure(record.why)}</p>
          {record.error && (
            <details className="text-[13px] text-muted-foreground">
              <summary className="cursor-pointer font-bold">原文</summary>
              <p className="mt-1 break-words font-mono text-[12.5px]">{record.error}</p>
            </details>
          )}
          <Button className="justify-self-start" onClick={onRetry} disabled={retrying}>
            {retrying ? <Loader2 className="animate-spin" aria-hidden /> : <RotateCw aria-hidden />} 再試一次
          </Button>
        </div>
      )}
    </div>
  );
}
