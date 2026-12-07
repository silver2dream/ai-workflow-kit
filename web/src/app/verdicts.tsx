import { useEffect, useRef, useState } from "react";
import { ChevronDown, PlayCircle, ShieldCheck } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tag } from "@/components/bits";
import { useProject } from "@/app/project";
import { api, ApiError, type Allowance, type VerdictOnRecord } from "@/lib/api";
import { allowedByWords, allowErrorWords, familyLabel, ownWords, resultWords, ruleWords, sourceWords } from "@/lib/guard";
import { useResource } from "@/lib/resource";
import { href } from "@/lib/router";
import { when } from "@/lib/words";
import { cn } from "@/lib/utils";

// The verdicts on record and letting a piece through (design.md §9.8, 4.5):
// what the guard page and a ticket's sheet both show.

/** shortDigest is the start of a digest a person reads, as the terminal prints it. */
export const shortDigest = (digest: string) => digest.slice(0, 12);

/** Evidence is what matched, as the check saw it: kept as it is, on this computer. */
function Evidence({ text, label }: { text: string; label: string }) {
  return (
    <div className="mt-2">
      <div className="text-[12.5px] font-bold text-muted-foreground">{label}</div>
      <pre className="mt-1 max-h-60 overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted/60 px-3 py-2 font-mono text-[12.5px] leading-relaxed ring-1 ring-inset ring-border">{text}</pre>
    </div>
  );
}

/**
 * AllowButton lets the piece of a verdict through, after the person read
 * what it is and what letting it through does. waits says its ticket's lane
 * waits because of the guard: the button then resumes it in the same click.
 */
