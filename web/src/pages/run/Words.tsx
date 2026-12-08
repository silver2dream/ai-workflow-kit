import { useEffect, useRef, useState } from "react";
import { Check, CircleAlert, ExternalLink, Loader2, MessageSquareText, Send } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Panel, PanelHead } from "@/components/bits";
import { useProject } from "@/app/project";
import { useTicketSheet } from "@/app/ticket-sheet";
import { api, type DraftView } from "@/lib/api";
import { MAX_NOTE } from "@/lib/approval";
import { live } from "@/lib/engine";
import {
  allSent,
  canSend,
  draftRefused,
  draftRows,
  draftSent,
  draftWords,
  giveDrafted,
  MAX_WORDS,
  noDraftWords,
  ownChoice,
  rowProblem,
  takesNote,
  ticketsOf,
  toSend,
  type DraftRow,
} from "@/lib/interpret";
import { titleOf } from "@/lib/tickets";
import { cn } from "@/lib/utils";

/** A draft the person has not sent, or not all of: what they said, how it was read, and each command as they left it. */
interface Draft {
  said: string;
  view: DraftView;
  rows: DraftRow[];
}

/**
 * Words is where the person says, in plain words, what to do with the tickets (design.md §11, task 5.4): the workbench
 * has an AI read the words as a draft of commands, the person looks at each, changes its note, picks which to send,
 * and sends them. Nothing is given to the engine before that; what is sent goes the way its button goes.
 */
