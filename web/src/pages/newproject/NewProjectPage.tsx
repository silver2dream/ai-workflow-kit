import { useEffect, useMemo, useState } from "react";
import { ArrowRight, FolderOpen, FolderSearch, HeartPulse, Loader2, RotateCw, Sparkles, TriangleAlert, Users } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { PageHead, Panel, PanelHead, Problem } from "@/components/bits";
import { ApiError } from "@/lib/api";
import { href } from "@/lib/router";
import {
  connectRequest,
  formFrom,
  formProblems,
  newProject,
  newRequest,
  plan,
  REFUSAL,
  setupFailure,
  type FolderView,
  type GitHubView,
  type NewForm,
  type NewResult,
} from "@/lib/newproject";
import { cn } from "@/lib/utils";
import { ConnectProgress, Step } from "./ConnectProgress";
import { GitHubPart } from "./GitHubPart";
import { useConnection } from "./useConnection";

/** What each preset is, in the person's words. */
const PRESET_WORDS: Record<string, { title: string; about: string }> = {
  generic: { title: "一般專案", about: "任何一個 repo、任何語言。建置和測試的指令之後在設定頁填。" },
  "godot-go": { title: "遊戲：Go 後端 + Godot C# 前端", about: "一個 repo 裡有 backend/ 與 frontend/，可以順便建好專案骨架。" },
};

const IMPLEMENTER_WORDS: Record<string, { title: string; about: string }> = {
  codex: { title: "Codex", about: "OpenAI 的 Codex CLI" },
  "claude-code": { title: "Claude Code", about: "Anthropic 的 Claude Code" },
};

function Section({ n, title, sub, children, id }: { n: number; title: string; sub?: string; children: React.ReactNode; id?: string }) {
  return (
    <Panel className="mb-5" aria-labelledby={id}>
      <PanelHead
        title={
          <span id={id} className="flex items-center gap-2.5">
            <span className="grid size-7 place-items-center rounded-full bg-rail text-[14px] font-black text-white">{n}</span>
            {title}
          </span>
        }
        sub={sub}
      />
      <div className="px-5 pb-5">{children}</div>
    </Panel>
  );
}

const FieldProblem = ({ id, children }: { id: string; children?: string }) =>
  children ? (
    <p id={id} role="alert" className="text-[13px] text-destructive">
      {children}
    </p>
  ) : null;

/** What the workbench saw in the folder, in a line or two. */
function Seen({ view }: { view: FolderView }) {
  const lines: string[] = [];
  if (!view.exists) lines.push("這個資料夾還不存在：工作台會建立它。");
  else if (view.empty) lines.push("空的資料夾。");
  if (view.git) {
    lines.push(
      view.git.commit
        ? `已經是 git repo，在 ${view.git.branch || "（沒有分支）"} 分支${view.git.dirty ? "，有還沒 commit 的改動（不會動到）" : ""}。`
        : "已經是 git repo，還沒有任何 commit。",
    );
    if (view.git.origin) lines.push(`已經接上 ${view.git.repo || view.git.origin}。`);
  } else if (view.exists && !view.empty && view.awk) lines.push("還不是 git repo。");
  if (view.awk) lines.push(view.ready ? "已經設定好 AWK，git 也準備好了：加進工作台就能用。" : "已經設定過 AWK（awkit init 做過）：設定不會重寫，只補上 git。");
  if (view.own_rules) lines.push("裡面有專案自己的規則，會保留。");
  return (
    <ul className="mt-3 grid gap-1 text-[14px] text-ink2" data-folder-seen>
      {lines.map((l) => (
        <li key={l}>{l}</li>
      ))}
    </ul>
  );
}

function Radio({ name, checked, onPick, title, about, disabled }: { name: string; checked: boolean; onPick: () => void; title: string; about: string; disabled?: boolean }) {
  return (
    <label
      className={cn(
        "flex gap-3 rounded-xl border border-border bg-card p-3 transition-colors has-[:checked]:border-foreground/70 has-[:checked]:ring-1 has-[:checked]:ring-foreground/70 has-focus-visible:ring-3 has-focus-visible:ring-ring/50",
        disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer hover:border-muted-foreground",
      )}
    >
      <input type="radio" name={name} checked={checked} disabled={disabled} onChange={onPick} className="mt-1 size-4 shrink-0 accent-[var(--foreground)]" />
      <span className="min-w-0">
        <span className="block text-[15px] font-bold">{title}</span>
        <span className="block text-[13.5px] leading-relaxed text-muted-foreground">{about}</span>
      </span>
    </label>
  );
}

