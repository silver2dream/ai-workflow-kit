import { useEffect, useRef, useState } from "react";
import { Hand, ShieldCheck, ShieldHalf, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Empty, PageHead, Panel, PanelHead, Problem } from "@/components/bits";
import { useProject } from "@/app/project";
import { useTicketSheet } from "@/app/ticket-sheet";
import { allowanceWords, shortDigest, UndoAllowButton, VerdictRow } from "@/app/verdicts";
import { api, type VerdictOnRecord, type VerdictsView } from "@/lib/api";
import { FAMILIES, familyLabel, isFamilyKey, ruleWords } from "@/lib/guard";
import { useResource } from "@/lib/resource";
import { cn } from "@/lib/utils";

/** PAGE is how many verdicts a page asks for: the server's default. */
const PAGE = 200;

/** ticketOf is the ticket a field names: a whole number from 1, or none. */
export function ticketOf(text: string): number | undefined {
  const t = text.trim().replace(/^#/, "");
  if (!/^\d+$/.test(t)) return undefined;
  const n = Number(t);
  return n > 0 ? n : undefined;
}

/**
 * familiesShown are the families a person may narrow the verdicts to, in the
 * order the server gives them: the one picked stays, with none, while the
 * other filters leave it nothing.
 */
export function familiesShown(families: { key: string; count: number }[], rule: string): { key: string; count: number }[] {
  if (!isFamilyKey(rule) || families.some((f) => f.key === rule)) return families;
  const order = Object.keys(FAMILIES);
  return [...families, { key: rule, count: 0 }].sort((a, b) => order.indexOf(a.key) - order.indexOf(b.key));
}

/**
 * GuardPage is what the guardrails found of the project (design.md §9.8,
 * 4.5): every verdict on record, the newest first, by ticket, by kind of rule
 * or one rule, and the blocks alone; what was stopped of what an agent was to
 * read can be let through, and the pieces let through are listed, to take back.
 */
export function GuardPage({ issue: first }: { issue?: number }) {
  const { project, events, engine } = useProject();
  const sheet = useTicketSheet();
  const [ticketText, setTicketText] = useState(first ? String(first) : "");
  const [rule, setRule] = useState("");
  const [blocked, setBlocked] = useState(false);
  const issue = ticketOf(ticketText);
  const badTicket = ticketText.trim() !== "" && issue === undefined;

  const page = useResource(() => api.verdicts(project.id, { issue, rule, blocked, limit: PAGE }), [project.id, issue, rule, blocked]);
  const allowed = useResource(() => api.allowed(project.id), [project.id]);
  // The pages after the first, asked for one by one.
  const [more, setMore] = useState<{ verdicts: VerdictOnRecord[]; next?: string }>({ verdicts: [] });
  const [moreBusy, setMoreBusy] = useState(false);
  const [moreError, setMoreError] = useState("");
  useEffect(() => setMore({ verdicts: [] }), [page.data]);

  // What a run writes shows as it is written, while only the first page is shown.
  const paged = more.verdicts.length > 0;
  const seen = useRef(events.data);
  useEffect(() => {
    if (seen.current === events.data) return;
    seen.current = events.data;
    if (!paged) page.reload();
    allowed.reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [events.data]);

  const reload = () => {
    page.reload();
    allowed.reload();
    engine.reload();
  };

  const view: VerdictsView | undefined = page.data;
  const shown = [...(view?.verdicts ?? []), ...more.verdicts];
  const next = paged ? more.next : view?.next;
  // A ticket whose resume was given waits still, until the engine takes it: it is not resumed twice.
  const resuming = new Set(view?.resuming ?? []);
  const waiting = new Set((view?.waiting ?? []).filter((n) => !resuming.has(n)));
  const given = (view?.waiting ?? []).filter((n) => resuming.has(n));
  const isFamily = rule === "" || isFamilyKey(rule);
  const filtered = issue !== undefined || rule !== "" || blocked;
  const allFamilies = (view?.families ?? []).reduce((n, f) => n + f.count, 0);

  const older = async () => {
    if (!next) return;
    setMoreBusy(true);
    setMoreError("");
    try {
      const after = await api.verdicts(project.id, { issue, rule, blocked, limit: PAGE, before: next });
      setMore((m) => ({ verdicts: [...m.verdicts, ...after.verdicts], next: after.next }));
    } catch (e) {
      setMoreError(e instanceof Error ? e.message : String(e));
    } finally {
      setMoreBusy(false);
    }
  };
  const clear = () => {
    setTicketText("");
    setRule("");
    setBlocked(false);
  };

  return (
    <>
      <PageHead
        title="防護紀錄"
        sub="防護每一次擋下或記下的事，新的在前。原文只存在這台電腦，不會寫到 GitHub。要給 AI 讀的內容被誤擋時，可以在這裡放行。"
      />

      {waiting.size > 0 && (
        <div className="mb-5 overflow-hidden rounded-lg bg-signal/15 ring-1 ring-inset ring-[#D29A00]/50" data-waiting={[...waiting].join(",")}>
          <div className="hazard h-1.5" />
          <div className="p-4">
            <div className="flex items-center gap-2 text-[15px] font-extrabold">
              <Hand className="size-4" aria-hidden />
              {[...waiting].map((n) => `工單 #${n}`).join("、")} 正因為防護在等你
            </div>
            <p className="mt-1 text-[14px] leading-relaxed text-ink2">
              防護擋下了要給 AI 讀的內容，那張工單停下來了。讀過被擋下的那一段：內容沒問題就「放行並接著做」；真的有問題，到來源把它改掉，再到工單按「接著做」，或取消那張工單。
            </p>
            <div className="mt-3 flex flex-wrap gap-2">
              {[...waiting].map((n) => (
                <Button
                  key={n}
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setTicketText(String(n));
                    setRule("");
                    setBlocked(true);
                  }}
                >
                  看 #{n} 被擋下的內容
                </Button>
              ))}
            </div>
          </div>
        </div>
      )}

      {given.length > 0 && (
        <p className="mb-5 rounded-lg bg-muted/60 px-4 py-3 text-[14px] text-ink2 ring-1 ring-inset ring-border" data-resuming={given.join(",")}>
          已經叫{given.map((n) => `工單 #${n}`).join("、")}接著做：engine 收下之後就會接著做；沒在工作時，下一次開始工作時收下。
        </p>
      )}

      <Panel className="mb-5" data-section="filters">
        <div className="grid gap-4 p-5">
          <div className="flex flex-wrap items-end gap-4">
            <div className="grid gap-1">
              <label htmlFor="guard-ticket" className="text-[13px] font-bold text-muted-foreground">
                工單
              </label>
              <div className="flex items-center gap-1.5">
                <Input
                  id="guard-ticket"
                  inputMode="numeric"
                  value={ticketText}
                  placeholder="全部"
                  aria-invalid={badTicket ? true : undefined}
                  aria-describedby={badTicket ? "guard-ticket-error" : undefined}
                  onChange={(e) => setTicketText(e.target.value)}
                  className="h-9 w-28 text-[14px] tnum"
                />
                {ticketText && (
                  <Button size="icon" variant="ghost" aria-label="看全部工單" onClick={() => setTicketText("")}>
                    <X aria-hidden />
                  </Button>
                )}
              </div>
              {badTicket && (
                <p id="guard-ticket-error" className="text-[12.5px] font-bold text-destructive">
                  寫工單的編號，例如 12。
                </p>
              )}
            </div>
            <label className="flex h-9 cursor-pointer items-center gap-2 text-[14px] font-bold">
              <input type="checkbox" checked={blocked} onChange={(e) => setBlocked(e.target.checked)} className="size-4 cursor-pointer accent-[var(--foreground)]" />
              只看擋下的
            </label>
            {filtered && (
              <Button size="sm" variant="ghost" onClick={clear} className="ml-auto">
                清除篩選
              </Button>
            )}
          </div>
          <div>
            <div className="mb-1.5 text-[13px] font-bold text-muted-foreground">哪一類</div>
            <div className="flex flex-wrap gap-1.5" role="group" aria-label="哪一類">
              <FamilyChip label="全部" count={allFamilies} on={rule === ""} onClick={() => setRule("")} />
              {familiesShown(view?.families ?? [], rule).map((f) => (
                <FamilyChip key={f.key} label={familyLabel(f.key)} title={FAMILIES[f.key]?.sub} count={f.count} on={rule === f.key} onClick={() => setRule(f.key)} />
              ))}
            </div>
            {!isFamily && (
              <div className="mt-2 inline-flex max-w-full items-center gap-1.5 rounded-md bg-ring/10 py-1 pl-2.5 pr-1 text-[13px] text-ring" data-rule={rule}>
                <span className="min-w-0 break-words">
                  只看這條規則：<b>{ruleWords(rule)}</b> <code className="font-mono text-[12px]">{rule}</code>
                </span>
                <button type="button" aria-label="不限規則" onClick={() => setRule("")} className="grid size-6 shrink-0 place-items-center rounded hover:bg-ring/15">
                  <X className="size-3.5" aria-hidden />
                </button>
              </div>
            )}
          </div>
        </div>
      </Panel>

      {page.error && !view && <Problem title="讀不到防護的判定">{page.error.message}</Problem>}
      {page.loading && !view ? (
        <Panel>
          <div className="grid gap-3 p-5">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-12" />)}</div>
        </Panel>
      ) : view ? (
        <Panel data-section="verdicts">
          <PanelHead title={filtered ? `符合的判定：${view.total} 筆` : `所有判定：${view.total} 筆`} sub={view.total > shown.length ? `顯示最新的 ${shown.length} 筆` : undefined} />
          {shown.length === 0 ? (
            filtered ? (
              <Empty icon={ShieldHalf} title="沒有符合的判定">
                <p>換一個篩選看看。</p>
                <Button size="sm" variant="outline" className="mt-3" onClick={clear}>
                  清除篩選
                </Button>
              </Empty>
            ) : (
              <Empty icon={ShieldHalf} title="防護還沒有擋下或記下任何東西">
                開始工作之後，防護每一次擋下或記下什麼，都會出現在這裡。
              </Empty>
            )
          ) : (
            <ul>
              {shown.map((v) => (
                <VerdictRow
                  key={`${v.session}#${v.seq}`}
                  verdict={v}
                  waits={!!v.issue && waiting.has(v.issue)}
                  onDone={reload}
                  onTicket={(n) => sheet.open(n)}
                  onRule={(r) => setRule(r)}
                />
              ))}
            </ul>
          )}
          {next && (
            <div className="flex flex-wrap items-center gap-3 border-t border-border px-5 py-3">
              <Button size="sm" variant="outline" disabled={moreBusy} onClick={older}>
                {moreBusy ? "讀取中…" : `再看更早的（還有 ${view.total - shown.length} 筆）`}
              </Button>
              {moreError && (
                <span role="alert" className="text-[13px] text-destructive">
                  {moreError}
                </span>
              )}
            </div>
          )}
        </Panel>
      ) : null}

      <Panel className="mt-5" data-section="allowed">
        <PanelHead title="放行過的內容" sub="同樣的內容再出現時只記不擋，也不再問檢查的模型。撤回之後照常檢查。" />
        {allowed.error && !allowed.data ? (
          <p className="px-5 pb-5 text-[14px] text-destructive">讀不到放行過的內容：{allowed.error.message}</p>
        ) : (allowed.data?.allowed ?? []).length === 0 ? (
          <p className="px-5 pb-5 text-[14px] text-muted-foreground">{allowed.data ? "還沒有放行過任何內容。" : "讀取中…"}</p>
        ) : (
          <ul>
            {allowed.data!.allowed.map((al) => (
              <li key={al.digest} className="flex flex-wrap items-start gap-3 border-t border-border px-5 py-3 first:border-t-0" data-allowed={shortDigest(al.digest)}>
                <ShieldCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <div className="min-w-0 flex-1">
                  <p className="break-words text-[14px]">{allowanceWords(al)}</p>
                  {al.evidence && <p className="mt-0.5 break-words font-mono text-[12.5px] text-muted-foreground">「{al.evidence}」</p>}
                  <p className="mt-0.5 text-[12.5px] text-muted-foreground">
                    指紋 <code className="font-mono" title={al.digest}>{shortDigest(al.digest)}</code>
                  </p>
                </div>
                <UndoAllowButton allowance={al} onDone={reload} />
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </>
  );
}

function FamilyChip({ label, title, count, on, onClick }: { label: string; title?: string; count: number; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      title={title}
      onClick={onClick}
      className={cn(
        "inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-[13.5px] font-bold transition-colors",
        on ? "bg-foreground text-background" : "bg-muted text-ink2 ring-1 ring-inset ring-border hover:bg-muted/70",
      )}
    >
      {label}
      <span className={cn("tnum text-[12.5px]", on ? "opacity-80" : "text-muted-foreground")}>{count}</span>
    </button>
  );
}
