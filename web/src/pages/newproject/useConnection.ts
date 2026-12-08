import { useCallback, useEffect, useRef, useState } from "react";
import { newProject, type ConnectRequest, type ConnectView } from "@/lib/newproject";

/**
 * useConnection follows the connection of a project to GitHub: what the
 * server says of it, asked again every second while `awkit connect` works,
 * and again when moved changes (the project's stream said so).
 */
export function useConnection(id: string | undefined, moved = 0) {
  const [view, setView] = useState<ConnectView>();
  const [error, setError] = useState<Error>();
  // A connection this page started, whose process has not written yet.
  const [waiting, setWaiting] = useState(false);
  // Counts the connections started here: an answer asked for before the
  // last one started is of the one before, and is let go.
  const started = useRef(0);

  const load = useCallback(async () => {
    if (!id) return;
    const asked = started.current;
    try {
      const v = await newProject.connectView(id);
      if (asked !== started.current) return;
      setView(v);
      setError(undefined);
      if (v.record) setWaiting(false);
    } catch (e) {
      if (asked === started.current) setError(e as Error);
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load, moved]);

  const working = waiting || view?.record?.state === "working";
  useEffect(() => {
    if (!working) return;
    const timer = setInterval(() => void load(), 1000);
    return () => clearInterval(timer);
  }, [working, load]);

  /** start starts `awkit connect`; what the server refuses is thrown. */
  const start = useCallback(
    async (body: ConnectRequest, project = id) => {
      if (!project) return;
      await newProject.connect(project, body);
      // The server put the record of the one before away before it
      // started this one: what is read from now on is this one's.
      started.current++;
      setWaiting(true);
      setView((v) => (v ? { ...v, record: null } : v));
    },
    [id],
  );

  return { view, error, working, start, reload: load };
}
