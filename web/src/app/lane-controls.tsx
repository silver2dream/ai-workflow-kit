import { useState, type ReactNode } from "react";
import { Ban, CirclePause, GitMerge, Hand, Layers, MessageSquarePlus, Play, PlayCircle, TriangleAlert } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useProject } from "@/app/project";
import { api, ApiError, type Lane, type LaneCommandView } from "@/lib/api";
import { MAX_NOTE } from "@/lib/approval";
import { goOnWords, groupOf, laneMeta, letGo, live, notTakenUp, stepErrored, stepErrorWords, stepWords, TRIAGE_STEPS, triageSaid, whyWords } from "@/lib/engine";
import { givenLaneWords, LANE_PATHS, laneRefusedWords, laneSentWords, pendingOf, priorityChoices, type LaneKind } from "@/lib/lanes";
import { href } from "@/lib/router";
import { titleOf } from "@/lib/tickets";
import { cn } from "@/lib/utils";

type Asking = "pause" | "note" | "cancel" | "pin" | null;

/**
 * LaneControls are what the person can do of a ticket in the engine's
 * hands, on its sheet (design.md §5.9, task 2.6b): pause it, let it go on,
 * cancel it, add a note, order it, do it with others, hold its merge. Each is
 * given to the engine as `awkit lane` gives it.
 */
