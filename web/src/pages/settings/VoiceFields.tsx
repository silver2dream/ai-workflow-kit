import type { Defaults, ProviderSettings } from "@/lib/settings";
import { codexEfforts, useModels } from "@/lib/models";
import { CliModelSelect, EffortSelect, ModelSelect, SelectField, TextField } from "./fields";
import { BACKENDS, cliName, modelLabel, onCLI, providerNamed, roleProvider } from "./model";

/** answerer names a provider in a list of them: an agent CLI, or a provider of the configuration. */
export function answerer(name: string): string {
  const n = cliName(name);
  if (n === "claude") return "Claude CLI";
  if (n === "agy" || n === "codex") return BACKENDS[n].label;
  return `${n}（其他廠商）`;
}

/**
 * VoiceFields set who answers for the meeting or for one role, on what model and how hard
 * (docs/developer/specs/council-role-providers). The model and effort are the words of the one that answers: the
 * Claude CLI's lists, agy's or Codex's as this computer lists them, or a provider's typed as they are. A role on the
 * meeting's provider leaves out what the meeting says; one on another leaves out that one's own default.
 */
export function VoiceFields({
  of,
  provider,
  model,
  effort,
  meeting,
  names,
  providers,
  defaults,
  errors = {},
  explain,
  onProvider,
  onModel,
  onEffort,
}: {
  of: "meeting" | "role";
  provider: string;
  model: string;
  effort: string;
  /** The meeting's voice: who answers for it, its model, and what its model and effort read as when left out. */
  meeting: { provider: string; model: string; modelWords: string; effortWords: string };
  /** The names of the configuration's providers. */
  names: string[];
  providers?: ProviderSettings[];
  defaults: Defaults;
  errors?: { provider?: string; model?: string };
  /** Whether to say what the fields are for: on the meeting's, and on the first role's. */
  explain?: boolean;
  onProvider: (next: string) => void;
  onModel: (model: string) => void;
  onEffort: (effort: string) => void;
}) {
  const { models: catalogs } = useModels();
  const raw = provider.trim();
  const p = of === "meeting" ? cliName(raw) : roleProvider({ provider: meeting.provider }, { provider: raw });
  const follows = of === "role" && p === cliName(meeting.provider);
  const providerModel = (providers ? providerNamed(providers, p) : undefined)?.model.trim() ?? "";
  // What is left out is the meeting's, for a role on its provider; that provider's own default, for the rest.
  const ownModel = p === "claude" ? modelLabel(defaults.roster.model) : p === "agy" ? "agy 自己決定" : p === "codex" ? "Codex 自己決定" : providerModel;
  const modelInherit = follows ? `跟整場一樣（${meeting.modelWords}）` : ownModel ? `預設（${ownModel}）` : "這家沒有設預設模型，要填";
  const ownEffort = p === "claude" ? "Claude CLI 自己決定" : p === "agy" ? "agy 自己決定" : p === "codex" ? "Codex 自己決定" : "不指定";
  const effortInherit = follows ? `跟整場一樣（${meeting.effortWords}）` : `預設（${ownEffort}）`;
  // Codex's efforts are each model's own, by this computer's codex.
  const askedOn = model.trim() || (follows ? meeting.model.trim() : "");
  const codexTakes = codexEfforts(catalogs?.codex, askedOn, defaults.config.agents.codex_efforts);
  const codexRefuses = p === "codex" && effort && !codexTakes.includes(effort) ? `${askedOn || "Codex 預設的模型"}不收「${effort}」，改選一個。` : undefined;
  const meetingSay = of === "meeting";

  const options = [
    meetingSay ? { value: "", label: "預設（Claude CLI）" } : { value: "", label: `跟整場一樣（${answerer(meeting.provider)}）` },
    // The Claude CLI is the meeting's default; a role may name it while the meeting is on another.
    ...(meetingSay ? (raw === "claude" ? [{ value: "claude", label: "Claude CLI" }] : []) : [{ value: "claude", label: "Claude CLI" }]),
    { value: "agy", label: BACKENDS.agy.label },
    { value: "codex", label: BACKENDS.codex.label },
    ...names.map((n) => ({ value: n, label: `${n}（其他廠商）` })),
    ...(raw && !onCLI(raw) && !names.includes(raw) ? [{ value: raw, label: `${raw}（找不到）` }] : []),
  ];

  return (
    <>
      <SelectField
        label="誰來回答"
        value={raw}
        options={options}
        error={errors.provider}
        onChange={onProvider}
        hint={
          meetingSay
            ? "主持人，以及沒有另外選的角色，都用它回答。agy、Codex 用你電腦上的登入；其他廠商在「專案設定」的「其他廠商的模型」加。換一家，這裡和跟著整場的角色的模型、想多深會清掉，因為名字是各家自己的。"
            : explain
              ? "可以和整場不同家，例如資安用 Codex、商業分析用 agy。換一家，這個角色的模型和想多深會清掉。"
              : undefined
        }
      />
      {p === "claude" ? (
        <ModelSelect label="模型" value={model} inherit={modelInherit} onChange={onModel} />
      ) : p === "agy" || p === "codex" ? (
        <CliModelSelect
          cli={p}
          label="模型"
          value={model}
          inherit={modelInherit}
          onChange={onModel}
          hint={explain ? (p === "agy" ? "清單是這台電腦的 agy 列出的（agy models）。" : "清單是這台電腦的 Codex 列出的（codex debug models）。") : undefined}
        />
      ) : (
        <TextField label="模型" mono value={model} placeholder={modelInherit} error={errors.model} onChange={onModel} hint={explain ? "這家自己的模型名稱。" : undefined} />
      )}
      {p === "claude" || p === "agy" ? (
        <EffortSelect
          label="想多深"
          value={effort}
          inherit={effortInherit}
          efforts={p === "agy" ? (defaults.config.agents.agy_efforts ?? defaults.roster.efforts) : defaults.roster.efforts}
          onChange={onEffort}
          hint={explain ? (p === "agy" ? "越高越仔細，也越慢；有的模型只收其中幾個。" : "越高越仔細，也越慢、越花錢。") : undefined}
        />
      ) : p === "codex" ? (
        <EffortSelect label="想多深" value={effort} inherit={effortInherit} efforts={codexTakes} error={codexRefuses} onChange={onEffort} hint={explain ? "選項是這個模型收的。越高越仔細，也越慢。" : undefined} />
      ) : (
        <TextField
          label="想多深"
          mono
          value={effort}
          placeholder={effortInherit}
          onChange={onEffort}
          hint={explain ? "這家的 reasoning_effort，例如 OpenAI 的 minimal、low、medium、high；不支援的廠商空著。" : undefined}
        />
      )}
    </>
  );
}
