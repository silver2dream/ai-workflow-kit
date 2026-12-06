import { useState } from "react";
import { TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tag } from "@/components/bits";
import type { Grounded } from "@/lib/council";
import { groundedNote, marked, sourceLabel, sourceSays, sourceTrouble, tally, unreadNote } from "@/lib/grounding";

/**
 * SourceLine names what a decision or a ticket rests on, and shows what each
 * source says when asked. An item that names none has no line: the note
 * under it says so.
 */
export function SourceLine({ grounded }: { grounded?: Grounded }) {
  const [open, setOpen] = useState(false);
  if (!grounded || grounded.sources.length === 0) return null;
  const unread = unreadNote(grounded);
  return (
    <div className="mt-2" data-sources={grounded.item}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[12.5px] font-bold text-muted-foreground">依據</span>
        {grounded.sources.map((s) => (
          <Tag key={s.name} tone={sourceTrouble(s) ? "caution" : "muted"} className="max-w-full shrink whitespace-normal break-all">
            {sourceLabel(s)}
          </Tag>
        ))}
        <button
          type="button"
          onClick={() => setOpen((o) => !o)}
          aria-expanded={open}
          aria-label={`${open ? "收起" : "看"} ${grounded.item} 的依據內容`}
          className="cursor-pointer text-[13px] font-bold text-ring underline-offset-4 hover:underline"
        >
          {open ? "收起" : "看內容"}
        </button>
      </div>
      {open && (
        <ul className="mt-1.5 grid gap-1 rounded-md bg-muted/60 p-3 text-[13.5px] leading-relaxed">
          {grounded.sources.map((s) => (
            <li key={s.name} className="min-w-0 break-words">
              <span className="font-bold">{sourceLabel(s)}</span>：{sourceSays(s)}
            </li>
          ))}
          {unread && <li className="text-muted-foreground">{unread}</li>}
        </ul>
      )}
    </div>
  );
}

/** GroundedNote tells the owner why an item is one to look at before approving. */
export function GroundedNote({ grounded }: { grounded?: Grounded }) {
  const note = groundedNote(grounded);
  if (!grounded || !note) return null;
  return (
    <div className="mt-2.5 rounded-md border-l-4 border-caution bg-caution/10 px-3 py-2 text-[13.5px]" data-grounded={grounded.state}>
      <span className="flex items-center gap-1.5 font-bold text-caution-ink">
        <TriangleAlert className="size-3.5 shrink-0" aria-hidden />
        {note.title}
      </span>
      <span className="break-words">{note.text}</span>
    </div>
  );
}

/**
 * GroundingBar says how many of the items there are to look at and why, and
 * lets the owner see only those. It says too when nobody read whether the
 * sources carry what rests on them. With nothing to say it is not there.
 */
export function GroundingBar({
  items,
  unit,
  what,
  only,
  onOnly,
  read,
  note,
}: {
  items: Grounded[];
  /** 張 or 條 */
  unit: string;
  /** 工單 or 決策 */
  what: string;
  only: boolean;
  onOnly: (only: boolean) => void;
  read: boolean;
  note?: string;
}) {
  const toLook = items.filter(marked);
  if (toLook.length === 0 && read) return null;
  return (
    <div className="grid gap-2 rounded-lg border border-border border-l-[6px] border-l-caution bg-card px-4 py-3 text-[14px]" data-grounding={what}>
      {toLook.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <p className="min-w-0 flex-1 basis-60">
            <span className="font-bold">
              {toLook.length} {unit}
              {what}的依據要你看一下：
            </span>
            {tally(toLook, unit)}。這是提醒，不會擋住核可。
          </p>
          <Button size="sm" variant={only ? "default" : "outline"} aria-pressed={only} onClick={() => onOnly(!only)}>
            {only ? "看全部" : "只看要注意的"}
          </Button>
        </div>
      )}
      {!read && (
        <p className="text-ink2">
          依據和內容對不對得上，這次沒有核對{note ? `（${note}）` : ""}。上面只確認了每個依據存不存在。
        </p>
      )}
    </div>
  );
}
