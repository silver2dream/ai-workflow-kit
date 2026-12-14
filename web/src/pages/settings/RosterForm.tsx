import { useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Panel, PanelHead } from "@/components/bits";
import type { Defaults, ProviderSettings, RoleTemplate } from "@/lib/settings";
import { cn } from "@/lib/utils";
import { LINE, RoleBadge } from "@/pages/plans/roles";
import { codexEfforts, useModels } from "@/lib/models";
import { CliModelSelect, EffortSelect, Field, ModelSelect, NumberField, SelectField, TextField } from "./fields";
import { BACKENDS, effortLabel, freeID, modelLabel, newKey, onAgy, onClaudeCLI, onCodex, providerNamed, type DraftRole, type DraftRoster, type RosterProblems } from "./model";
import { GROUP_LABEL, inRoster, roleFromTemplate, roleWords, templateGroups } from "./roles";

const LIMITS: { key: keyof DraftRoster["limits"]; label: string; hint: string; unit?: string }[] = [
  { key: "topics", label: "議題最多幾個", hint: "議程上的題目數。題目越多，會開越久、花越多。" },
  { key: "disputes", label: "每題對辯幾個爭點", hint: "其餘的爭點直接交給負責裁定的角色決定。" },
  { key: "dispute_rounds", label: "每個爭點來回幾次", hint: "兩邊各說幾輪，才交給裁定。" },
  { key: "calls", label: "一場最多呼叫模型幾次", hint: "到了就停下來，避免花太多。" },
  { key: "parallel", label: "同時呼叫幾個", hint: "越多越快，但也越容易碰到用量限制。" },
  { key: "timeout_seconds", label: "一次發言最多等多久", hint: "提案、發言、對辯、裁定這類步驟。", unit: "秒" },
  { key: "writing_timeout_seconds", label: "一次寫文件最多等多久", hint: "寫文件、對照規則、排工作清單、照你的意見重讀文件：要讀寫整份文件，會答很久。不會比上一項短。", unit: "秒" },
];

/** OwnsEditor lists what only a role writes, and takes a path more. */
function OwnsEditor({ role, onChange, label, explain }: { role: DraftRole; onChange: (owns: string[]) => void; label: string; explain: boolean }) {
  const [adding, setAdding] = useState("");
  const add = () => {
    const path = adding.trim();
    if (!path) return;
    if (!role.owns.includes(path)) onChange([...role.owns, path]);
    setAdding("");
  };
  return (
    <Field label="負責寫的文件" hint={explain ? "從專案根目錄寫起。資料夾結尾加 /（例如 docs/design/），角色可以在裡面寫、也可以開新檔；也可以是一份檔案（docs/qa/risks.md）。" : undefined}>
      {(id, describedBy) => (
        <div className="grid gap-2">
          {role.owns.length > 0 && (
            <ul className="flex flex-wrap gap-1.5" aria-label={`${label}負責寫的文件`}>
              {role.owns.map((path) => (
                <li key={path} className="flex max-w-full items-center gap-1 rounded-md bg-muted py-0.5 pl-2 pr-0.5 ring-1 ring-inset ring-border">
                  <span className="min-w-0 break-all font-mono text-[12.5px]">{path}</span>
                  <button
                    type="button"
                    aria-label={`不再負責 ${path}`}
                    onClick={() => onChange(role.owns.filter((p) => p !== path))}
                    className="grid size-6 shrink-0 cursor-pointer place-items-center rounded hover:bg-card"
                  >
                    <X className="size-3.5" aria-hidden />
                  </button>
                </li>
              ))}
            </ul>
          )}
          <div className="flex gap-2">
            <Input
              id={id}
              value={adding}
              placeholder="docs/design/"
              aria-describedby={describedBy}
              onChange={(e) => setAdding(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  add();
                }
              }}
              className="h-9 font-mono text-[13px]"
            />
            <Button type="button" variant="outline" onClick={add} disabled={!adding.trim()}>
              <Plus aria-hidden /> 加
            </Button>
          </div>
        </div>
      )}
    </Field>
  );
}

