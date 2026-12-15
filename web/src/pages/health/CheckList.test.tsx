import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProjectProvider } from "@/app/project";
import type { Check, ImageView } from "@/lib/api";
import { Checks } from "@/pages/health/CheckList";

interface Sent {
  method: string;
  url: string;
  body?: unknown;
}

/** serve stands in for the workbench's server: a project, its agent image as image says, and what the page sent. */
function serve(image: ImageView) {
  const sent: Sent[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      sent.push({ method, url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      const reply = (code: number, body: unknown) => new Response(JSON.stringify(body), { status: code, headers: { "Content-Type": "application/json" } });
      if (url.endsWith("/image/build")) {
        image.building = true;
        image.started_at = "2026-12-15T10:00:00Z";
        return reply(202, {});
      }
      if (url.endsWith("/image")) return reply(200, image);
      if (url.includes("/run/output")) return reply(200, { exists: true, text: "#1 [1/9] FROM node:22\n", next: 22, fresh: true });
      if (url.endsWith("/health/clean")) return reply(200, { results: [{ name: "loop_count", done: true, message: "Deleted" }] });
      if (url.endsWith("/status")) return reply(200, { timestamp_utc: "", root: "", run: { state: "no_lock", session: {} }, control: { stop_present: false } });
      if (url.includes("/tickets")) return reply(200, { tickets: { open: [], done: 0 }, stages: [], asked_at: "" });
      if (url.includes("/events")) return reply(200, { events: [] });
      if (url.endsWith("/plans")) return reply(200, { plans: [] });
      if (url.endsWith("/engine")) return reply(200, { going: false, lanes: [], earlier: 0, limits: { failures: 3, reviews: 3, conflicts: 3 }, pending: [], replies: [] });
      return reply(404, { error: "no" });
    }),
  );
  return sent;
}

const IMAGE = "awkit-agent:34a588e063b0";
const files = Array.from({ length: 10 }, (_, i) => `docs/part-${i}.md`);
const checks: Check[] = [
  { id: "git-status", found: "changes", facts: { files }, name: "Git Status", status: "warning", message: "the working tree has changes" },
  { id: "agent-image", found: "not-built", facts: { image: IMAGE }, name: "Agent image", status: "error", message: `${IMAGE} is not built: awkit image build builds it. Or, to run the agents on this computer instead` },
  { id: "loop-count", found: "left", facts: { count: 7 }, name: "Loop Count", status: "warning", message: "loop_count = 7", can_clean: true, clean_key: "state" },
];

function show(onChanged = vi.fn()) {
  render(
    <ProjectProvider project={{ id: "p1", path: "D:/beta-tennis", name: "beta-tennis" }}>
      <Checks checks={checks} loading={false} onChanged={onChanged} />
    </ProjectProvider>,
  );
  return onChanged;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Checks", () => {
  it("says each finding in the page's words, the worst first, with no terminal English", () => {
    serve({ image: IMAGE, containers: true, building: false, built: false, log: false });
    show();
    const items = screen.getAllByRole("listitem").filter((li) => li.hasAttribute("data-check"));
    expect(items.map((li) => li.getAttribute("data-check"))).toEqual(["agent-image", "git-status", "loop-count"]);
    expect(within(items[0]).getByText("執行環境")).toBeTruthy();
    expect(items[0].textContent).toContain(IMAGE);
    expect(document.body.textContent).not.toMatch(/Git Status|Agent image|is not built|awkit image build/);
  });

  it("builds the agent image from the page, and shows what the build says", async () => {
    const sent = serve({ image: IMAGE, containers: true, building: false, built: false, log: false });
    show();
    const build = await screen.findByRole("button", { name: /建立執行環境/ });
    await userEvent.click(build);
    expect(sent.some((s) => s.method === "POST" && s.url.endsWith("/api/projects/p1/image/build"))).toBe(true);
    await screen.findByText(/建立中/);
    expect(screen.getByRole("button", { name: /停止/ })).toBeTruthy();
    await waitFor(() => expect(sent.some((s) => s.url.includes("/run/output?log=image"))).toBe(true));
    expect((await screen.findByLabelText("輸出")).textContent).toContain("FROM node:22");
  });

  it("lists the paths that have changes, the rest on asking", async () => {
    serve({ image: IMAGE, containers: true, building: false, built: false, log: false });
    show();
    const list = document.querySelector('[data-check="git-status"] [data-check-list]') as HTMLElement;
    expect(within(list).getAllByText(/docs\/part-/)).toHaveLength(8);
    await userEvent.click(within(list).getByRole("button", { name: "還有 2 項，全部顯示" }));
    expect(within(list).getAllByText(/docs\/part-/)).toHaveLength(10);
  });

  it("clears what earlier runs left behind, and has the checks asked again", async () => {
    const sent = serve({ image: IMAGE, containers: true, building: false, built: false, log: false });
    const onChanged = show();
    await userEvent.click(screen.getByRole("button", { name: /清掉/ }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    const clean = sent.find((s) => s.url.endsWith("/health/clean"));
    expect(clean?.body).toEqual({ clean_key: "state" });
  });
});