export function LaneControls({ number, lane, notYet = false }: { number: number; lane: Lane; notYet?: boolean }) {
  const { project, engine, status, tickets } = useProject();
  const view = engine.data;
  const lanes = view?.lanes ?? [];
  const pending = pendingOf(view?.pending ?? [], number);
  const going = status.data?.run.state === "running";
  const [asking, setAsking] = useState<Asking>(null);
  // The pause's note and a note are each their own: one is not the other's.
  const [pauseNote, setPauseNote] = useState("");
  const [note, setNote] = useState("");
  const [picked, setPicked] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const given = (kind: string) => pending.some((c) => c.kind === kind);
  // The others it can be done with: the engine's lanes that are not over,
  // and the open tickets it has not taken up yet.
  const waiting = (tickets.data?.tickets?.open ?? []).map((t) => notTakenUp(view, t)).filter((l): l is Lane => !!l);
  const others = [...lanes.filter((l) => live(l)), ...waiting].filter((l) => l.issue !== number).sort((a, b) => a.issue - b.issue);
  const group = groupOf(lane, lanes);
  const waitsForYou = lane.state === "paused" || lane.state === "needs_you";
  const canPause = lane.state !== "paused" && lane.state !== "needs_you" && lane.state !== "awaiting_approval";
  const doing = lane.step ? stepWords(lane.step) : "";
  // A step of it ended with an error: what the triage made of it is shown, and what the person can do follows from it.
  const errored = stepErrored(lane);
  const triage = errored ? lane.triage : undefined;
  const skip = errored && lane.why === "triage_skip";
  // Let go with no run going: only this ticket can be started.
  const letGoGiven = !going && pending.some((c) => letGo(lane).includes(c.kind));

  async function give(kind: LaneKind, call: () => Promise<LaneCommandView>, issues: number[], value?: number) {
    setBusy(true);
    setError("");
    try {
      const sent = await call();
      const said = laneSentWords(kind, issues, sent, value);
      toast.success(said.title, { description: said.description });
      setAsking(null);
      if (kind === "pause") setPauseNote("");
      if (kind === "note") setNote("");
      setPicked([]);
    } catch (e) {
      const said = e instanceof Error ? e.message : String(e);
      if (e instanceof ApiError && e.status === 409) {
        setAsking(null);
        toast(laneRefusedWords(said));
      } else {
        setError(said);
      }
    } finally {
      setBusy(false);
      engine.reload();
    }
  }
  const one = (kind: keyof typeof LANE_PATHS, body: { note?: string; priority?: number } = {}) =>
    give(kind, () => api.laneCommand(project.id, number, LANE_PATHS[kind], body), [number], body.priority);

  const meta = laneMeta(lane);
  return (
    <section aria-labelledby="lane-controls-title" data-lane-controls={number} className="mb-6">
      {waitsForYou && (
        <div className="mb-4 overflow-hidden rounded-lg bg-signal/15 ring-1 ring-inset ring-[#D29A00]/50" data-waits={lane.state}>
          <div className="hazard h-1.5" />
          <div className="p-4">
            <div className="flex items-center gap-2 text-[15px] font-extrabold">
              {lane.state === "paused" ? <CirclePause className="size-4" aria-hidden /> : <Hand className="size-4" aria-hidden />}
              {lane.state === "paused" ? "暫停中" : "要你決定怎麼辦"}
            </div>
            <p className="mt-1 text-[14.5px] leading-relaxed">{lane.state === "paused" ? meta.means : whyWords(lane.why) || meta.means}</p>
            {triage ? (
              <dl className="mt-2 grid gap-2 text-[13.5px]" data-triage={triage.did} data-triage-step={triage.step}>
                <div>
                  <dt className="inline font-bold">出錯的步驟：</dt>
                  <dd className="inline">{TRIAGE_STEPS[triage.step] ?? triage.step}</dd>
                </div>
                <div className="min-w-0">
                  <dt className="font-bold">錯誤</dt>
                  <dd className="mt-1 min-w-0">
                    <pre tabIndex={0} aria-label="錯誤訊息" className="max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-md bg-background/70 p-2 font-mono text-[12.5px] leading-relaxed ring-1 ring-inset ring-border">
                      {triage.error}
                    </pre>
                  </dd>
                </div>
                {triageSaid(triage) && (
                  <div>
                    <dt className="sr-only">分診</dt>
                    <dd className="break-words leading-relaxed" data-triage-said>
                      {withCode(triageSaid(triage))}
                    </dd>
                  </div>
                )}
              </dl>
            ) : (
              lane.state === "needs_you" && lane.note && <p className="mt-1 break-words text-[12.5px] text-muted-foreground">engine 的說明：{lane.note}</p>
            )}
            <p className="mt-2 text-[13.5px] leading-relaxed text-ink2">
              {lane.state === "paused"
                ? goOnWords(lane)
                : errored
                  ? stepErrorWords(lane)
                  : lane.why === "guard_blocked"
                    ? "被擋下的是哪一段，在下面「防護的判定」：讀過之後內容沒問題，就按那裡的「放行並接著做」；真的有問題，到來源把它改掉再按「接著做」，或取消這張工單。"
                    : "處理好之後按「接著做」，和在 GitHub 上拿掉標籤一樣。要執行者照你的意思改，先「補說明」再接著做；也可以改 GitHub 上的工單內容，或取消它。"}
            </p>
            {!given("resume") && (
              <div className="mt-3 flex flex-wrap gap-2">
                {skip && (
                  // The triage proposes to leave the ticket out: agreeing is cancelling it, which asks once more.
                  <Button variant="destructive" disabled={busy || given("cancel")} data-skip-agree onClick={() => { setError(""); setAsking("cancel"); }}>
                    <Ban aria-hidden /> 不做這張
                  </Button>
                )}
                <Button variant={skip ? "outline" : "default"} disabled={busy} onClick={() => one("resume")}>
                  <PlayCircle aria-hidden /> 接著做
                </Button>
              </div>
            )}
          </div>
        </div>
      )}

      <h3 id="lane-controls-title" className="text-[13.5px] font-bold text-muted-foreground">
        你可以做的事
      </h3>
      {notYet && (
        <p className="mt-1 text-[13.5px] text-ink2" data-not-yet>
          engine 還沒接手這張工單：下的指令先存著，下一次開始工作時，engine 接手它之後就收下。
        </p>
      )}

      {pending.length > 0 && (
        <div className="mt-2 grid gap-1 rounded-md bg-muted/60 p-3 text-[14px]" data-pending={pending.map((c) => c.kind).join(",")}>
          {pending.map((c) => (
            <p key={c.id} className="font-bold">
              {givenLaneWords(c)}
              {c.args?.note && <span className="mt-0.5 block whitespace-pre-wrap break-words text-[13px] font-normal text-ink2">你寫的說明：{c.args.note}</span>}
            </p>
          ))}
          {!going && (
            <div className="mt-1 flex flex-wrap items-center gap-3">
              <p className="min-w-0 flex-1 text-[13.5px] text-ink2">現在沒有在工作：開始工作之後，engine 一開始就會收下。</p>
              {letGoGiven && (
                <a
                  href={href({ project: project.id, page: "run", rest: [String(number)] })}
                  className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-primary px-2.5 text-sm font-medium text-primary-foreground hover:bg-primary/80"
                >
                  <Play className="size-4" aria-hidden />
                  只做這張
                </a>
              )}
            </div>
          )}
        </div>
      )}

      <div className="mt-3 flex flex-wrap gap-2">
        {canPause && (
          <Button variant="outline" disabled={busy || given("pause")} onClick={() => { setError(""); setAsking("pause"); }}>
            <CirclePause aria-hidden /> 暫停
          </Button>
        )}
        <Button variant="outline" disabled={busy} onClick={() => { setError(""); setAsking("note"); }}>
          <MessageSquarePlus aria-hidden /> 補說明
        </Button>
        <Button variant="outline" disabled={busy || given("cancel")} onClick={() => { setError(""); setAsking("cancel"); }} className="text-destructive hover:text-destructive">
          <Ban aria-hidden /> 取消這張
        </Button>
      </div>

      <dl className="mt-4 grid gap-3 text-[14px]">
        <div className="grid gap-1.5 sm:flex sm:items-center sm:gap-3">
          <dt className="shrink-0 font-bold sm:w-24">優先</dt>
          <dd className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <select
              aria-label="優先"
              value={lane.priority ?? 0}
              disabled={busy || given("priority")}
              onChange={(e) => one("priority", { priority: Number(e.target.value) })}
              className="h-8 rounded-md border border-input bg-card px-2 text-[14px]"
            >
              {priorityChoices(lane.priority).map((p) => (
                <option key={p} value={p}>
                  {p === 0 ? "沒有" : `${p}${p === 1 ? "（最先）" : ""}`}
                </option>
              ))}
            </select>
            <span className="text-[12.5px] text-muted-foreground">數字小的先做，它等的工單也跟著先做；合併佇列也照這個順序。</span>
          </dd>
        </div>
        <div className="grid gap-1.5 sm:flex sm:items-center sm:gap-3">
          <dt className="shrink-0 font-bold sm:w-24">一起做</dt>
          <dd className="flex min-w-0 flex-1 flex-wrap items-center gap-2" data-group={group.join(",")}>
            {group.length > 0 ? (
              <>
                <span>和 {group.map((n) => `#${n}`).join("、")} 一起做</span>
                <Button size="sm" variant="outline" disabled={busy || given("unpin")} onClick={() => give("unpin", () => api.unpinLanes(project.id, [number]), [number])}>
                  拿出這一組
                </Button>
              </>
            ) : (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy || others.length === 0 || given("pin")}
                  onClick={() => {
                    setPicked([]);
                    setError("");
                    setAsking("pin");
                  }}
                >
                  <Layers aria-hidden /> 和別張一起做…
                </Button>
                {others.length === 0 && <span className="text-[12.5px] text-muted-foreground">engine 手上沒有別張工單。</span>}
              </>
            )}
          </dd>
        </div>
        <div className="grid gap-1.5 sm:flex sm:items-center sm:gap-3">
          <dt className="shrink-0 font-bold sm:w-24">合併</dt>
          <dd className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            {lane.hold ? (
              <>
                <span>先別合併：合併佇列跳過它。</span>
                <Button size="sm" variant="outline" disabled={busy || given("release_merge")} onClick={() => one("release_merge")}>
                  <GitMerge aria-hidden /> 可以合併了
                </Button>
              </>
            ) : (
              <>
                <Button size="sm" variant="outline" disabled={busy || given("hold_merge")} onClick={() => one("hold_merge")}>
                  <Hand aria-hidden /> 先別合併
                </Button>
                <span className="text-[12.5px] text-muted-foreground">照常寫、審，審過之後等你說可以才合併。</span>
              </>
            )}
          </dd>
        </div>
      </dl>
      {asking === null && <Failed error={error} />}
      <p className="mt-3 text-[12.5px] text-muted-foreground">
        終端機也可以：awkit lane pause {number}、resume、cancel、note、priority、pin、hold、release。
      </p>

      <Dialog open={asking === "pause"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>暫停 #{number}？</DialogTitle>
            <DialogDescription>暫停之後 engine 不碰它，別張工單照做；按「接著做」才繼續。</DialogDescription>
          </DialogHeader>
          {doing && (
            <div className="flex gap-2.5 rounded-lg border-l-4 border-caution bg-caution/10 px-4 py-3 text-[14px]" data-step-stops>
              <TriangleAlert className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
              <span>{doing}：這一步會馬上停下，做到一半的不算數，接著做時從頭再做這一步。</span>
            </div>
          )}
          <NoteField label="要修正什麼（選填）" value={pauseNote} onChange={setPauseNote} placeholder="例如：不要動 util.go；或：時間一律用 UTC。" />
          <p className="text-[12.5px] text-muted-foreground tnum">
            {pauseNote.trim() === "" ? "寫下的說明會交給之後的執行者與審查。" : `${pauseNote.length}／${MAX_NOTE} 字`}
          </p>
          <Failed error={error} />
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              先不要
            </Button>
            <Button disabled={busy} onClick={() => one("pause", pauseNote.trim() ? { note: pauseNote.trim() } : {})}>
              {busy ? "送出中…" : "暫停"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={asking === "note"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>補說明給 #{number}？</DialogTitle>
            <DialogDescription>這段說明和工單一樣算數：之後每一次派工，執行者與審查都會拿到。</DialogDescription>
          </DialogHeader>
          <NoteField label="說明" value={note} onChange={setNote} placeholder="例如：錯誤訊息照設計稿的寫法。" />
          <p className="text-[12.5px] text-muted-foreground tnum">{note.trim() === "" ? "寫了才能送出。" : `${note.length}／${MAX_NOTE} 字`}</p>
          <Failed error={error} />
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              先不要
            </Button>
            <Button disabled={busy || note.trim() === ""} onClick={() => one("note", { note: note.trim() })}>
              {busy ? "送出中…" : "送出說明"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={asking === "cancel"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{skip ? `不做 #${number}？` : `取消 #${number}？`}</DialogTitle>
            <DialogDescription>AWK 不再做這張工單，它的工作標籤會拿掉。{lane.pr ? `PR #${lane.pr} 留著，要不要關由你決定。` : ""}要再做，在 GitHub 上把工作標籤加回去。</DialogDescription>
          </DialogHeader>
          {doing && (
            <div className="flex gap-2.5 rounded-lg border-l-4 border-caution bg-caution/10 px-4 py-3 text-[14px]" data-step-stops>
              <TriangleAlert className="mt-0.5 size-4 shrink-0 text-caution-ink" aria-hidden />
              <span>{doing}：這一步會馬上停下。</span>
            </div>
          )}
          <Failed error={error} />
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              不取消
            </Button>
            <Button variant="destructive" disabled={busy} onClick={() => one("cancel")}>
              {busy ? "送出中…" : "取消這張"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={asking === "pin"} onOpenChange={(o) => !o && !busy && setAsking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>和 #{number} 一起做的工單</DialogTitle>
            <DialogDescription>勾選的工單和 #{number} 成一組，排在有優先的工單後面、其他工單前面。已經在別組的，會換到這一組。</DialogDescription>
          </DialogHeader>
          <fieldset className="grid max-h-[50vh] gap-1.5 overflow-y-auto">
            <legend className="sr-only">一起做的工單</legend>
            {others.map((l) => (
              <label key={l.issue} className="flex cursor-pointer items-start gap-3 rounded-lg border border-border p-2.5 has-[:checked]:border-foreground/70">
                <input
                  type="checkbox"
                  checked={picked.includes(l.issue)}
                  onChange={(e) => setPicked((p) => (e.target.checked ? [...p, l.issue] : p.filter((n) => n !== l.issue)))}
                  className="mt-1 accent-[var(--foreground)]"
                />
                <span className="min-w-0">
                  <span className="block text-[14px] font-bold tnum">
                    #{l.issue} <span className={cn("font-normal", !titleOf(tickets.data, l.issue) && "text-muted-foreground")}>{titleOf(tickets.data, l.issue) ?? "標題還沒讀到"}</span>
                  </span>
                  <span className="block text-[12.5px] text-muted-foreground">{l.since ? laneMeta(l).label : "還沒開始"}</span>
                </span>
              </label>
            ))}
          </fieldset>
          <Failed error={error} />
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setAsking(null)}>
              先不要
            </Button>
            <Button disabled={busy || picked.length === 0} onClick={() => give("pin", () => api.pinLanes(project.id, [number, ...picked]), [number, ...picked])}>
              {busy ? "送出中…" : picked.length === 0 ? "至少勾一張" : `這 ${picked.length + 1} 張一起做`}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}

/** withCode shows what a text has between backticks (a key of the configuration, as the issue's comment marks it) as code. */
function withCode(text: string): ReactNode[] {
  return text.split("`").map((part, i) =>
    i % 2 === 1 ? (
      <code key={i} className="rounded bg-background/70 px-1 font-mono text-[12.5px]">
        {part}
      </code>
    ) : (
      part
    ),
  );
}

function Failed({ error }: { error: string }) {
  if (!error) return null;
  return (
    <p role="alert" className="mt-2 text-[13px] text-destructive">
      {error}
    </p>
  );
}

function NoteField({ label, value, onChange, placeholder }: { label: string; value: string; onChange: (v: string) => void; placeholder: string }) {
  return (
    <label className="grid gap-1.5 text-[14px] font-bold">
      {label}
      <textarea
        value={value}
        onChange={(e) => onChange(e.target.value)}
        maxLength={MAX_NOTE}
        rows={5}
        placeholder={placeholder}
        className="min-h-24 w-full rounded-lg border border-input bg-transparent px-2.5 py-2 text-[14px] font-normal outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
      />
    </label>
  );
}