/** AddRole offers the role library: a role written out, to change before it is saved, or a blank one. */
function AddRole({
  open,
  onOpenChange,
  roster,
  templates,
  onPick,
  onBlank,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  roster: DraftRoster;
  templates: RoleTemplate[];
  onPick: (template: RoleTemplate) => void;
  onBlank: () => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-add-role-picker className="max-h-[calc(100dvh-2rem)] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>加一個角色</DialogTitle>
          <DialogDescription>挑一個寫好的角色：名稱、立場和負責的文件都會帶進來，之後都可以改。也可以從空白開始自己寫。</DialogDescription>
        </DialogHeader>
        <div className="-mx-4 min-h-0 overflow-y-auto px-4">
          {templateGroups(templates).map(({ group, templates: list }) => (
            <section key={group} data-role-group={group} className="mb-4">
              <h3 className="mb-2 text-[13px] font-extrabold text-muted-foreground">{GROUP_LABEL[group]}</h3>
              <ul className="grid gap-2 sm:grid-cols-2">
                {list.map((template) => {
                  const words = roleWords(template);
                  const there = inRoster(roster, template);
                  return (
                    <li key={template.id} className="min-w-0">
                      <button
                        type="button"
                        data-template={template.id}
                        disabled={there}
                        onClick={() => onPick(template)}
                        className="grid h-full w-full min-w-0 cursor-pointer content-start gap-1 rounded-lg border border-border bg-background px-3 py-2.5 text-left transition-colors hover:border-foreground/40 hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-55 disabled:hover:border-border disabled:hover:bg-background"
                      >
                        <span className="flex flex-wrap items-baseline gap-x-2">
                          <span className="text-[14.5px] font-extrabold">{words.label}</span>
                          <span className="font-mono text-[12px] text-muted-foreground">{template.id}</span>
                          {there && <span className="text-[12px] font-bold text-muted-foreground">已在名單裡</span>}
                        </span>
                        {words.about && <span className="text-[13px] leading-snug text-ink2">{words.about}</span>}
                        {template.owns.length > 0 && <span className="break-all font-mono text-[12px] text-muted-foreground">負責 {template.owns.join("、")}</span>}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </div>
        <div className="flex justify-end border-t border-border pt-3">
          <Button type="button" variant="outline" data-blank-role onClick={onBlank}>
            <Plus aria-hidden /> 空白角色
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** RosterForm edits who sits at the council's table, and how far a plan may go. */
export function RosterForm({
  roster,
  onChange,
  defaults,
  problems,
  providers,
  templates = [],
}: {
  roster: DraftRoster;
  onChange: (roster: DraftRoster) => void;
  defaults: Defaults;
  problems: RosterProblems;
  /** The configuration's providers as its form has them, when it can be read: the ones the council may answer through. */
  providers?: ProviderSettings[];
  /** The roles "add a role" offers (the server's role_templates); none, and it adds a blank role at once. */
  templates?: RoleTemplate[];
}) {
  const refocus = useRef<string | null>(null);
  const [picking, setPicking] = useState(false);
  const addRole = (role: DraftRole) => {
    refocus.current = `[data-role="${role.key}"] input`;
    setPicking(false);
    onChange({ ...roster, roles: [...roster.roles, role] });
  };
  const blankRole = () => addRole({ key: newKey(), id: freeID(roster), title: "", model: "", effort: "", stance: "", owns: [], decides: false, plans: false });
  useEffect(() => {
    if (!refocus.current) return;
    const target = document.querySelector<HTMLElement>(refocus.current);
    refocus.current = null;
    if (target && !(target as HTMLButtonElement).disabled) target.focus();
  });

  const setRole = (i: number, change: (role: DraftRole) => DraftRole) => onChange({ ...roster, roles: roster.roles.map((r, j) => (j === i ? change(r) : r)) });
  const only = (key: "decides" | "plans", i: number) => onChange({ ...roster, roles: roster.roles.map((r, j) => ({ ...r, [key]: j === i })) });
  const move = (i: number, to: number, button: "up" | "down") => {
    const roles = [...roster.roles];
    const [role] = roles.splice(i, 1);
    roles.splice(to, 0, role);
    refocus.current = `[data-role="${role.key}"] [data-move="${button}"]`;
    onChange({ ...roster, roles });
  };
  // The models and efforts are the Claude CLI's, agy's, Codex's, or a provider's: that vendor's names, typed as they are.
  const provider = (roster.provider ?? "").trim();
  const onCLI = onClaudeCLI(provider);
  const agy = onAgy(provider);
  const codex = onCodex(provider);
  const agyEfforts = defaults.config.agents.agy_efforts ?? defaults.roster.efforts;
  // Codex's efforts are each model's own, by this computer's codex.
  const { models: catalogs } = useModels();
  const codexEffortsOf = (model: string) => codexEfforts(catalogs?.codex, model, defaults.config.agents.codex_efforts);
  const rosterCodexEfforts = codexEffortsOf(roster.model);
  const takes = (efforts: string[], effort: string, model: string) =>
    codex && effort && !efforts.includes(effort) ? `${model.trim() || "Codex 預設的模型"}不收「${effort}」，改選一個。` : undefined;
  // agy and Codex choose their own model and effort where none is named.
  const own = agy ? "agy 自己決定" : codex ? "Codex 自己決定" : "";
  const theProvider = providers ? providerNamed(providers, provider) : undefined;
  const providerModel = theProvider?.model.trim() ?? "";
  const rosterModel = onCLI ? modelLabel(roster.model || defaults.roster.model) : own ? roster.model.trim() || own : roster.model.trim() || providerModel || "沒有";
  const rosterEffort = roster.effort
    ? onCLI || agy
      ? effortLabel(roster.effort)
      : roster.effort
    : onCLI
      ? "Claude CLI 自己的預設"
      : own || "不指定";
  const names = [...new Set((providers ?? []).map((p) => p.name.trim()).filter((n) => n && n !== "claude" && n !== "agy" && n !== "codex"))];
  // Another vendor's models and efforts have other names: they start from its own.
  const switchTo = (next: string) =>
    onChange({ ...roster, provider: next, model: "", effort: "", roles: roster.roles.map((r) => ({ ...r, model: "", effort: "" })) });

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <Panel data-settings="meeting">
        <PanelHead title="整場會議" sub="每個角色沒有另外指定時，都用這裡的。" />
        {(problems.meeting ?? []).length > 0 && (
          <ul role="alert" data-roster-meeting-problems className="mx-5 mb-3 grid gap-1 rounded-lg border-l-4 border-destructive bg-destructive/5 px-4 py-2.5 text-[13.5px] font-bold text-destructive">
            {(problems.meeting ?? []).map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <div className="grid gap-4 px-5 pb-5 sm:grid-cols-2 xl:grid-cols-4">
          <TextField label="寫文件用的語言" value={roster.language} placeholder="跟需求同一種語言" onChange={(language) => onChange({ ...roster, language })} hint="例如「繁體中文」。不填就跟你寫的需求一樣。" />
          <SelectField
            label="誰來回答"
            value={roster.provider ?? ""}
            options={[
              { value: "", label: "預設（Claude CLI）" },
              ...(provider === "claude" ? [{ value: roster.provider ?? "", label: "Claude CLI" }] : []),
              { value: "agy", label: BACKENDS.agy.label },
              { value: "codex", label: BACKENDS.codex.label },
              ...names.map((n) => ({ value: n, label: `${n}（其他廠商）` })),
              ...(provider && !onCLI && !agy && !codex && !names.includes(provider) ? [{ value: roster.provider ?? "", label: `${provider}（找不到）` }] : []),
            ]}
            onChange={switchTo}
            hint="每個角色都用它回答。agy、Codex 用你電腦上的登入；其他廠商在「專案設定」的「其他廠商的模型」加。換一家，下面的模型和想多深會清掉，因為名字是各家自己的。"
          />
          {onCLI ? (
            <ModelSelect label="模型" value={roster.model} inherit={`預設（${modelLabel(defaults.roster.model)}）`} onChange={(model) => onChange({ ...roster, model })} />
          ) : agy || codex ? (
            <CliModelSelect
              cli={agy ? "agy" : "codex"}
              label="模型"
              value={roster.model}
              inherit={`預設（${own}）`}
              onChange={(model) => onChange({ ...roster, model })}
              hint={agy ? "清單是這台電腦的 agy 列出的（agy models）。" : "清單是這台電腦的 Codex 列出的（codex debug models）。"}
            />
          ) : (
            <TextField
              label="模型"
              mono
              value={roster.model}
              placeholder={providerModel ? `預設（${providerModel}）` : "這家沒有設預設模型，要填"}
              onChange={(model) => onChange({ ...roster, model })}
              hint="這家自己的模型名稱。"
            />
          )}
          {onCLI ? (
            <EffortSelect
              label="想多深"
              value={roster.effort}
              inherit="預設（Claude CLI 自己決定）"
              efforts={defaults.roster.efforts}
              onChange={(effort) => onChange({ ...roster, effort })}
              hint="越高越仔細，也越慢、越花錢。"
            />
          ) : agy ? (
            <EffortSelect
              label="想多深"
              value={roster.effort}
              inherit="預設（agy 自己決定）"
              efforts={agyEfforts}
              onChange={(effort) => onChange({ ...roster, effort })}
              hint="越高越仔細，也越慢；有的模型只收其中幾個。"
            />
          ) : codex ? (
            <EffortSelect
              label="想多深"
              value={roster.effort}
              inherit="預設（Codex 自己決定）"
              efforts={rosterCodexEfforts}
              error={takes(rosterCodexEfforts, roster.effort, roster.model)}
              onChange={(effort) => onChange({ ...roster, effort })}
              hint="選項是這個模型收的。越高越仔細，也越慢。"
            />
          ) : (
            <TextField
              label="想多深"
              mono
              value={roster.effort}
              placeholder="預設（不指定）"
              onChange={(effort) => onChange({ ...roster, effort })}
              hint="這家的 reasoning_effort，例如 OpenAI 的 minimal、low、medium、high；不支援的廠商空著。"
            />
          )}
        </div>
      </Panel>

      <Panel data-tour="settings-roles">
        <PanelHead title={`角色（${roster.roles.length}）`} sub="照這個順序發言。一個角色負責裁定談不攏的事，一個負責排工單。" />
        {problems.whole.length > 0 && (
          <ul role="alert" className="mx-5 mb-3 grid gap-1 rounded-lg border-l-4 border-destructive bg-destructive/5 px-4 py-2.5 text-[13.5px] font-bold text-destructive">
            {problems.whole.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <ol className="grid grid-cols-[minmax(0,1fr)] gap-3 px-5 pb-4">
          {roster.roles.map((role, i) => {
            const seat = { id: role.id, title: role.title || role.id || "新角色", color: LINE[i % LINE.length] };
            const name = role.title || role.id || `第 ${i + 1} 個角色`;
            const wrong = problems.roles[i] ?? {};
            // What a field is for is said once, on the first role.
            const explain = i === 0;
            return (
              <li key={role.key} data-role={role.key} className="min-w-0 rounded-lg border border-border bg-background p-4">
                <div className="flex items-center gap-3">
                  <RoleBadge seat={seat} size={34} />
                  <Input
                    aria-label={`${name}的名稱`}
                    value={role.title}
                    placeholder="角色名稱，例如 遊戲設計"
                    onChange={(e) => setRole(i, (r) => ({ ...r, title: e.target.value }))}
                    className="h-9 min-w-0 flex-1 text-[15.5px] font-extrabold"
                  />
                  <span className="flex shrink-0 items-center">
                    <Button type="button" variant="ghost" size="icon" data-move="up" aria-label={`${name}早一點發言`} disabled={i === 0} onClick={() => move(i, i - 1, "up")}>
                      <ArrowUp aria-hidden />
                    </Button>
                    <Button type="button" variant="ghost" size="icon" data-move="down" aria-label={`${name}晚一點發言`} disabled={i === roster.roles.length - 1} onClick={() => move(i, i + 1, "down")}>
                      <ArrowDown aria-hidden />
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={`刪掉${name}`}
                      onClick={() => {
                        const near = roster.roles[i + 1] ?? roster.roles[i - 1];
                        refocus.current = near ? `[data-role="${near.key}"] input` : '[data-add-role]';
                        onChange({ ...roster, roles: roster.roles.filter((_, j) => j !== i) });
                      }}
                    >
                      <Trash2 aria-hidden />
                    </Button>
                  </span>
                </div>

                <div className="mt-4 grid gap-4 sm:grid-cols-2">
                  <TextField
                    label="代號"
                    mono
                    value={role.id}
                    error={wrong.id}
                    onChange={(id) => setRole(i, (r) => ({ ...r, id }))}
                    hint={explain ? "寫在檔案裡、也是其他角色提到它時用的名字。小寫英文和連字號。" : undefined}
                  />
                  <fieldset className="grid content-start gap-1.5">
                    <legend className="mb-1 text-[13px] font-bold text-muted-foreground">這個角色負責</legend>
                    <label className="flex cursor-pointer items-center gap-2 text-[14px]">
                      <input type="radio" name="decides" checked={role.decides} onChange={() => only("decides", i)} className="size-4 accent-[var(--foreground)]" />
                      裁定談不攏的事
                    </label>
                    <label className="flex cursor-pointer items-center gap-2 text-[14px]">
                      <input type="radio" name="plans" checked={role.plans} onChange={() => only("plans", i)} className="size-4 accent-[var(--foreground)]" />
                      排工單
                    </label>
                  </fieldset>
                  {onCLI ? (
                    <ModelSelect label="模型" value={role.model} inherit={`跟整場一樣（${rosterModel}）`} onChange={(model) => setRole(i, (r) => ({ ...r, model }))} />
                  ) : agy || codex ? (
                    <CliModelSelect cli={agy ? "agy" : "codex"} label="模型" value={role.model} inherit={`跟整場一樣（${rosterModel}）`} onChange={(model) => setRole(i, (r) => ({ ...r, model }))} />
                  ) : (
                    <TextField label="模型" mono value={role.model} placeholder={`跟整場一樣（${rosterModel}）`} onChange={(model) => setRole(i, (r) => ({ ...r, model }))} />
                  )}
                  {onCLI || agy || codex ? (
                    <EffortSelect
                      label="想多深"
                      value={role.effort}
                      inherit={`跟整場一樣（${rosterEffort}）`}
                      efforts={agy ? agyEfforts : codex ? codexEffortsOf(role.model || roster.model) : defaults.roster.efforts}
                      error={takes(codexEffortsOf(role.model || roster.model), role.effort, role.model || roster.model)}
                      onChange={(effort) => setRole(i, (r) => ({ ...r, effort }))}
                    />
                  ) : (
                    <TextField label="想多深" mono value={role.effort} placeholder={`跟整場一樣（${rosterEffort}）`} onChange={(effort) => setRole(i, (r) => ({ ...r, effort }))} />
                  )}
                  <Field label="立場" error={wrong.stance} className="sm:col-span-2" hint={explain ? "它替什麼爭取、反對什麼、在意什麼。議會照這段話扮演它。" : undefined}>
                    {(id, describedBy) => (
                      <Textarea
                        id={id}
                        rows={4}
                        value={role.stance}
                        aria-invalid={wrong.stance ? true : undefined}
                        aria-describedby={describedBy}
                        onChange={(e) => setRole(i, (r) => ({ ...r, stance: e.target.value }))}
                        className="text-[14px] leading-relaxed"
                      />
                    )}
                  </Field>
                  <div className="sm:col-span-2">
                    <OwnsEditor role={role} label={name} explain={explain} onChange={(owns) => setRole(i, (r) => ({ ...r, owns, dropped: undefined }))} />
                    {role.dropped && role.dropped.length > 0 && (
                      <p data-dropped className="mt-1.5 text-[13px] text-ink2">
                        這幾項已經有別的角色負責，沒有帶進來：<span className="font-mono">{role.dropped.join("、")}</span>
                      </p>
                    )}
                  </div>
                </div>
              </li>
            );
          })}
        </ol>
        <div className="border-t border-border px-5 py-3">
          <Button
            type="button"
            variant="outline"
            data-add-role
            onClick={() => (templates.length > 0 ? setPicking(true) : blankRole())}
          >
            <Plus aria-hidden /> 加一個角色
          </Button>
        </div>
        <AddRole open={picking} onOpenChange={setPicking} roster={roster} templates={templates} onPick={(template) => addRole(roleFromTemplate(roster, template))} onBlank={blankRole} />
      </Panel>

      <Panel>
        <PanelHead title="一場會議的上限" sub="不填就用預設。這些數字決定一場會最多花多少。" />
        <div className={cn("grid gap-4 px-5 pb-5 sm:grid-cols-2 lg:grid-cols-3")}>
          {LIMITS.map((limit) => (
            <NumberField
              key={limit.key}
              label={limit.label}
              hint={limit.hint}
              unit={limit.unit}
              value={roster.limits[limit.key]}
              fallback={defaults.roster.limits[limit.key] ?? 0}
              onChange={(value) => onChange({ ...roster, limits: { ...roster.limits, [limit.key]: value } })}
            />
          ))}
        </div>
      </Panel>
    </div>
  );
}
