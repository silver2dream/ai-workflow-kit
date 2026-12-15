import { useEffect, useRef, useState } from "react";
import { TerminalSquare } from "lucide-react";
import { Empty } from "@/components/bits";
import { useProject } from "@/app/project";
import { api } from "@/lib/api";

/**
 * Console follows a log the page can read (run, or image), a piece at a time,
 * scrolled to its end while the person does not scroll up. It reads it again
 * every two seconds while going.
 */
export function Console({ log, going, empty }: { log: string; going: boolean; empty?: { title: string; body: string } }) {
  const { project } = useProject();
  const [text, setText] = useState("");
  const [missing, setMissing] = useState(false);
  const next = useRef(0);
  const box = useRef<HTMLPreElement>(null);
  const follow = useRef(true);

  useEffect(() => {
    let alive = true;
    next.current = 0;
    follow.current = true;
    setText("");
    setMissing(false);
    const read = async () => {
      try {
        const out = await api.runOutput(project.id, log, next.current);
        if (!alive) return;
        setMissing(!out.exists);
        if (out.exists) {
          next.current = out.next;
          if (out.fresh) setText(out.text);
          else if (out.text) setText((t) => (t + out.text).slice(-200_000));
        }
      } catch {
        // Read again with the next tick.
      }
    };
    void read();
    const timer = going ? window.setInterval(read, 2000) : undefined;
    return () => {
      alive = false;
      if (timer) window.clearInterval(timer);
    };
  }, [project.id, log, going]);

  useEffect(() => {
    const el = box.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [text]);

  if (missing) {
    const said = empty ?? { title: "這份輸出還沒有內容", body: "開始工作之後，engine 和執行者說的話會出現在這裡。" };
    return (
      <Empty icon={TerminalSquare} title={said.title}>
        {said.body}
      </Empty>
    );
  }
  return (
    <pre
      ref={box}
      tabIndex={0}
      aria-label="輸出"
      data-log={log}
      onScroll={(e) => {
        const el = e.currentTarget;
        follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
      className="max-h-[520px] min-h-[220px] overflow-auto whitespace-pre-wrap break-words bg-rail px-4 py-3 font-mono text-[12.5px] leading-relaxed text-white/85 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
    >
      {text || "…"}
    </pre>
  );
}