/** The project part of the form: what `awkit init` asks. */
function ProjectPart({ form, view, problems, set }: { form: NewForm; view: FolderView; problems: Record<string, string>; set: (c: Partial<NewForm>) => void }) {
  const preset = view.presets.find((p) => p.name === form.preset);
  const repos = preset?.repos ?? [];
  return (
    <div className="grid gap-5">
      <div className="grid gap-1.5">
        <Label htmlFor="new-name">名稱</Label>
        <Input id="new-name" value={form.name} onChange={(e) => set({ name: e.target.value })} aria-invalid={!!problems.name} aria-describedby={problems.name ? "name-problem" : undefined} className="max-w-md" autoComplete="off" />
        <FieldProblem id="name-problem">{problems.name}</FieldProblem>
      </div>
      <fieldset className="grid gap-2">
        <legend className="mb-1.5 text-[14px] font-bold">這是什麼樣的專案</legend>
        <div className="grid gap-2 md:grid-cols-2">
          {view.presets.map((p) => (
            <Radio
              key={p.name}
              name="preset"
              checked={form.preset === p.name}
              onPick={() => set({ preset: p.name, skeleton: p.skeleton && view.empty, decided: {}, contract: "" })}
              title={PRESET_WORDS[p.name]?.title ?? p.name}
              about={PRESET_WORDS[p.name]?.about ?? ""}
            />
          ))}
        </div>
        {preset?.skeleton && (
          <label className="mt-1 flex cursor-pointer items-start gap-2.5 text-[14px]">
            <input type="checkbox" checked={form.skeleton} onChange={(e) => set({ skeleton: e.target.checked })} className="mt-0.5 size-4 shrink-0 cursor-pointer accent-[var(--foreground)]" />
            <span>
              順便建好專案骨架（{repos.map((r) => r.path).join("、")}）：一個能編譯、有測試的起點。
            </span>
          </label>
        )}
      </fieldset>
      <fieldset className="grid gap-2">
        <legend className="mb-1.5 text-[14px] font-bold">誰寫程式</legend>
        <div className="grid gap-2 md:grid-cols-2">
          {["codex", "claude-code"].map((w) => {
            const installed = w === "codex" ? view.tools.codex : view.tools.claude;
            return (
              <Radio
                key={w}
                name="implementer"
                checked={form.implementer === w}
                onPick={() => set({ implementer: w })}
                title={IMPLEMENTER_WORDS[w].title}
                about={`${IMPLEMENTER_WORDS[w].about}${installed ? "，這台電腦有裝" : "，這台電腦還沒裝"}`}
              />
            );
          })}
        </div>
        <p className="text-[13px] text-muted-foreground">議會與審查用 Claude Code。之後可以在設定頁換。</p>
      </fieldset>
      <fieldset className="grid gap-2">
        <legend className="mb-1.5 text-[14px] font-bold">分支</legend>
        <div className="grid gap-3 sm:grid-cols-2">
          {(
            [
              ["integration", "整合分支", "每張工單的 PR 合併到這裡"],
              ["release", "發版分支", "發版時從整合分支合併過來"],
            ] as const
          ).map(([key, label, about]) => (
            <div key={key} className="grid gap-1">
              <Label htmlFor={`new-${key}`}>{label}</Label>
              <Input
                id={`new-${key}`}
                value={form[key]}
                onChange={(e) => set({ [key]: e.target.value })}
                className="font-mono"
                autoComplete="off"
                aria-invalid={!!problems[key]}
                aria-describedby={problems[key] ? `${key}-problem` : undefined}
              />
              <span className="text-[13px] text-muted-foreground">{about}</span>
              <FieldProblem id={`${key}-problem`}>{problems[key]}</FieldProblem>
            </div>
          ))}
        </div>
      </fieldset>
      <fieldset className="grid gap-2">
        <legend className="mb-1.5 text-[14px] font-bold">已經決定的事（可以空著）</legend>
        <p className="-mt-1 text-[13px] text-muted-foreground">語言、框架、架構上已經定案的，用你自己的話寫。會寫進專案的規則，AI 照著做；還沒決定就空著，之後議會會討論。</p>
        {repos.map((r) => (
          <div key={r.name} className="grid gap-1">
            <Label htmlFor={`decided-${r.name}`}>{r.path === "./" ? "整個專案" : r.path}</Label>
            <Textarea
              id={`decided-${r.name}`}
              value={form.decided[r.name] ?? ""}
              onChange={(e) => set({ decided: { ...form.decided, [r.name]: e.target.value } })}
              rows={2}
              placeholder={r.name === "backend" ? "例如：Go 1.27，標準函式庫的 net/http，資料存 PostgreSQL" : r.name === "frontend" ? "例如：Godot 4.5 .NET，C#" : "例如：TypeScript + React，資料存 SQLite"}
            />
          </div>
        ))}
        {repos.length > 1 && (
          <div className="grid gap-1">
            <Label htmlFor="new-contract">前後端之間的約定放在哪裡</Label>
            <Input id="new-contract" value={form.contract} onChange={(e) => set({ contract: e.target.value })} placeholder={`例如 ${repos[0].path}api/proto/`} className="max-w-md font-mono" autoComplete="off" />
          </div>
        )}
      </fieldset>
    </div>
  );
}

