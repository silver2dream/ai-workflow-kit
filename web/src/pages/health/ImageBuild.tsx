import { useEffect, useRef, useState } from "react";
import { CircleStop, Hammer, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { useProject } from "@/app/project";
import { api } from "@/lib/api";
import { useResource } from "@/lib/resource";
import { when } from "@/lib/words";
import { Console } from "@/pages/run/Console";

/**
 * ImageBuild builds the project's agent image from the page: awkit image
 * build, in a process of its own (closing the page does not end it), with
 * what it says as it says it, and a way to stop it. Once it ends, the checks
 * are asked again (onDone).
 */
export function ImageBuild({ onDone }: { onDone: () => void }) {
  const { project } = useProject();
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const image = useResource(() => api.image(project.id), [project.id, tick]);
  const view = image.data;
  const building = !!view?.building;

  // Asked again every two seconds while it builds.
  useEffect(() => {
    if (!building) return;
    const timer = window.setInterval(() => setTick((t) => t + 1), 2000);
    return () => window.clearInterval(timer);
  }, [building]);

  // A build that ends has the checks asked again: built, the image's check
  // passes; not, the output says why.
  const was = useRef(false);
  useEffect(() => {
    if (!view) return;
    if (was.current && !view.building) {
      if (view.built) toast.success("執行環境建好了", { description: "再檢查一次開工前的項目。" });
      onDone();
    }
    was.current = view.building;
  }, [view, onDone]);

  async function build() {
    setBusy(true);
    try {
      await api.buildImage(project.id);
      setTick((t) => t + 1);
    } catch (e) {
      toast.error("建不起來", { description: (e as Error).message });
    } finally {
      setBusy(false);
    }
  }

  async function stop() {
    setBusy(true);
    try {
      await api.stopImage(project.id);
      toast.success("停下來了", { description: "執行環境沒建完；要用時再按一次「建立執行環境」。" });
      setTick((t) => t + 1);
    } catch (e) {
      toast.error("停不下來", { description: (e as Error).message });
    } finally {
      setBusy(false);
    }
  }

  // The last build ended without the image: its output says why. Built, the
  // checks are being asked again.
  const failed = !!view && !view.building && !view.built && view.log;
  const built = !!view && !view.building && view.built;
  if (built) {
    return (
      <p className="mt-2 text-[14px] font-bold text-go" data-image-build="built">
        執行環境建好了，正在重新檢查。
      </p>
    );
  }
  return (
    <div className="mt-2 grid gap-2" data-image-build={building ? "building" : failed ? "failed" : "idle"}>
      <div className="flex flex-wrap items-center gap-2">
        {building ? (
          <>
            <span className="flex items-center gap-1.5 text-[14px] font-bold text-live">
              <Loader2 className="size-4 animate-spin" aria-hidden />
              建立中{view?.started_at ? `，從 ${when(view.started_at)} 開始` : ""}
            </span>
            <Button variant="outline" size="sm" onClick={stop} disabled={busy}>
              <CircleStop aria-hidden /> 停止
            </Button>
          </>
        ) : (
          <Button size="sm" onClick={build} disabled={busy || image.loading}>
            <Hammer aria-hidden /> {failed ? "再建一次" : "建立執行環境"}
          </Button>
        )}
        {!building && <span className="text-[12.5px] text-muted-foreground">在背景建，關掉這一頁也會繼續。</span>}
      </div>
      {failed && <p className="text-[13.5px] font-bold text-destructive">上一次沒有建成，下面的輸出寫了原因。</p>}
      {(building || failed) && (
        <div className="overflow-hidden rounded-lg">
          <Console log="image" going={building} empty={{ title: "還沒有輸出", body: "docker 開始建之後，它說的話會出現在這裡。" }} />
        </div>
      )}
      {image.error && <p className="text-[13px] text-destructive">問不到執行環境：{image.error.message}</p>}
    </div>
  );
}
