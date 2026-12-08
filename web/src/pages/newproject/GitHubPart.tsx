import { CloudUpload, Loader2, TriangleAlert } from "lucide-react";
import { Input } from "@/components/ui/input";
import type { GitHubChoice, GitHubView, NewForm } from "@/lib/newproject";
import { cn } from "@/lib/utils";

export type GitHubFields = Pick<NewForm, "github" | "owner" | "repo" | "remote" | "confirmed">;

/**
 * Choice is one way to GitHub: a radio named by its title and hint, and the
 * fields it asks for, shown while it is the one picked. The fields are not
 * in the radio's label: what they say is not read out as its name.
 */
function Choice({
  value,
  current,
  onPick,
  title,
  hint,
  disabled,
  children,
}: {
  value: GitHubChoice;
  current: GitHubChoice;
  onPick: (c: GitHubChoice) => void;
  title: string;
  hint?: React.ReactNode;
  disabled?: boolean;
  children?: React.ReactNode;
}) {
  const picked = current === value;
  return (
    <div
      data-github-choice={value}
      data-picked={picked}
      className={cn(
        "rounded-xl border border-border bg-card p-3.5 transition-colors data-[picked=true]:border-foreground/70 data-[picked=true]:ring-1 data-[picked=true]:ring-foreground/70 has-[:focus-visible]:ring-3 has-[:focus-visible]:ring-ring/50",
        disabled ? "opacity-60" : "hover:border-muted-foreground",
      )}
    >
      <label className={cn("flex gap-3", disabled ? "cursor-not-allowed" : "cursor-pointer")}>
        <input type="radio" name="github" checked={picked} disabled={disabled} onChange={() => onPick(value)} className="mt-1 size-4 shrink-0 accent-[var(--foreground)]" />
        <span className="min-w-0 flex-1">
          <span className="block text-[15px] font-bold">{title}</span>
          {hint && <span className="block text-[13.5px] leading-relaxed text-muted-foreground">{hint}</span>}
        </span>
      </label>
      {picked && children && <div className="mt-3 sm:pl-7">{children}</div>}
    </div>
  );
}

const FieldProblem = ({ id, children }: { id: string; children?: string }) =>
  children ? (
    <span id={id} role="alert" className="mt-1 block text-[13px] text-destructive">
      {children}
    </span>
  ) : null;

/**
 * GitHubPart is where the person says how the project goes on GitHub: a
 * private repository made with their gh (ticked to confirm, by its name), a
 * repository they have, the origin the folder has, or not now.
 */
export function GitHubPart({
  fields,
  onChange,
  github,
  origin,
  problems,
  laterText = "專案照樣建好。開工前要連上：之後從專案的總覽連。",
}: {
  fields: GitHubFields;
  onChange: (change: Partial<GitHubFields>) => void;
  /** Who gh is logged in as; undefined while asking. */
  github?: GitHubView;
  /** The origin the folder has, when it has one. */
  origin?: string;
  problems: Record<string, string>;
  laterText?: string;
}) {
  const pick = (github: GitHubChoice) => onChange({ github, confirmed: false });
  if (origin) {
    return (
      <div className="grid gap-2.5" role="radiogroup" aria-label="怎麼連上 GitHub">
        <Choice
          value="origin"
          current={fields.github}
          onPick={pick}
          title="用這個資料夾已經接上的 repo"
          hint={
            <>
              <span className="break-all font-mono">{origin}</span>
              <br />
              推上那裡還沒有的分支；已經有的不會動，也不會覆蓋。
            </>
          }
        />
        <Choice value="later" current={fields.github} onPick={pick} title="先不推" hint={laterText} />
      </div>
    );
  }
  const canCreate = !!github?.installed && !!github.user;
  const name = `${fields.owner.trim()}/${fields.repo.trim()}`;
  const createHint = !github ? (
    <>
      <Loader2 className="mr-1 inline size-3.5 animate-spin" aria-hidden />
      問 gh 你登入的是哪個帳號…
    </>
  ) : !github.installed ? (
    "這台電腦沒有 gh。到 https://cli.github.com 安裝，在終端機 gh auth login 登入後，重新整理這一頁。"
  ) : !github.user ? (
    "gh 還沒登入。在終端機執行 gh auth login，登入後重新整理這一頁。"
  ) : (
    `只有你（和你加進去的人）看得到。用 gh 登入的帳號 ${github.user} 建立。`
  );
  return (
    <div className="grid gap-2.5" role="radiogroup" aria-label="怎麼連上 GitHub">
      <Choice value="create" current={fields.github} onPick={pick} title="用我的 gh 帳號建一個私人 repo" hint={createHint} disabled={!canCreate}>
        <div className="grid gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Input
              aria-label="repo 的擁有者"
              value={fields.owner}
              onChange={(e) => onChange({ owner: e.target.value, confirmed: false })}
              className="h-9 w-[150px] font-mono"
              autoComplete="off"
              aria-invalid={!!problems.repo}
            />
            <span className="font-mono text-muted-foreground">/</span>
            <Input
              aria-label="repo 的名字"
              value={fields.repo}
              onChange={(e) => onChange({ repo: e.target.value, confirmed: false })}
              className="h-9 min-w-0 flex-1 basis-[160px] font-mono"
              autoComplete="off"
              aria-invalid={!!problems.repo}
              aria-describedby={problems.repo ? "repo-problem" : undefined}
            />
          </div>
          <FieldProblem id="repo-problem">{problems.repo}</FieldProblem>
          <span className="text-[13px] text-muted-foreground">擁有者可以換成你所在的組織。</span>
          {!problems.repo && (
            <label className="flex cursor-pointer items-start gap-2.5 rounded-lg border-l-4 border-signal bg-signal/10 px-3 py-2.5 text-[14px]" data-confirm-create>
              <input type="checkbox" checked={fields.confirmed} onChange={(e) => onChange({ confirmed: e.target.checked })} className="mt-0.5 size-4 shrink-0 cursor-pointer accent-[var(--foreground)]" />
              <span>
                在 GitHub 建立 <b className="break-all font-mono">{name}</b>（私人）
              </span>
            </label>
          )}
        </div>
      </Choice>
      <Choice value="remote" current={fields.github} onPick={pick} title="我已經有一個 repo" hint="貼上它的網址（GitHub 上 Code 按鈕裡的那個）。它最好是空的；已經有的分支不會被覆蓋。">
        <Input
          aria-label="repo 的網址"
          value={fields.remote}
          onChange={(e) => onChange({ remote: e.target.value })}
          placeholder="https://github.com/你的帳號/專案.git"
          className="h-9 font-mono"
          autoComplete="off"
          aria-invalid={!!problems.remote}
          aria-describedby={problems.remote ? "remote-problem" : undefined}
        />
        <FieldProblem id="remote-problem">{problems.remote}</FieldProblem>
      </Choice>
      <Choice value="later" current={fields.github} onPick={pick} title="先不連" hint={laterText} />
      {github?.installed && !github.user && github.problem && (
        <p className="flex items-start gap-2 text-[13px] text-muted-foreground">
          <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
          <span className="break-words">gh 說：{github.problem}</span>
        </p>
      )}
      <p className="flex items-center gap-1.5 text-[13px] text-muted-foreground">
        <CloudUpload className="size-3.5 shrink-0" aria-hidden /> 工單是 GitHub 的 issue，程式透過 pull request 合併：開工前一定要連上。
      </p>
    </div>
  );
}
