import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ConnectRecord, FolderView } from "@/lib/newproject";
import { NewProjectPage } from "./NewProjectPage";

interface Sent {
  method: string;
  url: string;
  body?: Record<string, unknown>;
}

const empty: FolderView = {
  path: "D:\\games\\tennis",
  exists: false,
  empty: true,
  git: null,
  awk: false,
  ready: false,
  own_rules: false,
  defaults: { name: "tennis", preset: "generic", implementer: "codex", integration: "develop", release: "main" },
  presets: [
    { name: "generic", repos: [{ name: "root", path: "./" }], skeleton: false },
    { name: "godot-go", repos: [{ name: "backend", path: "backend/" }, { name: "frontend", path: "frontend/" }], skeleton: true },
  ],
  tools: { claude: true, codex: true, gh: true },
};

/**
 * server stands in for the workbench: a folder it sees, gh logged in as
 * octocat, and connections that go as runs says: after the nth connection
 * starts, its record is read as runs[n-1] says, one after another, the last
 * one again and again. Before any starts, there is none.
 */
function server(view: FolderView, runs: (ConnectRecord | null)[][], setup: { status: number; body: unknown } = { status: 200, body: null }) {
  const sent: Sent[] = [];
  let posts = 0;
  let read = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      sent.push({ method, url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      const reply = (code: number, body: unknown) => new Response(code === 202 ? null : JSON.stringify(body), { status: code, headers: { "Content-Type": "application/json" } });
      if (url === "/api/github") return reply(200, { installed: true, user: "octocat" });
      if (url === "/api/new/inspect") return reply(200, view);
      if (url === "/api/new") {
        if (setup.status !== 200) return reply(setup.status, setup.body);
        return reply(200, { project: { id: "p1", path: view.path, name: "Tennis" }, wrote: true, git: { initialized: true, committed: ["a", "b"], created: "develop" }, warnings: [] });
      }
      if (url === "/api/projects/p1/connect" && method === "POST") {
        posts++;
        read = 0;
        return reply(202, null);
      }
      if (url === "/api/projects/p1/connect") {
        const records = posts === 0 ? [null] : runs[posts - 1];
        const record = records[Math.min(read, records.length - 1)];
        read++;
        return reply(200, { origin: "", repo: "", integration: "develop", release: "main", record });
      }
      return reply(404, { error: "no" });
    }),
  );
  return sent;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

async function lookAt(path: string) {
  await userEvent.type(screen.getByLabelText("資料夾的完整路徑"), path);
  await userEvent.click(screen.getByRole("button", { name: /看看這個資料夾/ }));
  await screen.findByText(/按下「建立專案」之後/);
}

const done: ConnectRecord = { pid: 9, state: "done", step: "done", repo: "octocat/tennis", created: true, pushed: ["main", "develop"], already: [], differ: [], lines: [], started: "", updated: "2" };

