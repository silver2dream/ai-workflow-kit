import { useState, type ReactNode } from "react";
import { Check, ExternalLink, Play, ShieldAlert, Undo2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { DOT, Problem, Tag, TONE } from "@/components/bits";
import { useProject } from "@/app/project";
import { api, ApiError, type ApprovalView, type Lane } from "@/lib/api";
import {
  bucketMeta,
  changeWords,
  ciWords,
  fileLines,
  fileStatus,
  givenCommand,
  givenWords,
  headMoved,
  MAX_NOTE,
  moderatedFiles,
  moderatedNote,
  moderatedLine,
  moderatedQuote,
  moderationKind,
  ownerVerdicts,
  refusedWords,
  riskWords,
  riskyFiles,
  sentWords,
  SHOWN_FILES,
  SHOWN_MODERATED,
  waitingWords,
} from "@/lib/approval";
import { isHighRisk, isModeration, ownWords, ruleWords, sourceWords } from "@/lib/guard";
import { useResource } from "@/lib/resource";
import { href } from "@/lib/router";
import { cn } from "@/lib/utils";
import { when } from "@/lib/words";

/**
 * ApprovalPanel is the owner's gate on a ticket's sheet: why its change
 * waits for them, what it changes, what its review, the guardrails and CI
 * said, and their approval or return of it.
 */
export function ApprovalPanel({ number, lane }: { number: number; lane: Lane }) {
  const { project, engine, status } = useProject();
  // Asked again when the lane or the engine's inbox moves: a command given
  // in a terminal, or taken by the engine, shows here.
  const given = (engine.data?.pending ?? []).map((c) => c.id).join(",");
  const view = useResource(() => api.approval(project.id, number), [project.id, number, lane.since, lane.note, given]);
  const [asking, setAsking] = useState<"approve" | "reject" | null>(null);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const data = view.data?.lane.issue === number ? view.data : undefined;
  const pending = data ? givenCommand(data.pending) : undefined;
  const ci = data?.pr ? ciWords(data.pr) : undefined;
  const going = status.data?.run.state === "running";

  const send = async (kind: "approve" | "reject") => {
    setBusy(true);
    setError("");
    try {
      const sent = kind === "approve" ? await api.approveLane(project.id, number) : await api.returnLane(project.id, number, note.trim());
      setAsking(null);
      setNote("");
      toast.success(sentWords(kind, number, sent).title, { description: sentWords(kind, number, sent).description });
    } catch (e) {
      const said = e instanceof Error ? e.message : String(e);
      if (e instanceof ApiError && e.status === 409) {
        setAsking(null);
        toast(refusedWords(number, said));
      } else {
        setError(said);
      }
    } finally {
      setBusy(false);
      view.reload();
      engine.reload();
    }
  };

  return (
    <section aria-labelledby="approval-title" className="mb-6">
      <div className="overflow-hidden rounded-lg bg-signal/15 ring-1 ring-inset ring-[#D29A00]/50">
        <div className="hazard h-1.5" />
        <div className="p-4">
          <h3 id="approval-title" className="flex items-center gap-2 text-[15px] font-extrabold">
            <ShieldAlert className="size-4" aria-hidden />
            等你核可
          </h3>
          <p className="mt-1 text-[14.5px] leading-relaxed">
            {lane.pr ? `PR #${lane.pr} ` : ""}
            {waitingWords(data?.request?.reasons, lane.note)}核可就進合併佇列；退回就交回執行者，你寫的說明會交給它。
          </p>
          {pending ? (
            <div className="mt-3 rounded-md bg-card/70 p-3 text-[14px]" data-given={pending.kind}>
              <p className="font-bold">{givenWords(pending)}</p>
              {pending.kind === "reject" && pending.args?.note && <p className="mt-1 whitespace-pre-wrap break-words text-[13.5px] text-ink2">你寫的說明：{pending.args.note}</p>}
              {!going && (
                <div className="mt-2 flex flex-wrap items-center gap-3">
                  <p className="min-w-0 flex-1 text-[13.5px] text-ink2">現在沒有在工作：開始工作之後，engine 一開始就會收下。</p>
                  <a
                    href={href({ project: project.id, page: "run", rest: [String(number)] })}
                    className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-primary px-2.5 text-sm font-medium text-primary-foreground hover:bg-primary/80"
                  >
                    <Play className="size-4" aria-hidden />
                    只做這張
                  </a>
                </div>
              )}
            </div>
          ) : (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button disabled={busy || !data} onClick={() => setAsking("approve")}>
                <Check aria-hidden /> 核可
              </Button>
              <Button variant="outline" className="bg-card" disabled={busy || !data} onClick={() => setAsking("reject")}>
                <Undo2 aria-hidden /> 退回
              </Button>
              {ci && ci.failed > 0 && <span className="text-[13px] text-destructive">CI 有沒過的檢查：核可後合併佇列會等 CI，沒過就交回執行者。</span>}
              {error && (
                <span role="alert" className="text-[13px] text-destructive">
                  {error}
                </span>
              )}
            </div>
          )}
          <p className="mt-2 text-[12.5px] text-muted-foreground">拿掉 needs-human-review 標籤不算核可。終端機也可以用 awkit lane approve {number}、awkit lane reject {number} --note "要改什麼"。</p>
        </div>
      </div>

      {view.loading && !data && (
        <div className="mt-4 grid gap-2" aria-label="讀取中">
          <Skeleton className="h-5 w-40" />
          <Skeleton className="h-16 w-full" />
        </div>
      )}
      {view.error && !data && (
        <div className="mt-4">
          <Problem title="讀不到核可要看的資料">{view.error.message}</Problem>
        </div>
      )}
      {data && <Details view={data} />}

      <Dialog open={asking === "approve"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>核可{lane.pr ? ` PR #${lane.pr}` : ` #${number}`}？</DialogTitle>
            <DialogDescription>核可之後它進合併佇列：接上整合分支最新的版本、再檢查一次、等 CI 通過就合併。合併之後要改回來，得另外開工單。</DialogDescription>
          </DialogHeader>
          {(data?.request?.moderation ?? []).length > 0 && (
            <p className="text-[14px]" data-approve-moderated>
              內容審核標出的 {data?.request?.moderation?.length} 處會原樣合併進去。要改的話先按「再想想」，再退回。
            </p>
          )}
          {ci && ci.failed > 0 && <p className="text-[14px] text-destructive">CI 現在有 {ci.failed} 項沒過：合併佇列會等 CI，沒過就交回執行者。</p>}
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              再想想
            </Button>
            <Button disabled={busy} onClick={() => send("approve")}>
              {busy ? "送出中…" : "確定核可"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={asking === "reject"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>退回{lane.pr ? ` PR #${lane.pr}` : ` #${number}`}？</DialogTitle>
            <DialogDescription>它會交回執行者重做。寫下要改什麼，會原封不動交給下一次的執行者。</DialogDescription>
          </DialogHeader>
          <label className="grid gap-1.5 text-[14px] font-bold">
            要改什麼（選填）
            <textarea
              value={note}
              onChange={(e) => setNote(e.target.value)}
              maxLength={MAX_NOTE}
              rows={5}
              placeholder="例如：版本鎖在 1.4，不要升級；或：把兩個長度寫成常數。"
              className="min-h-24 w-full rounded-lg border border-input bg-transparent px-2.5 py-2 text-[14px] font-normal outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
            />
          </label>
          <p className="text-[12.5px] text-muted-foreground tnum">
            {note.trim() === "" ? "沒寫說明的話，執行者會照原本的工單再做一次。" : `${note.length}／${MAX_NOTE} 字`}
          </p>
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              再想想
            </Button>
            <Button disabled={busy} onClick={() => send("reject")}>
              {busy ? "送出中…" : "退回重做"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}

function Heading({ children }: { children: ReactNode }) {
  return <h4 className="mt-6 text-[13.5px] font-bold text-muted-foreground">{children}</h4>;
}

/** Details are what the owner reads before they decide. */
function Details({ view }: { view: ApprovalView }) {
  const req = view.request;
  const files = req?.files ?? [];
  const risky = riskyFiles(req?.reasons ?? []);
  const moderation = req?.moderation ?? [];
  const moderated = moderatedFiles(moderation);
  const verdicts = ownerVerdicts(view.verdicts);
  const saidAbove = [
    view.verdicts.some((v) => isHighRisk(v.rule)) && "高風險的理由",
    view.verdicts.some((v) => isModeration(v.rule)) && "內容審核標出的地方",
  ].filter(Boolean);
  const filesURL = view.pr?.url ? `${view.pr.url}/files` : undefined;
  return (
    <div data-approval={view.lane.issue}>
      {(view.problems ?? []).map((p) => (
        <div key={p} className="mt-4">
          <Problem title="有一部分讀不到">{p}</Problem>
        </div>
      ))}

      <Heading>為什麼要你核可</Heading>
      {req && req.reasons.length > 0 ? (
        <ul className="mt-2 grid gap-1.5">
          {req.reasons.map((r) => (
            <li key={r.rule + (r.files ?? []).join()} className="flex items-start gap-1.5 text-[14.5px] leading-snug">
              <ShieldAlert className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
              <span className="min-w-0 break-words">{riskWords(r)}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mt-2 break-words text-[14px] text-ink2">{view.lane.note ? `engine 的說明：${view.lane.note}` : "審查沒有存下理由；工單上的留言寫著。"}</p>
      )}

      {moderation.length > 0 && (
        <>
          <Heading>內容審核標出的地方</Heading>
          <p className="mt-2 text-[13.5px] leading-relaxed text-ink2">
            AI 讀了這次新增的產品內容，標出 {moderation.length} 處。它可能看錯：你覺得沒問題就核可，要改就退回並寫下要改什麼。
          </p>
          <ul className="mt-2 grid gap-2" data-moderation={moderation.length}>
            {moderation.slice(0, SHOWN_MODERATED).map((m, i) => {
              const quote = moderatedQuote(m);
              const note = moderatedNote(m);
              return (
                <li key={`${m.file}-${m.line ?? 0}-${m.kind}-${i}`} data-moderated={m.kind} className="rounded-lg px-3 py-2 ring-1 ring-inset ring-border">
                  <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
                    <span className="min-w-0 break-all text-[13px]">
                      <span className="font-mono">{m.file}</span>
                      {moderatedLine(m) && ` ${moderatedLine(m)}`}
                    </span>
                    <Tag tone="signal" className="text-[12px]">
                      {moderationKind(m.kind)}
                    </Tag>
                  </div>
                  {quote && <blockquote className="mt-1.5 whitespace-pre-wrap break-words border-l-2 border-border pl-2.5 text-[14px] leading-relaxed">{quote}</blockquote>}
                  {note && <p className="mt-1.5 break-words text-[13.5px] leading-relaxed text-ink2">{note}</p>}
                </li>
              );
            })}
          </ul>
          {moderation.length > SHOWN_MODERATED && <p className="mt-2 text-[13.5px] text-ink2">還有 {moderation.length - SHOWN_MODERATED} 處沒列出來，在活動紀錄看。</p>}
        </>
      )}

      <Heading>改了哪些檔</Heading>
      {files.length > 0 ? (
        <>
          <p className="mt-2 text-[14px] tnum">{changeWords(files)}</p>
          <ul className="mt-2 divide-y divide-border rounded-lg ring-1 ring-inset ring-border">
            {files.slice(0, SHOWN_FILES).map((f) => (
              <li key={f.path} className="flex flex-wrap items-baseline gap-x-2 gap-y-1 px-3 py-2 text-[13.5px]">
                <span className="min-w-0 flex-1 break-all font-mono text-[13px]">
                  {f.from ? `${f.from} → ` : ""}
                  {f.path}
                </span>
                {risky.has(f.path) && (
                  <Tag tone="signal" className="text-[12px]">
                    高風險
                  </Tag>
                )}
                {moderated.has(f.path) && (
                  <Tag tone="signal" className="text-[12px]">
                    內容審核
                  </Tag>
                )}
                <span className="text-[12.5px] text-muted-foreground">{fileStatus(f)}</span>
                <span className="text-[12.5px] tnum text-ink2">{fileLines(f)}</span>
              </li>
            ))}
          </ul>
          {files.length > SHOWN_FILES && (
            <p className="mt-2 text-[13.5px] text-ink2">
              還有 {files.length - SHOWN_FILES} 個檔沒列出來
              {filesURL && (
                <>
                  ，<OutLink href={filesURL}>在 GitHub 看全部</OutLink>
                </>
              )}
              。
            </p>
          )}
        </>
      ) : (
        <p className="mt-2 text-[14px] text-ink2">
          這次審查沒有存下改了哪些檔{filesURL ? "，" : "。"}
          {filesURL && (
            <>
              <OutLink href={filesURL}>在 GitHub 看</OutLink>。
            </>
          )}
        </p>
      )}

      <Heading>審查</Heading>
      {req && (req.score || req.summary) ? (
        <div className="mt-2 text-[14px]">
          {req.score ? (
            <p className="font-bold tnum">
              {req.score} / 10 分{req.at && <span className="ml-1.5 font-normal text-muted-foreground">· {when(req.at)}</span>}
            </p>
          ) : null}
          {req.summary && <p className="mt-1 whitespace-pre-wrap break-words leading-relaxed text-ink2">{req.summary}</p>}
        </div>
      ) : (
        <p className="mt-2 text-[14px] text-ink2">審查的分數與摘要沒有存下；PR 上有審查的留言。</p>
      )}

      <Heading>CI</Heading>
      <CI view={view} />

      <Heading>防護的判定</Heading>
      {verdicts.length === 0 ? (
        <p className="mt-2 text-[14px] text-ink2">
          這張工單沒有被防護擋下或標記過任何東西。{saidAbove.length > 0 && `${saidAbove.join("、")}在上面。`}
        </p>
      ) : (
        <ul className="mt-2 grid gap-1.5">
          {verdicts.map((v, i) => (
            <li key={`${v.at}-${v.rule}-${i}`} className={cn("flex items-start gap-1.5 text-[13.5px] leading-snug", v.result === "block" ? "text-destructive" : "text-caution-ink")}>
              <ShieldAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
              <span className="min-w-0 break-words">
                {ownWords(v) || (
                  <>
                    {v.result === "block" ? "擋下：" : "標記為可疑："}
                    {sourceWords(v.source || v.piece || "") || "一段內容"}
                    {ruleWords(v.rule, v.reason) ? `（${ruleWords(v.rule, v.reason)}）` : ""}
                  </>
                )}
                <span className="text-muted-foreground"> · {when(v.at)}</span>
              </span>
            </li>
          ))}
          {(view.more ?? 0) > 0 && <li className="text-[13px] text-muted-foreground">還有 {view.more} 筆更早的，在活動紀錄看。</li>}
        </ul>
      )}

      {view.notes.length > 0 && (
        <>
          <Heading>你之前說過的</Heading>
          <ul className="mt-2 grid gap-2">
            {view.notes.map((n) => (
              <li key={n.at + n.text} className="rounded-md bg-muted px-3 py-2 text-[14px]">
                <p className="whitespace-pre-wrap break-words">{n.text}</p>
                <p className="mt-1 text-[12.5px] text-muted-foreground">
                  {n.kind === "returned" ? "退回時寫的" : "你的說明"} · {when(n.at)}
                </p>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function CI({ view }: { view: ApprovalView }) {
  if (!view.pr) return <p className="mt-2 text-[14px] text-ink2">問不到 GitHub：{view.pr_problem}</p>;
  const ci = ciWords(view.pr);
  return (
    <div className="mt-2 text-[14px]">
      <p className={cn(ci.tone === "stop" && "text-destructive")}>{ci.words}</p>
      {headMoved(view) && <p className="mt-1 text-[13.5px] text-caution-ink">PR 上現在的 commit 不是審查核可的那個：核可後合併佇列會再檢查一次。</p>}
      {view.pr.checks.length > 0 && (
        <ul className="mt-2 grid gap-1">
          {view.pr.checks.map((c, i) => {
            const meta = bucketMeta(c.bucket);
            return (
              <li key={`${c.name}-${i}`} className="flex items-center gap-2 text-[13.5px]">
                <span className={cn("size-2 shrink-0 rounded-full", DOT[meta.tone])} aria-hidden />
                <span className="min-w-0 flex-1 break-words">{c.link ? <OutLink href={c.link}>{c.name}</OutLink> : c.name}</span>
                <span className={cn("rounded px-1.5 py-[1px] text-[12px] font-bold", TONE[meta.tone])}>{meta.words}</span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

function OutLink({ href: to, children }: { href: string; children: ReactNode }) {
  return (
    // Inline, not a box of its own: a sentence goes on after it on the same line.
    <a href={to} target="_blank" rel="noreferrer" className="break-words text-ring underline-offset-4 hover:underline">
      {children}
      <ExternalLink className="ml-1 inline size-3.5 align-[-0.15em]" aria-hidden />
    </a>
  );
}