export function AllowButton({ verdict, waits, onDone }: { verdict: VerdictOnRecord; waits: boolean; onDone: () => void }) {
  const { project, engine } = useProject();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "resume" | null>(null);
  const [error, setError] = useState("");
  const digest = verdict.digest ?? "";
  const issue = verdict.issue ?? 0;

  const allow = async (resume: boolean) => {
    setBusy(resume ? "resume" : "allow");
    setError("");
    try {
      const done = await api.allow(project.id, digest, resume ? issue : 0);
      setOpen(false);
      const what = done.already ? "這一段之前就放行了" : "已放行這一段";
      if (!done.resume) toast(`${what}：同樣的內容之後只記不擋`);
      else if (done.resume.going && done.resume.answered) toast(`${what}，工單 #${issue} 接著做了`);
      else if (done.resume.going) toast(`${what}，已叫工單 #${issue} 接著做，等 engine 收下`);
      else toast(`${what}；工單 #${issue} 會在下一次開始工作時接著做`);
      onDone();
    } catch (e) {
      const said = e instanceof Error ? e.message : String(e);
      setError(allowErrorWords(e instanceof ApiError ? e.status : 0, said));
      // A piece let through while its lane was not resumed is let through all the same.
      onDone();
    } finally {
      setBusy(null);
      engine.reload();
    }
  };

  return (
    <>
      <Button size="sm" variant={waits ? "default" : "outline"} onClick={() => setOpen(true)} data-allow={shortDigest(digest)}>
        {waits ? <PlayCircle aria-hidden /> : <ShieldCheck aria-hidden />}
        {waits ? "放行並接著做" : "放行這一段"}
      </Button>
      <Dialog open={open} onOpenChange={(o) => !busy && (setOpen(o), setError(""))}>
        <DialogContent className="sm:max-w-[560px]">
          <DialogHeader>
            <DialogTitle>放行這一段？</DialogTitle>
            <DialogDescription>
              {sourceWords(verdict.source || verdict.piece || "") || "一段要給 AI 讀的內容"}，被擋下的原因：{ruleWords(verdict.rule, verdict.reason)}。
            </DialogDescription>
          </DialogHeader>
          {verdict.evidence && <Evidence label="被擋下的地方（原文）" text={verdict.evidence} />}
          <ul className="grid list-disc gap-1 pl-5 text-[13.5px] leading-snug text-ink2">
            <li>之後同樣的內容不再擋：注入規則照樣記一筆，檢查的模型不再問。</li>
            <li>它還是當成資料交給 AI，標明來源，不會變成 AI 要照做的指示。</li>
            <li>只認內容：改了一個字就是另一段，照常檢查。放行之後可以在防護紀錄撤回。</li>
          </ul>
          {error && (
            <p role="alert" className="text-[13.5px] font-bold text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" disabled={busy !== null} onClick={() => setOpen(false)}>
              再想想
            </Button>
            {waits && (
              <Button variant="outline" disabled={busy !== null} onClick={() => allow(false)}>
                {busy === "allow" ? "放行中…" : "只放行"}
              </Button>
            )}
            <Button disabled={busy !== null} onClick={() => allow(waits)}>
              {busy !== null && (busy === "resume" || !waits) ? "放行中…" : waits ? `放行，讓 #${issue} 接著做` : "放行"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** UndoAllowButton takes the leave for a piece back: it is stopped again as any is. */
export function UndoAllowButton({ allowance, onDone }: { allowance: Allowance; onDone: () => void }) {
  const { project } = useProject();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const undo = async () => {
    setBusy(true);
    setError("");
    try {
      await api.undoAllow(project.id, allowance.digest);
      setOpen(false);
      toast("已撤回放行：同樣的內容之後照常檢查");
      onDone();
    } catch (e) {
      const said = e instanceof Error ? e.message : String(e);
      setError(allowErrorWords(e instanceof ApiError ? e.status : 0, said));
      onDone();
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Button size="sm" variant="outline" onClick={() => setOpen(true)} data-undo={shortDigest(allowance.digest)}>
        撤回
      </Button>
      <Dialog open={open} onOpenChange={(o) => !busy && (setOpen(o), setError(""))}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>撤回這一段的放行？</DialogTitle>
            <DialogDescription>
              撤回之後，同樣的內容又會照常檢查：注入規則會再擋下它，或再問一次檢查的模型。正在等它的工單不受影響，下一次讀到它時才會再擋。
            </DialogDescription>
          </DialogHeader>
          {allowance.evidence && <Evidence label="當時被擋下的地方（原文）" text={allowance.evidence} />}
          {error && (
            <p role="alert" className="text-[13.5px] font-bold text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setOpen(false)}>
              不撤回
            </Button>
            <Button variant="destructive" disabled={busy} onClick={undo}>
              {busy ? "撤回中…" : "撤回放行"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** How many of a ticket's verdicts its sheet lists: the page lists every one. */
const SHEET_VERDICTS = 20;

/**
 * TicketVerdicts are a ticket's verdicts in its sheet, the newest first, with
 * a link to the guard page on the ticket's own; a piece stopped of what its
 * agent was to read can be let through here, and its lane resumed with it.
 */
export function TicketVerdicts({ number, waits }: { number: number; waits: boolean }) {
  const { project, events, engine } = useProject();
  const page = useResource(() => api.verdicts(project.id, { issue: number, limit: SHEET_VERDICTS }), [project.id, number]);
  const seen = useRef(events.data);
  useEffect(() => {
    if (seen.current === events.data) return;
    seen.current = events.data;
    page.reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [events.data]);
  const view = page.data;
  const all = href({ project: project.id, page: "guard", rest: [String(number)] });
  return (
    <section className="mb-6" data-ticket-verdicts={number} aria-labelledby="ticket-verdicts-title">
      <h3 id="ticket-verdicts-title" className="text-[13.5px] font-bold text-muted-foreground">
        防護的判定{view && view.total > 0 ? `（${view.total} 筆）` : ""}
      </h3>
      {page.error && !view ? (
        <p className="mt-1 text-[13.5px] text-destructive">讀不到防護的判定：{page.error.message}</p>
      ) : !view ? (
        <p className="mt-1 text-[13.5px] text-muted-foreground">讀取中…</p>
      ) : view.total === 0 ? (
        <p className="mt-1 text-[13.5px] text-ink2">防護沒有擋下或記下這張工單的任何東西。</p>
      ) : (
        <>
          <ul className="mt-1">
            {view.verdicts.map((v) => (
              <VerdictRow
                key={`${v.session}#${v.seq}`}
                verdict={v}
                waits={waits && v.issue === number && !view.resuming.includes(number)}
                compact
                onDone={() => {
                  page.reload();
                  engine.reload();
                }}
              />
            ))}
          </ul>
          <a href={all} className="mt-1 inline-block text-[13.5px] font-bold text-ring hover:underline">
            {view.total > view.verdicts.length ? `在防護紀錄看全部 ${view.total} 筆` : "在防護紀錄看"}
          </a>
        </>
      )}
    </section>
  );
}

/** AllowanceWords says a piece that was let through: where from, what had stopped it, where and when it was let through. */
export function allowanceWords(al: Allowance): string {
  const what = sourceWords(al.source ?? "") || "一段內容";
  return `${what}（${ruleWords(al.rule)}）${al.issue ? `，工單 #${al.issue}` : ""}，${allowedByWords(al.by)}放行，${when(al.at)}`;
}

/**
 * VerdictRow is a verdict on record: what it found, of what, for which
 * ticket and when; opened, what matched, the server's own words, the rule's
 * id, the piece's digest and where it is on record. A piece that can be let
 * through has its button.
 */
export function VerdictRow({
  verdict,
  waits,
  onDone,
  onTicket,
  onRule,
  compact,
}: {
  verdict: VerdictOnRecord;
  /** Its ticket's lane waits because of the guard. */
  waits: boolean;
  onDone: () => void;
  onTicket?: (issue: number) => void;
  onRule?: (rule: string) => void;
  compact?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const result = resultWords(verdict);
  const what = sourceWords(verdict.source || verdict.piece || "");
  const own = ownWords(verdict);
  const said = own || ruleWords(verdict.rule, verdict.reason);
  const canAllow = verdict.allowable && !verdict.allowed && !!verdict.digest;
  return (
    <li className={cn("border-t border-border first:border-t-0", compact ? "py-2.5" : "px-5 py-3")} data-verdict={`${verdict.session}#${verdict.seq}`} data-family={verdict.family}>
      <div className="flex items-start gap-2">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          className="-mx-1 flex min-w-0 flex-1 items-start gap-2 rounded-md px-1 text-left transition-colors hover:bg-muted/50"
        >
          <ChevronDown className={cn("mt-1 size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-180")} aria-hidden />
          <span className="min-w-0 flex-1">
            <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <Tag tone={result.tone}>{result.label}</Tag>
              <span className="min-w-0 break-words text-[14px] font-bold">{said}</span>
            </span>
            <span className="mt-0.5 block text-[12.5px] text-muted-foreground">
              {[!own && what, familyLabel(verdict.family), when(verdict.at)].filter(Boolean).join(" · ")}
            </span>
          </span>
        </button>
        {verdict.issue ? (
          onTicket ? (
            <button type="button" onClick={() => onTicket(verdict.issue!)} className="shrink-0 rounded-md px-1.5 py-0.5 text-[13px] font-bold text-ink2 tnum hover:bg-muted">
              #{verdict.issue}
            </button>
          ) : null
        ) : (
          !compact && <span className="shrink-0 px-1.5 text-[12.5px] text-muted-foreground">沒有工單</span>
        )}
      </div>
      {open && (
        <div className={cn("mt-2 grid gap-1 text-[13px]", compact ? "pl-6" : "pl-6")}>
          {verdict.evidence && <Evidence label="符合的地方（原文）" text={verdict.evidence} />}
          {verdict.score ? <p>檢查的模型給的分數：{verdict.score.toFixed(2)}</p> : null}
          <p className="break-words text-muted-foreground">
            engine 的說明：<span className="font-mono text-[12.5px]">{verdict.reason || "（沒有）"}</span>
          </p>
          <p className="flex flex-wrap items-center gap-x-2 text-muted-foreground">
            規則：<code className="rounded bg-muted px-1 font-mono text-[12.5px]">{verdict.rule}</code>
            {onRule && (
              <button type="button" onClick={() => onRule(verdict.rule)} className="rounded px-1 text-[12.5px] font-bold text-ring hover:underline">
                只看這條規則
              </button>
            )}
          </p>
          {verdict.digest && (
            <p className="text-muted-foreground">
              這段內容的指紋：<code className="rounded bg-muted px-1 font-mono text-[12.5px]" title={verdict.digest}>{shortDigest(verdict.digest)}</code>
            </p>
          )}
          <p className="text-muted-foreground">
            記在：<code className="rounded bg-muted px-1 font-mono text-[12.5px]">{verdict.session}</code>，第 {verdict.seq} 筆 · {new Date(verdict.at).toLocaleString()}
          </p>
        </div>
      )}
      {(canAllow || verdict.allowed) && (
        <div className="mt-2 flex flex-wrap items-center gap-2 pl-6">
          {canAllow ? <AllowButton verdict={verdict} waits={waits} onDone={onDone} /> : <Tag tone="muted" icon={ShieldCheck}>這一段已放行</Tag>}
          {canAllow && waits && <span className="text-[12.5px] text-caution-ink">工單 #{verdict.issue} 正因為防護擋下的內容在等你</span>}
        </div>
      )}
    </li>
  );
}