type Phase = { kind: "form" } | { kind: "creating" } | { kind: "failed"; code?: string; message: string } | { kind: "created"; result: NewResult };

/**
 * NewProjectPage sets a project up from a folder: what `awkit init` asks,
 * git, and GitHub (workbench design.md, 4b). The first part is done by the
 * server in the request; putting it on GitHub is `awkit connect`, followed
 * here as it goes.
 */
export function NewProjectPage({ onChanged }: { onChanged: () => void }) {
  const [path, setPath] = useState("");
  const [looking, setLooking] = useState(false);
  const [lookProblem, setLookProblem] = useState("");
  const [view, setView] = useState<FolderView>();
  const [form, setForm] = useState<NewForm>();
  const [github, setGitHub] = useState<GitHubView>();
  const [phase, setPhase] = useState<Phase>({ kind: "form" });
  const [connectProblem, setConnectProblem] = useState("");
  const [retrying, setRetrying] = useState(false);
  const created = phase.kind === "created" ? phase.result.project.id : undefined;
  const connection = useConnection(created);

  useEffect(() => {
    newProject
      .github()
      .then(setGitHub)
      .catch(() => setGitHub({ installed: false, user: "" }));
  }, []);

  // gh answers after the form was started: the choice and the owner follow.
  useEffect(() => {
    if (!github?.user || !view || !form || form.owner) return;
    setForm({ ...form, owner: github.user, github: form.github === "later" && !view.git?.origin ? "create" : form.github });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [github]);

  async function look(event?: React.SyntheticEvent) {
    event?.preventDefault();
    setLooking(true);
    setLookProblem("");
    try {
      const seen = await newProject.inspect(path.trim());
      setView(seen);
      setForm(formFrom(seen, github?.user ?? ""));
      setPhase({ kind: "form" });
    } catch (e) {
      setLookProblem((e as Error).message);
    } finally {
      setLooking(false);
    }
  }

  const problems = useMemo(() => (form && view ? formProblems(form, view) : {}), [form, view]);
  const steps = useMemo(() => (form && view ? plan(form, view) : []), [form, view]);
  const set = (change: Partial<NewForm>) => setForm((f) => (f ? { ...f, ...change } : f));

  async function startConnect(project: string) {
    if (!form) return;
    const body = connectRequest(form);
    if (!body) return;
    setConnectProblem("");
    try {
      await connection.start(body, project);
    } catch (e) {
      setConnectProblem((e as Error).message);
    }
  }

  async function create() {
    if (!form || !view) return;
    setPhase({ kind: "creating" });
    try {
      const result = await newProject.create(newRequest(form));
      setPhase({ kind: "created", result });
      onChanged();
      await startConnect(result.project.id);
    } catch (e) {
      setPhase({ kind: "failed", code: e instanceof ApiError ? e.code : undefined, message: (e as Error).message });
    }
  }

  async function retryConnect() {
    if (!created) return;
    setRetrying(true);
    await startConnect(created);
    setRetrying(false);
  }

  const busy = phase.kind === "creating" || phase.kind === "created";
  const canSend = !!form && !!view && !view.refused && !view.listed && Object.keys(problems).length === 0;
  const release = form?.release.trim() ?? "";
  const integration = form?.integration.trim() ?? "";
  const record = connection.view?.record ?? null;
  const connectDone = phase.kind === "created" && (form?.github === "later" || record?.state === "done");

  return (
    <div className="max-w-[860px]">
      <PageHead title="新專案" sub="從一個資料夾開始：設定好 AWK、git，連上 GitHub。和終端機的 awkit init、awkit connect 做的是同一件事。" />

      <Section n={1} title="資料夾" sub="專案放在這台電腦的哪裡。可以是還不存在的資料夾，工作台會建立它。" id="new-folder">
        <form onSubmit={look} className="flex flex-wrap gap-2">
          <Input
            aria-label="資料夾的完整路徑"
            value={path}
            onChange={(e) => {
              setPath(e.target.value);
              if (view && !busy) {
                setView(undefined);
                setForm(undefined);
              }
            }}
            placeholder="例如 D:\games\tennis"
            className="h-9 min-w-0 flex-1 basis-[260px] font-mono"
            autoComplete="off"
            disabled={busy}
          />
          <Button type="submit" variant={view ? "outline" : "default"} disabled={looking || busy || !path.trim()}>
            {looking ? <Loader2 className="animate-spin" aria-hidden /> : <FolderSearch aria-hidden />} 看看這個資料夾
          </Button>
        </form>
        {lookProblem && <p role="alert" className="mt-2 text-[13.5px] text-destructive">{lookProblem}</p>}
        {view && !view.refused && <Seen view={view} />}
        {view?.refused && (
          <div className="mt-3 flex gap-2.5 rounded-lg border-l-4 border-signal bg-signal/10 px-4 py-3 text-[14px]" role="alert" data-refused={view.refused}>
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
            <div className="min-w-0">
              <p className="leading-relaxed">{REFUSAL[view.refused] ?? "這個資料夾不能在這裡設定。"}</p>
              {view.problem && <p className="mt-1 break-words font-mono text-[12.5px] text-muted-foreground">{view.problem}</p>}
            </div>
          </div>
        )}
        {view?.listed && (
          <div className="mt-3 flex flex-wrap items-center gap-3 rounded-lg bg-muted px-4 py-3 text-[14px]" data-listed>
            這個資料夾已經在工作台裡了。
            <Button asChild size="sm">
              <a href={href({ project: view.listed, page: "overview", rest: [] })}>打開它</a>
            </Button>
          </div>
        )}
      </Section>

      {view && form && !view.refused && !view.listed && (
        <>
          {!view.awk && (
            <Section n={2} title="專案" sub="和 awkit init 問的一樣。之後都可以在設定頁改。" id="new-project">
              <fieldset disabled={busy} className="contents">
                <ProjectPart form={form} view={view} problems={problems} set={set} />
              </fieldset>
            </Section>
          )}
          <Section n={view.awk ? 2 : 3} title="GitHub" sub="工單、PR 與合併都在 GitHub 上。" id="new-github">
            <fieldset disabled={busy} className="contents">
              <GitHubPart fields={form} onChange={set} github={github} origin={view.git?.origin || undefined} problems={problems} />
            </fieldset>
          </Section>
          <Section n={view.awk ? 3 : 4} title="確認" sub="按下「建立專案」之後，會照順序做這些事：" id="new-confirm">
            <ol className="grid min-w-0 list-decimal gap-1.5 pl-5 text-[14.5px] leading-relaxed [overflow-wrap:anywhere]" data-plan>
              {steps.map((s) => (
                <li key={s}>{s}</li>
              ))}
            </ol>
            {phase.kind === "form" && (
              <div className="mt-4 flex flex-wrap items-center gap-3">
                <Button onClick={create} disabled={!canSend} data-create>
                  <Sparkles aria-hidden /> {view.ready ? "加進工作台" : "建立專案"}
                </Button>
                {!canSend && Object.values(problems)[0] && <span className="text-[13.5px] text-muted-foreground">{Object.values(problems)[0]}</span>}
              </div>
            )}
          </Section>
        </>
      )}

      {phase.kind !== "form" && form && (
        <Panel className={cn("mb-5", phase.kind === "failed" && "border-l-[6px] border-l-signal")} aria-live="polite" data-new-progress={phase.kind}>
          <div className="p-5">
            <div className="mb-4 text-[15.5px] font-extrabold">
              {phase.kind === "creating" ? "正在設定…" : phase.kind === "failed" ? "沒有設定成功" : connectDone ? "專案建好了" : record?.state === "failed" || record?.state === "stopped" ? "專案建好了，但還沒連上 GitHub" : "正在連上 GitHub…"}
            </div>
            <ol aria-label="建立專案的步驟">
              <Step
                state={phase.kind === "creating" ? "here" : phase.kind === "failed" ? "broke" : "done"}
                label="在這台電腦上設定好"
                sub={phase.kind === "created" ? createdWords(phase.result) : undefined}
                last={form.github === "later"}
              />
            </ol>
            {phase.kind === "failed" && (
              <div className="mt-2 grid gap-3 border-t border-border pt-4" data-setup-failure={phase.code}>
                <p className="text-[14.5px] leading-relaxed">{setupFailure(phase.code)}</p>
                <p className="break-words font-mono text-[12.5px] text-muted-foreground">{phase.message}</p>
                <div className="flex flex-wrap gap-3">
                  <Button onClick={create}>
                    <RotateCw aria-hidden /> 再試一次
                  </Button>
                  <Button variant="outline" onClick={() => setPhase({ kind: "form" })}>
                    回到表單
                  </Button>
                </div>
              </div>
            )}
            {phase.kind === "created" && form.github !== "later" && !connectProblem && (
              <div className="mt-3.5">
                <ConnectProgress record={record} choice={form.github} release={release} integration={integration} onRetry={retryConnect} retrying={retrying} />
              </div>
            )}
            {connectProblem && (
              <div className="mt-3 grid gap-3" data-connect-refused>
                <p role="alert" className="text-[13.5px] text-destructive">
                  連上 GitHub 沒能開始：{connectProblem}
                </p>
                <Button className="justify-self-start" onClick={retryConnect} disabled={retrying}>
                  {retrying ? <Loader2 className="animate-spin" aria-hidden /> : <RotateCw aria-hidden />} 再試一次
                </Button>
              </div>
            )}
            {phase.kind === "created" && phase.result.warnings.length > 0 && (
              <ul className="mt-4 grid gap-1 text-[13.5px] text-caution-ink">
                {phase.result.warnings.map((w) => (
                  <li key={w} className="flex gap-1.5">
                    <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                    <span className="break-words">{w}</span>
                  </li>
                ))}
              </ul>
            )}
            {phase.kind === "created" && (connectDone || !!connectProblem || record?.state === "failed" || record?.state === "stopped") && (
              <Next id={phase.result.project.id} connected={connectDone && form.github !== "later"} />
            )}
          </div>
        </Panel>
      )}
      {phase.kind === "created" && connection.error && <Problem title="看不到連上 GitHub 的進度">{connection.error.message}</Problem>}
    </div>
  );
}

function createdWords(result: NewResult): string {
  if (!result.git) return "已經設定好了，加進了工作台";
  const parts: string[] = [];
  if (result.wrote) parts.push("寫好 AWK 的檔案");
  if (result.git.initialized) parts.push("建好 git repo");
  if (result.git.committed?.length) parts.push(`commit 了 ${result.git.committed.length} 個檔案`);
  if (result.git.created) parts.push(`建好 ${result.git.created} 分支`);
  if (result.git.switched) parts.push(`專案資料夾切到 ${result.git.switched}`);
  parts.push("加進了工作台");
  return parts.join("、");
}

/** Next says where the person goes from a project made: open it, check this computer, plan. */
function Next({ id, connected }: { id: string; connected: boolean }) {
  return (
    <div className="mt-5 grid gap-3 border-t border-border pt-4" data-next>
      <div className="flex flex-wrap gap-2">
        <Button asChild>
          <a href={href({ project: id, page: "overview", rest: [] })}>
            <FolderOpen aria-hidden /> 打開專案
          </a>
        </Button>
        {!connected && (
          <Button asChild variant="outline">
            <a href={href({ project: id, page: "connect", rest: [] })}>之後再連 GitHub</a>
          </Button>
        )}
      </div>
      <p className="text-[14px] font-bold">接下來</p>
      <ul className="grid gap-2 text-[14px] text-ink2">
        <li className="flex gap-2">
          <HeartPulse className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span>
            <a className="font-bold text-ring underline-offset-4 hover:underline" href={href({ project: id, page: "health", rest: [] })}>
              健康檢查
            </a>
            ：Docker 有沒有開、AI 工作用的映像建好了沒、Claude Code 與執行者有沒有登入。
          </span>
        </li>
        <li className="flex gap-2">
          <Users className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span>
            <a className="font-bold text-ring underline-offset-4 hover:underline" href={href({ project: id, page: "plans", rest: ["new"] })}>
              開始規劃
            </a>
            ：說你想做什麼，議會寫好文件、列出工單給你核可。
          </span>
        </li>
        <li className="flex gap-2">
          <ArrowRight className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span>工單核可之後，到「執行」開始工作。</span>
        </li>
      </ul>
    </div>
  );
}