describe("NewProjectPage", () => {
  it("sets a folder up and puts it on GitHub, making the repository only once it is ticked", async () => {
    const sent = server(empty, [[null, { ...done, state: "working", step: "push main", pushed: ["main"] }, done]]);
    const changed = vi.fn();
    render(<NewProjectPage onChanged={changed} />);
    await lookAt("D:\\games\\tennis");

    expect(screen.getByText("這個資料夾還不存在：工作台會建立它。")).toBeInTheDocument();
    const create = screen.getByRole("button", { name: /建立專案/ });
    // gh answered: a private repository of octocat's, the name of the folder.
    await waitFor(() => expect(screen.getByLabelText("repo 的擁有者")).toHaveValue("octocat"));
    expect(screen.getByLabelText("repo 的名字")).toHaveValue("tennis");
    expect(create).toBeDisabled();
    expect(screen.getByText("勾選確認之後，才會在 GitHub 建立 repo")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("checkbox", { name: /在 GitHub 建立 octocat\/tennis（私人）/ }));
    expect(create).toBeEnabled();
    // Changing the name takes the confirmation back.
    await userEvent.type(screen.getByLabelText("repo 的名字"), "-arena");
    expect(create).toBeDisabled();
    await userEvent.click(screen.getByRole("checkbox", { name: /octocat\/tennis-arena/ }));
    await userEvent.click(create);

    await screen.findByText("專案建好了", {}, { timeout: 4000 });
    const setup = sent.find((s) => s.url === "/api/new");
    expect(setup?.body).toMatchObject({ path: "D:\\games\\tennis", name: "tennis", preset: "generic", implementer: "codex", integration: "develop", release: "main" });
    expect(setup?.body).not.toHaveProperty("github");
    const connect = sent.find((s) => s.url === "/api/projects/p1/connect" && s.method === "POST");
    expect(connect?.body).toEqual({ create: "octocat/tennis-arena", confirm: "octocat/tennis-arena" });
    expect(changed).toHaveBeenCalled();
    const steps = within(screen.getByRole("list", { name: "連上 GitHub 的步驟" }));
    expect(steps.getByText("建好了 octocat/tennis")).toBeInTheDocument();
    expect(steps.getAllByText("推上去了")).toHaveLength(2);
    expect(screen.getByRole("link", { name: /打開專案/ })).toHaveAttribute("href", "#/p/p1/overview");
  });

  it("says why a folder cannot be set up, and offers no form", async () => {
    server({ ...empty, exists: true, empty: false, refused: "files", problem: "D:\\games\\tennis has files and is no git repository (secret.env)" }, []);
    render(<NewProjectPage onChanged={() => {}} />);
    await userEvent.type(screen.getByLabelText("資料夾的完整路徑"), "D:\\games\\tennis");
    await userEvent.click(screen.getByRole("button", { name: /看看這個資料夾/ }));
    expect(await screen.findByText(/工作台沒辦法替你判斷/)).toBeInTheDocument();
    expect(screen.getByText(/secret\.env/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /建立專案/ })).not.toBeInTheDocument();
  });

  it("says what to do when git does not know who commits, and tries again", async () => {
    const sent = server(empty, [], { status: 409, body: { code: "identity", error: "git does not know who you are" } });
    render(<NewProjectPage onChanged={() => {}} />);
    await lookAt("D:\\games\\tennis");
    await userEvent.click(screen.getByRole("radio", { name: /先不連/ }));
    await userEvent.click(screen.getByRole("button", { name: /建立專案/ }));
    expect(await screen.findByText(/git config --global user.name/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /再試一次/ }));
    await waitFor(() => expect(sent.filter((s) => s.url === "/api/new")).toHaveLength(2));
    expect(sent.some((s) => s.url.endsWith("/connect") && s.method === "POST")).toBe(false);
  });

  it("follows a connection that failed, and tries it again from there", async () => {
    const failed: ConnectRecord = { ...done, state: "failed", step: "push develop", why: "auth", error: "could not read Username", pushed: ["main"], updated: "1" };
    const sent = server(empty, [[failed], [{ ...failed, state: "working", why: undefined }, done]]);
    render(<NewProjectPage onChanged={() => {}} />);
    await lookAt("D:\\games\\tennis");
    await waitFor(() => expect(screen.getByLabelText("repo 的擁有者")).toHaveValue("octocat"));
    await userEvent.click(screen.getByRole("checkbox", { name: /在 GitHub 建立/ }));
    await userEvent.click(screen.getByRole("button", { name: /建立專案/ }));
    expect(await screen.findByText(/gh auth setup-git/)).toBeInTheDocument();
    expect(screen.getByText("專案建好了，但還沒連上 GitHub")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "之後再連 GitHub" })).toHaveAttribute("href", "#/p/p1/connect");
    await userEvent.click(screen.getByRole("button", { name: /再試一次/ }));
    await screen.findByText("專案建好了", {}, { timeout: 4000 });
    expect(sent.filter((s) => s.url === "/api/projects/p1/connect" && s.method === "POST")).toHaveLength(2);
  });
});