export function Words() {
  const { project, engine, tickets } = useProject();
  const { open: openTicket } = useTicketSheet();
  const [text, setText] = useState("");
  const [reading, setReading] = useState(false);
  const [problem, setProblem] = useState("");
  const [draft, setDraft] = useState<Draft | null>(null);
  const [shown, setShown] = useState(false);
  const [sending, setSending] = useState(false);
  const box = useRef<HTMLTextAreaElement>(null);
  // Words that made no draft are to be said another way: the box takes the keyboard back once it can be typed in again.
  const refocus = useRef(false);
  useEffect(() => {
    if (reading || !refocus.current) return;
    refocus.current = false;
    box.current?.focus();
  }, [reading]);

  // Nothing to say a command of: a project with no ticket open or in the engine's hands.
  const inHand = (engine.data?.lanes ?? []).some((l) => live(l));
  const open = (tickets.data?.tickets?.open?.length ?? 0) > 0;
  if (!inHand && !open && !draft) return null;

  const said = text.trim();
  const over = text.length > MAX_WORDS;

  async function read() {
    if (said === "" || over || reading) return;
    setReading(true);
    setProblem("");
    try {
      const view = await api.interpret(project.id, said);
      setDraft({ said, view, rows: draftRows(view) });
      setShown(true);
    } catch (e) {
      // The words stay, to be said another way.
      setProblem(noDraftWords(e));
      refocus.current = true;
    } finally {
      setReading(false);
    }
  }

  const setRow = (i: number, change: Partial<DraftRow>) => setDraft((d) => (d ? { ...d, rows: d.rows.map((row, j) => (j === i ? { ...row, ...change } : row)) } : d));

  async function send() {
    if (!draft || sending) return;
    setSending(true);
    // In the order they were said; one that is not taken does not keep the others.
    for (const i of toSend(draft.rows)) {
      const row = draft.rows[i];
      try {
        setRow(i, { result: draftSent(row.command, await giveDrafted(project.id, row.command, row.note)) });
      } catch (e) {
        setRow(i, { result: draftRefused(row.command, e) });
      }
    }
    setSending(false);
    engine.reload();
  }

  function drop() {
    // What was all sent is done with: the box is ready for the next thing to say.
    if (draft && allSent(draft.rows)) setText("");
    setDraft(null);
    setShown(false);
  }

  const rows = draft?.rows ?? [];
  const going = toSend(rows);
  const done = draft ? allSent(rows) : false;
  const sentSome = rows.some((row) => row.result);
  const left = rows.filter((row) => !row.result?.ok).length;

  return (
    <Panel data-words={reading ? "reading" : draft ? "draft" : "idle"}>
      <PanelHead
        title="用說的"
        sub="打一句話說要對工單做什麼，AI 把它翻成指令的草稿；你一條一條看過、按送出，才會真的做。開始、停止工作和改設定不在這裡。"
      />
      <form
        className="grid gap-2 px-5 pb-5"
        onSubmit={(e) => {
          e.preventDefault();
          void read();
        }}
      >
        <div className="grid gap-2 sm:flex sm:items-end">
          <label className="grid min-w-0 flex-1 gap-1.5">
            <span className="sr-only">要對工單做什麼</span>
            <textarea
              ref={box}
              value={text}
              rows={2}
              disabled={reading}
              aria-invalid={over || undefined}
              aria-describedby="words-hint"
              placeholder="例如：12 先暫停，不要動 util.go；15 排最前面"
              onChange={(e) => {
                setText(e.target.value);
                if (problem) setProblem("");
              }}
              onKeyDown={(e) => {
                // Enter sends it to be read; while a character is being composed (注音、倉頡), Enter picks the character.
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void read();
                }
              }}
              className="min-h-[4.25rem] w-full resize-y rounded-lg border border-input bg-transparent px-3 py-2 text-[15px] leading-relaxed outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-60 aria-invalid:border-destructive"
            />
          </label>
          <Button type="submit" size="lg" disabled={said === "" || over || reading} className="sm:mb-px">
            {reading ? <Loader2 className="animate-spin" aria-hidden /> : <MessageSquareText aria-hidden />}
            {reading ? "翻譯中…" : "翻成指令"}
          </Button>
        </div>
        <p id="words-hint" className={cn("text-[12.5px] text-muted-foreground tnum", over && "font-bold text-destructive")}>
          {over
            ? `${text.length}／${MAX_WORDS} 字：太長了，分幾句說。`
            : reading
              ? "AI 在讀這句話，通常幾秒。"
              : "Enter 送去翻，Shift+Enter 換行。工單用編號說最準（12、#12）。"}
        </p>
        {problem && (
          <div role="alert" data-words-problem className="flex gap-2.5 rounded-lg border-l-4 border-caution bg-caution/10 px-4 py-3 text-[14px] leading-relaxed">
            <CircleAlert className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
            <div className="min-w-0 break-words">
              <b>沒有翻成指令。</b>
              {problem}
              <span className="mt-0.5 block text-[12.5px] text-muted-foreground">你打的字還在上面：改一改再翻一次。</span>
            </div>
          </div>
        )}
        {draft && !shown && (
          <div data-draft-kept className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg bg-muted/60 px-4 py-3 text-[14px]">
            <span className="min-w-0 flex-1">
              {sentSome ? `這份草稿還有 ${left} 個指令沒送出。` : `有一份還沒送出的草稿（${rows.length} 個指令）。`}
            </span>
            <Button type="button" size="sm" onClick={() => setShown(true)}>
              回到草稿
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={drop}>
              丟掉
            </Button>
          </div>
        )}
      </form>

      {/* Closed without a choice (Escape, the cross, a click beside it), the draft stays to come back to; one that was all sent is done with. */}
      <Dialog open={shown && !!draft} onOpenChange={(o) => !o && !sending && (done ? drop() : setShown(false))}>
        <DialogContent className="max-h-[90vh] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-[640px]" data-draft={rows.length}>
          <DialogHeader>
            <DialogTitle>{done ? "送出了" : `照你說的翻成 ${rows.length} 個指令`}</DialogTitle>
            <DialogDescription>
              {done ? "每一條的結果寫在它下面。" : "還沒送出。一條一條看過，勾要送的，再按送出；送出之後和你自己按按鈕一樣。"}
            </DialogDescription>
          </DialogHeader>
          <div className="-mx-4 grid min-h-0 content-start gap-3 overflow-y-auto px-4">
            <dl className="grid gap-1.5 rounded-lg bg-muted/60 px-3.5 py-3 text-[13.5px] leading-relaxed">
              <div className="min-w-0">
                <dt className="inline font-bold">你說的：</dt>
                <dd className="inline whitespace-pre-wrap break-words">{draft?.said}</dd>
              </div>
              {draft?.view.explanation && (
                <div className="min-w-0">
                  <dt className="inline font-bold">AI 的理解：</dt>
                  <dd className="inline break-words" data-draft-explanation>
                    {draft.view.explanation}
                  </dd>
                </div>
              )}
            </dl>
            {draft && !draft.view.going && !done && (
              <p className="text-[13.5px] text-ink2" data-draft-kept-for-next-run>
                現在沒有在工作：送出的指令先存著，下一次開始工作時，engine 一開始就會收下。
              </p>
            )}
            <ol className="grid gap-2">
              {rows.map((row, i) => {
                const c = row.command;
                const taken = !!row.result?.ok;
                const own = ownChoice(c.kind);
                const wrong = row.checked && !taken ? rowProblem(row) : "";
                const named = ticketsOf(c);
                return (
                  <li
                    key={i}
                    data-draft-row={i}
                    data-kind={c.kind}
                    data-sent={row.result ? (taken ? "taken" : "refused") : undefined}
                    className={cn("rounded-lg border border-border p-3", row.checked && !taken && "border-foreground/70", taken && "bg-muted/40")}
                  >
                    <label className={cn("flex items-start gap-3", !taken && !sending && "cursor-pointer")}>
                      <input
                        type="checkbox"
                        checked={row.checked}
                        disabled={taken || sending}
                        onChange={(e) => setRow(i, { checked: e.target.checked })}
                        className="mt-1 size-4 shrink-0 accent-[var(--foreground)]"
                      />
                      <span className="min-w-0 flex-1">
                        <span className="block break-words text-[15px] font-bold tnum">{draftWords(c)}</span>
                        {named.map((n) => (
                          <span key={n} className={cn("block break-words text-[13px] text-ink2", !titleOf(tickets.data, n) && "text-muted-foreground")}>
                            {named.length > 1 ? `#${n} ` : ""}
                            {titleOf(tickets.data, n) ?? "標題還沒從 GitHub 讀到"}
                          </span>
                        ))}
                      </span>
                    </label>
                    {own && !taken && (
                      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 pl-7 text-[13px] text-caution-ink" data-own-choice>
                        <span className="min-w-0 flex-1">{own}</span>
                        {c.kind === "approve" && c.issue ? (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={sending}
                            onClick={() => {
                              // The draft stays, to come back to after looking.
                              setShown(false);
                              openTicket(c.issue as number);
                            }}
                          >
                            <ExternalLink aria-hidden /> 先看這張的改動
                          </Button>
                        ) : null}
                      </div>
                    )}
                    {takesNote(c.kind) && !taken && (
                      <label className="mt-2 grid gap-1 pl-7 text-[13px] font-bold">
                        {c.kind === "pause" ? "要修正什麼（可以空著）" : c.kind === "reject" ? "要改什麼（可以空著）" : "說明"}
                        <textarea
                          value={row.note}
                          rows={2}
                          maxLength={MAX_NOTE}
                          disabled={sending}
                          aria-invalid={wrong ? true : undefined}
                          onChange={(e) => setRow(i, { note: e.target.value })}
                          className="min-h-14 w-full rounded-lg border border-input bg-transparent px-2.5 py-2 text-[14px] font-normal leading-relaxed outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 aria-invalid:border-destructive"
                        />
                        <span className="font-normal text-muted-foreground">這段字會當成你說的，交給執行者與審查：照你的意思改。</span>
                      </label>
                    )}
                    {takesNote(c.kind) && taken && row.note.trim() && (
                      <p className="mt-1.5 whitespace-pre-wrap break-words pl-7 text-[13px] text-ink2">你寫的說明：{row.note.trim()}</p>
                    )}
                    {wrong && (
                      <p role="alert" className="mt-1.5 pl-7 text-[13px] text-destructive">
                        {wrong}
                      </p>
                    )}
                    {row.result && (
                      <p
                        role={taken ? "status" : "alert"}
                        data-draft-result={taken ? "taken" : "refused"}
                        className={cn("mt-2 flex items-start gap-1.5 pl-7 text-[13.5px] leading-snug", taken ? "text-live" : "text-destructive")}
                      >
                        {taken ? <Check className="mt-0.5 size-4 shrink-0" aria-hidden /> : <CircleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />}
                        <span className="min-w-0 break-words">
                          <b>{row.result.title}</b>
                          {row.result.description ? `：${row.result.description}` : ""}
                        </span>
                      </p>
                    )}
                  </li>
                );
              })}
            </ol>
          </div>
          <DialogFooter>
            {done ? (
              <Button onClick={drop}>好</Button>
            ) : (
              <>
                <Button variant="outline" disabled={sending} onClick={drop}>
                  {sentSome ? "其餘的不送了" : "不送"}
                </Button>
                <Button disabled={sending || !canSend(rows)} onClick={send} data-draft-send>
                  {sending ? <Loader2 className="animate-spin" aria-hidden /> : <Send aria-hidden />}
                  {sending ? "送出中…" : going.length === 0 ? "勾要送的指令" : `送出 ${going.length} 個指令`}
                </Button>
              </>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Panel>
  );
}
