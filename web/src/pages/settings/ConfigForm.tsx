import { useEffect, useRef, type ReactNode } from "react";
import { GitBranch, Plus, Trash2, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Panel, PanelHead, Tag } from "@/components/bits";
import type { AgentRole, AgentRoleName, AnomalySettings, BudgetSettings, Config, Defaults, GuardrailSettings, HelperRoleName, ProviderSettings, WrittenTests } from "@/lib/settings";
import { codexEfforts, useModels, type ModelsView } from "@/lib/models";
import { CliModelSelect, DecimalField, EffortSelect, LinesField, ModelSelect, MoneyField, NumberField, SelectField, TextAreaField, TextField } from "./fields";
import {
  ACTIONS,
  agentDefaults,
  agentProfile,
  APIS,
  BACKENDS,
  CLASSIFIERS,
  distillerOf,
  effortLabel,
  effortsOf,
  FOLLOWING_ROLES,
  guardrailsOf,
  helperOf,
  modelLabel,
  newProvider,
  NO_ROLE,
  onAgy,
  onClaudeCLI,
  onCodex,
  POLICIES,
  providerNamed,
  providersOf,
  READERS,
  renameProvider,
  rolesOn,
  sameAsImplementer,
  STRATEGIES,
  withLimit,
  written,
} from "./model";

/** EXAMPLES are the commands a repo of a language is usually built and tested with, shown as examples in its empty fields. */
const EXAMPLES: Record<string, { setup: string; build: string; test: string }> = {
  go: { setup: "go mod download", build: "go build ./...", test: "go test ./..." },
  godot: { setup: "dotnet restore", build: "dotnet build", test: "dotnet test" },
  dotnet: { setup: "dotnet restore", build: "dotnet build", test: "dotnet test" },
  csharp: { setup: "dotnet restore", build: "dotnet build", test: "dotnet test" },
  node: { setup: "npm ci", build: "npm run build", test: "npm test" },
  typescript: { setup: "npm ci", build: "npm run build", test: "npm test" },
  python: { setup: "pip install -r requirements.txt", build: "python -m compileall .", test: "pytest" },
  rust: { setup: "", build: "cargo build", test: "cargo test" },
};
const GENERIC = { setup: "make deps", build: "make build", test: "make test" };
const exampleOf = (language: string, key: "setup" | "build" | "test") => `例如 ${EXAMPLES[language.toLowerCase()]?.[key] || GENERIC[key]}`;

const AGENT_WORDS: Record<AgentRoleName, { title: string; sub: string }> = {
  implementer: { title: "執行者", sub: "照工單寫程式、跑檢查；寫好之後 engine 檢查改動、開 PR。" },
  reviewer: { title: "審查者", sub: "讀 PR 的改動和測試結果，打分數、寫意見。它只能讀，不能改檔或跑指令。" },
  resolver: { title: "解衝突者", sub: "PR 和整合分支衝突時，只改衝突的檔案；engine 檢查過才推上去。" },
  tester: { title: "測試者", sub: "寫這批測試的 AI。它能讀、能寫、能跑指令，但只能新增測試檔；改了別的檔，它的測試就一個都不算。" },
  judge: { title: "判讀者", sub: "判讀要給 AI 讀的內容、審核產品的內容、找寫到 GitHub 的個資。每次只讀一小段，小模型就夠。" },
  triage: {
    title: "分診",
    sub: "工單的某一步出了沒有固定處置的錯（例如連不上 GitHub、PR 讀不到）時，讀錯誤訊息，決定那張工單再做一次、交回執行者，還是交給你。它沒有工具，小模型就夠。",
  },
  interpreter: {
    title: "白話指令",
    sub: "執行頁的「用說的」：把你打的一句話翻成指令的草稿，你確認之後才送出。它只看得到工單的編號、標題和狀態，沒有工具，小模型就夠。",
  },
};

/** What a helper's run that takes too long comes to, in the page's words. */
const HELPER_TIMEOUT: Record<HelperRoleName, string> = {
  judge: "超過就算這一段沒判讀成。",
  triage: "超過就算分診沒答成，那張工單交給你。",
  interpreter: "超過就算這一句沒翻成，再說一次就好。",
};

interface AgentProps {
  role: AgentRoleName;
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}

/**
 * effortsFor are the efforts a backend takes on a model: Codex's are each model's own, by this computer's codex
 * catalog; the others' are the backend's. wrong says what is wrong with an effort the model does not take.
 */
function effortsFor(backend: string, model: string, defaults: Defaults["config"], catalogs: ModelsView | undefined): { efforts: string[]; wrong: (effort: string) => string | undefined } {
  if (backend !== "codex") return { efforts: effortsOf(backend, defaults), wrong: () => undefined };
  const efforts = codexEfforts(catalogs?.codex, model, defaults.agents.codex_efforts);
  return { efforts, wrong: (effort) => (effort && !efforts.includes(effort) ? `${model.trim() || "Codex 預設的模型"}不收「${effort}」，改選一個。` : undefined) };
}

/** catalogCLI says whether a backend's models are picked from its own list on this computer. */
const catalogCLI = (backend: string): "codex" | "agy" | undefined => (backend === "codex" || backend === "agy" ? backend : undefined);

/** AgentTuning edit a role's model, effort and limits, on the tool it runs on: empty is the default, which each box says. */
function AgentTuning({ role, config, onChange, defaults, problems }: AgentProps) {
  const set = config.agents[role];
  const update = (change: Partial<AgentRole>) => onChange({ ...config, agents: { ...config.agents, [role]: { ...set, ...change } } });
  const fallback = agentDefaults(role, config.agents.implementer, defaults);
  // What an empty model and effort get, on the backend picked.
  const base = agentProfile(role, { ...set, model: "", effort: "" }, config.agents.implementer, defaults);
  const backend = base.backend;
  const tool = BACKENDS[backend]?.name ?? backend;
  const max = defaults.agents.max_minutes[role];
  const { models: catalogs } = useModels();
  const listed = catalogCLI(backend);
  const efforts = effortsFor(backend, set.model || base.model, defaults, catalogs);
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {backend === "claude-code" ? (
        <ModelSelect label="模型" value={set.model} inherit={`預設（${base.model ? modelLabel(base.model) : "Claude CLI 自己決定"}）`} onChange={(model) => update({ model })} />
      ) : listed ? (
        <CliModelSelect
          cli={listed}
          label="模型"
          value={set.model}
          inherit={`預設（${base.model || `${tool} 自己決定`}）`}
          onChange={(model) => update({ model })}
          hint={listed === "agy" ? "清單是這台電腦的 agy 列出的（agy models）。" : "清單是這台電腦的 Codex 列出的（codex debug models）。"}
        />
      ) : (
        <TextField label="模型" mono value={set.model} placeholder={`預設（${base.model || `${tool} 自己決定`}）`} onChange={(model) => update({ model })} hint={`${tool} 的模型名稱。`} />
      )}
      <EffortSelect
        label="想多深"
        value={set.effort}
        inherit={`預設（${base.effort ? effortLabel(base.effort) : `${tool} 自己決定`}）`}
        efforts={efforts.efforts}
        error={efforts.wrong(set.effort)}
        onChange={(effort) => update({ effort })}
        hint={backend === "codex" ? "選項是這個模型收的。越高越仔細，也越慢、越花錢。" : role === "implementer" ? "越高越仔細，也越慢、越花錢。" : undefined}
      />
      <NumberField
        label="一次最多跑多久"
        hint={role === "implementer" ? `最多 ${max} 分鐘；超過就停下，算這一次沒寫成，交給下一次。` : `最多 ${max} 分鐘；超過就停下，算這一步沒做成。`}
        unit="分鐘"
        min={1}
        max={max}
        value={set.minutes}
        fallback={fallback.minutes}
        error={problems[`${role}.minutes`]}
        onChange={(minutes) => update({ minutes })}
      />
      <MoneyField
        label="一次最多花多少"
        hint={backend === "claude-code" ? "空著就是不限。Claude Code 會在這裡自己停下。" : `空著就是不限。${tool} 不回報金額，這個上限對它沒有作用；它只受時間限制。`}
        value={set.usd}
        error={problems[`${role}.usd`]}
        onChange={(usd) => update({ usd })}
      />
    </div>
  );
}

/** AgentFields edit one of the roles that follow the implementer: empty is the default, which the box says. */
function AgentFields({ role, config, onChange, defaults, problems }: AgentProps) {
  const set = config.agents[role];
  const update = (change: Partial<AgentRole>) => onChange({ ...config, agents: { ...config.agents, [role]: { ...set, ...change } } });
  const fallback = agentDefaults(role, config.agents.implementer, defaults);
  const runs = agentProfile(role, set, config.agents.implementer, defaults);
  const tool = BACKENDS[runs.backend]?.name ?? runs.backend;
  const sameModel = sameAsImplementer(role, config, defaults);
  const words = AGENT_WORDS[role];
  return (
    <div className="grid min-w-0 content-start gap-3 rounded-lg border border-border bg-background p-4" data-agent={role}>
      <div>
        <div className="text-[15px] font-extrabold">{words.title}</div>
        <p className="text-[13px] text-muted-foreground">{words.sub}</p>
      </div>
      <SelectField
        label="用哪一個工具"
        value={set.backend}
        options={[
          { value: "", label: `預設（${BACKENDS[fallback.backend]?.label ?? fallback.backend}）` },
          ...defaults.backends.map((id) => ({ value: id, label: BACKENDS[id]?.label ?? id })),
        ]}
        // Another tool's model and effort have other names: they start from its own.
        onChange={(value) => update({ backend: value, model: "", effort: "" })}
      />
      <AgentTuning role={role} config={config} onChange={onChange} defaults={defaults} problems={problems} />
      {sameModel && (
        <p className="flex gap-1.5 text-[13px] leading-snug text-caution-ink">
          <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
          {role === "tester"
            ? `測試者和執行者是同一個模型（${tool} 的 ${modelLabel(runs.model)}），這道檢查比較不獨立。換一個模型，比較測得出執行者沒想到的地方。`
            : `審查者和執行者是同一個模型（${tool} 的 ${modelLabel(runs.model)}），審查比較不獨立。換一個模型，審查比較看得出執行者的盲點。`}
        </p>
      )}
    </div>
  );
}

/** EngineFields edit how much the engine does at once: in all, and on each backend, which says the roles that run on it now. */
function EngineFields({
  config,
  onChange,
  defaults,
  problems,
}: {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}) {
  const engine = config.engine ?? { max_parallel: null, max_per_backend: {} };
  const set = (change: Partial<Config["engine"]>) => onChange({ ...config, engine: { ...engine, ...change } });
  // Which role runs on which backend, as the settings above have it now.
  const runsOn = rolesOn(config, defaults);
  return (
    <div className="grid gap-4 px-5 pb-5">
      <NumberField
        label="同時最多做幾件事"
        hint="執行者寫一張工單、審查一個 PR、解一次衝突，各算一件。1 就是一次一張。"
        unit="件"
        min={1}
        value={engine.max_parallel}
        fallback={defaults.max_parallel}
        error={problems["engine.max_parallel"]}
        onChange={(max_parallel) => set({ max_parallel })}
      />
      <div className="grid gap-4 sm:grid-cols-2">
        {defaults.backends.map((backend) => {
          const roles = runsOn.filter(([, b]) => b === backend).map(([role]) => role);
          const label = BACKENDS[backend]?.label ?? backend;
          return (
            <NumberField
              key={backend}
              label={`${label} 同時最多幾件`}
              hint={roles.length > 0 ? `現在用它的：${roles.join("、")}。空著就是不限，只受上面的數字限制。` : "現在沒有角色用它。空著就是不限。"}
              unit="件"
              min={1}
              empty="不限"
              value={engine.max_per_backend[backend] ?? null}
              error={problems[`engine.${backend}`]}
              onChange={(limit) => set({ max_per_backend: withLimit(engine.max_per_backend, backend, limit) })}
            />
          );
        })}
      </div>
      <p className="text-[13px] leading-snug text-muted-foreground">
        改到同樣檔案的工單不會同時做，審查與解衝突一次只做一件。每多一件，就多一個工作區和一個 AI 程序同時在跑，電腦的記憶體與 AI 的用量也跟著加，先從 2 試起。
      </p>
    </div>
  );
}

/** BudgetFields edit what the agents may spend (engine.budget) and the anomaly rules (engine.anomalies): what makes the engine stop a ticket, or the run, for the person. */
function BudgetFields({
  config,
  onChange,
  defaults,
  problems,
}: {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}) {
  const engine = config.engine ?? { max_parallel: null, max_per_backend: {} };
  const budget = engine.budget ?? { lane_usd: null, lane_minutes: null, run_usd: null, run_minutes: null };
  const anomalies = engine.anomalies ?? { rounds: null, spike: null, repeated: null };
  const setBudget = (change: Partial<BudgetSettings>) => onChange({ ...config, engine: { ...engine, budget: { ...budget, ...change } } });
  const setAnomalies = (change: Partial<AnomalySettings>) => onChange({ ...config, engine: { ...engine, anomalies: { ...anomalies, ...change } } });
  const d = defaults.anomalies;
  return (
    <div className="grid gap-5 px-5 pb-5">
      <div className="grid gap-3" data-settings-part="budget">
        <div>
          <div className="text-[15px] font-extrabold">預算</div>
          <p className="text-[13px] leading-snug text-muted-foreground">
            金額只算工具回報了的：Claude Code 會回報，Codex 不會，用 Codex 就設分鐘。空著就是不限。
          </p>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <MoneyField
            label="每張工單最多花多少"
            hint="一張工單所有 AI 執行加起來，重開也接著算。到了，那一步做完就暫停那張工單。"
            value={budget.lane_usd}
            error={problems["budget.lane_usd"]}
            onChange={(lane_usd) => setBudget({ lane_usd })}
          />
          <NumberField
            label="每張工單的 AI 最多跑多久"
            hint="一張工單所有 AI 執行的時間加起來。"
            unit="分鐘"
            empty="不限"
            value={budget.lane_minutes}
            error={problems["budget.lane_minutes"]}
            onChange={(lane_minutes) => setBudget({ lane_minutes })}
          />
          <MoneyField
            label="每一輪最多花多少"
            hint="一次「開始工作」到停下。到了就不再開始新的 AI，審查通過的照樣合併。"
            value={budget.run_usd}
            error={problems["budget.run_usd"]}
            onChange={(run_usd) => setBudget({ run_usd })}
          />
          <NumberField
            label="每一輪的 AI 最多跑多久"
            unit="分鐘"
            empty="不限"
            value={budget.run_minutes}
            error={problems["budget.run_minutes"]}
            onChange={(run_minutes) => setBudget({ run_minutes })}
          />
        </div>
      </div>
      <div className="grid gap-3" data-settings-part="anomalies">
        <div>
          <div className="text-[15px] font-extrabold">看起來不對勁就先暫停</div>
          <p className="text-[13px] leading-snug text-muted-foreground">
            到了，那張工單那一步做完就暫停，issue 上會留言說發現了什麼。看過之後按「接著做」，那一條從頭算。空著用預設，0 是不檢查。
          </p>
        </div>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <NumberField
            label="最多送回執行者幾次"
            hint="審查要求修改、合併前的檢查沒過，都算送回一次。一直送回，多半是工單做不到或互相矛盾。"
            unit="次"
            min={0}
            value={anomalies.rounds}
            fallback={d.rounds}
            error={problems["anomalies.rounds"]}
            onChange={(rounds) => setAnomalies({ rounds })}
          />
          <DecimalField
            label="一次 AI 執行最多用平常的幾倍"
            hint="用的 token 和同一個角色、同一個工具最近 20 次的中位數比，至少要有 5 次才比。"
            unit="倍"
            empty={`預設 ${d.spike}`}
            step={0.5}
            value={anomalies.spike}
            error={problems["anomalies.spike"]}
            onChange={(spike) => setAnomalies({ spike })}
          />
          <NumberField
            label="同一條防護規則最多在幾個步驟觸發"
            hint="只算 AI 自己做的事：被擋下的工具呼叫、AI 回報內容想操控它。"
            unit="個步驟"
            min={0}
            value={anomalies.repeated}
            fallback={d.repeated}
            error={problems["anomalies.repeated"]}
            onChange={(repeated) => setAnomalies({ repeated })}
          />
        </div>
      </div>
    </div>
  );
}

/** BUILT_IN_RISKS are the built-in high-risk rules (guard.HighRisk), in words. */
const BUILT_IN_RISKS = [
  "工單寫了 risk: high，或要合併到發版分支（release: true）",
  "改到資料庫的 migration",
  "改到 CI、建置或容器的設定",
  "改到相依套件的清單或 lock 檔（go.mod、package.json、requirements.txt…）",
  "路徑裡有認證、授權或加密的字（auth、login、password、secret、crypto、jwt、permission…）",
  "一次刪掉太多檔案（下面設定幾個）",
];

/**
 * WrittenTestsFields edit the tests another agent writes of a change before its review: whether they are written, how
 * many, what one that failed does, how often the reviewer may send them back, and who the tester is. The settings can
 * be read and changed while the tests are off, which a line says: a value out of range is seen, and can be put right.
 */
function WrittenTestsFields({
  config,
  onChange,
  defaults,
  problems,
}: {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}) {
  const tests = config.review.jittest;
  const set = (change: Partial<WrittenTests>) => onChange({ ...config, review: { ...config.review, jittest: { ...tests, ...change } } });
  const d = defaults.jittest;
  const policy = tests.failure_policy || d.failure_policy;
  return (
    <div className="grid gap-4 px-5 pb-5">
      <label className="flex cursor-pointer gap-3 rounded-lg border border-border p-3 has-[:checked]:border-foreground/70 has-[:focus-visible]:ring-3 has-[:focus-visible]:ring-ring/50">
        <input
          type="checkbox"
          checked={tests.enabled}
          onChange={(e) => set({ enabled: e.target.checked })}
          className="mt-1 size-4 shrink-0 cursor-pointer accent-[var(--foreground)]"
        />
        <span className="min-w-0">
          <span className="block text-[15px] font-bold">打開另寫測試</span>
          <span className="block text-[13px] text-muted-foreground">每張工單的每個版本會多跑一次測試者，把那次的改動測到位；多花它的時間與費用，算在那張工單的預算裡。</span>
        </span>
      </label>
      {!written(config) && (
        <p className="text-[13px] text-muted-foreground" data-written="off">
          現在關著：下面的設定先留著，打開之後才用得到。
        </p>
      )}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
        <NumberField
          label="最多寫幾個測試檔"
          hint="空著就是不限：測試者把這次的改動測到位，需要幾個檔就寫幾個，受的限制是下面它的時間與金額。填了數字，就最多寫這麼多檔。"
          unit="個"
          min={1}
          empty="不限"
          value={tests.max_tests}
          error={problems["jittest.max_tests"]}
          onChange={(max_tests) => set({ max_tests })}
        />
        <SelectField
          label="另寫的測試失敗時"
          hint={POLICIES[policy]?.sub}
          value={policy}
          options={d.policies.map((p) => ({ value: p, label: POLICIES[p]?.label ?? p }))}
          // The default is not written down: picking it takes the key out of the file.
          onChange={(failure_policy) => set({ failure_policy: failure_policy === d.failure_policy ? "" : failure_policy })}
        />
        <NumberField
          label="審查者最多把測試打回幾次"
          hint={`審查者認為測試本身寫錯時，可以請測試者重寫，每個版本最多這麼多次（上限 ${d.max_redo_limit}）。0 是不打回。`}
          unit="次"
          min={0}
          max={d.max_redo_limit}
          value={tests.max_redo}
          fallback={d.max_redo}
          error={problems["jittest.max_redo"]}
          onChange={(max_redo) => set({ max_redo })}
        />
      </div>
      <AgentFields role="tester" config={config} onChange={onChange} defaults={defaults} problems={problems} />
    </div>
  );
}

/** Part is one part of the guardrails: what it is and what changing it does, with its key beside it for the file's reader. */
function Part({ name, title, keyName, sub, children }: { name: string; title: string; keyName: string; sub: string; children: ReactNode }) {
  return (
    <div className="grid gap-3 border-t border-border pt-4 first:border-t-0 first:pt-0" data-settings-part={name}>
      <div>
        <div className="flex flex-wrap items-baseline gap-x-2">
          <span className="text-[15px] font-extrabold">{title}</span>
          <code className="font-mono text-[12px] text-muted-foreground">{keyName}</code>
        </div>
        <p className="text-[13px] leading-snug text-muted-foreground">{sub}</p>
      </div>
      {children}
    </div>
  );
}

/**
 * GuardrailFields edit the guardrails (design.md §9.8, 4.5): what judges what an agent is to read, the product's
 * content, the personal data of what a run writes to GitHub, what a container may reach, and what the project adds to
 * the high-risk rules. Empty is each one's default, which its box says.
 */
function GuardrailFields({
  config,
  onChange,
  defaults,
  problems,
}: {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}) {
  const d = defaults.guardrails;
  const g = guardrailsOf(config);
  const setGuardrails = <K extends keyof GuardrailSettings>(key: K, change: Partial<GuardrailSettings[K]>) =>
    onChange({ ...config, guardrails: { ...g, [key]: { ...g[key], ...change } } });
  const risk = config.high_risk ?? { paths: [], delete_threshold: null };
  const setRisk = (change: Partial<Config["high_risk"]>) => onChange({ ...config, high_risk: { ...risk, ...change } });
  const classifier = g.injection.classifier.trim();
  const judging = (classifier || d.classifier) !== "off";
  // A choice the file names that is no longer one is shown, so the person sees it and picks another.
  const choices = (words: Record<string, { label: string }>, values: string[], fallback: string, set: string) => [
    { value: "", label: `預設（${words[fallback]?.label ?? fallback}）` },
    ...values.map((v) => ({ value: v, label: words[v]?.label ?? v })),
    ...(set && !values.includes(set) ? [{ value: set, label: d.removed[set] !== undefined ? `${set}（已經拿掉了）` : set }] : []),
  ];
  return (
    <div className="grid gap-5 px-5 pb-5">
      <Part
        name="injection"
        title="判讀要給 AI 讀的內容"
        keyName="guardrails.injection"
        sub="工單、審查意見、測試印出的內容這類別人寫的字，交給 AI 之前先檢查有沒有想對它下指令。注入規則一定會跑；這裡設規則之後要不要再讓模型判讀一次。"
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <SelectField
            label="判讀的方式"
            hint={CLASSIFIERS[classifier || d.classifier]?.sub}
            value={classifier}
            error={problems["injection.classifier"]}
            options={choices(CLASSIFIERS, d.classifiers, d.classifier, classifier)}
            onChange={(value) => setGuardrails("injection", { classifier: value })}
          />
          <DecimalField
            label="分數到多少就擋下"
            hint={
              judging
                ? `0 到 1 的分數，到這裡就擋下，到一半記一筆。調低會擋到更多正常內容：量過 0.7 就會誤擋。`
                : "判讀關掉時用不到，留著之後打開再用。"
            }
            empty={`預設 ${d.threshold}`}
            step={0.05}
            value={g.injection.threshold}
            error={problems["injection.threshold"]}
            onChange={(threshold) => setGuardrails("injection", { threshold })}
          />
        </div>
      </Part>

      <Part
        name="moderation"
        title="內容審核"
        keyName="guardrails.moderation"
        sub="給客人看的內容（遊戲的對白、網站的文案），PR 新增的字句先讓模型讀一次，標出不適合的地方。只審下面的路徑，空著就是不審。"
      >
        <LinesField
          label="要審的檔案"
          hint="一行一個，從專案根目錄寫起，寫法和工單的 paths 一樣，例如 text/** 或 locales/*.json。"
          lines={g.moderation.paths}
          placeholder={"text/**\nlocales/*.json"}
          error={problems["moderation.paths"]}
          onChange={(paths) => setGuardrails("moderation", { paths })}
        />
        <SelectField
          label="標出不適合的地方時"
          hint={ACTIONS[g.moderation.action.trim() || d.action]?.sub}
          value={g.moderation.action.trim()}
          error={problems["moderation.action"]}
          options={choices(ACTIONS, d.actions, d.action, g.moderation.action.trim())}
          onChange={(action) => setGuardrails("moderation", { action })}
        />
        <TextAreaField
          label="你的規定（可以不填）"
          hint="你自己對產品內容的規定，模型會先照它判斷，再看內建的清單。例如「這是給小學生的遊戲，不能有任何暴力或恐怖的描寫」。"
          value={g.moderation.policy}
          max={d.max_policy}
          error={problems["moderation.policy"]}
          onChange={(policy) => setGuardrails("moderation", { policy })}
        />
      </Part>

      <Part
        name="personal-data"
        title="寫到 GitHub 的個資"
        keyName="guardrails.personal_data"
        sub="engine 寫到 GitHub 的留言、PR 說明，送出前把個資遮掉再送。email 和電話不管怎麼選都會照規則遮掉；這裡設要不要再讓模型找姓名、地址這類。"
      >
        <SelectField
          label="找個資的方式"
          hint={READERS[g.personal_data.reader.trim() || d.reader]?.sub}
          value={g.personal_data.reader.trim()}
          error={problems["personal_data.reader"]}
          options={choices(READERS, d.readers, d.reader, g.personal_data.reader.trim())}
          onChange={(reader) => setGuardrails("personal_data", { reader })}
        />
      </Part>

      <Part
        name="egress"
        title="容器能連到哪裡"
        keyName="guardrails.egress"
        sub="AI 在容器裡工作時（預設），只能連到 AI 工具、GitHub 和常用的套件來源。專案要從別的地方下載套件，加在這裡；一行一個主機名稱，不要 https://。"
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <LinesField
            label="專案自己的套件來源"
            hint="例如公司內部的 npm 或 PyPI。執行者和跑檢查的容器可以從這裡讀套件，不帶登入。"
            lines={g.egress.sources}
            placeholder="npm.example.com"
            error={problems["egress.sources"]}
            onChange={(sources) => setGuardrails("egress", { sources })}
          />
          <LinesField
            label="Go 模組可以從哪裡下載"
            hint="常用的地方和 go.sum 已經列的之外，還可以從哪些主機下載 Go 模組。"
            lines={g.egress.module_hosts}
            placeholder="go.example.com"
            error={problems["egress.module_hosts"]}
            onChange={(module_hosts) => setGuardrails("egress", { module_hosts })}
          />
        </div>
      </Part>

      <Part
        name="high-risk"
        title="高風險的改動"
        keyName="guardrails.high_risk"
        sub="這些改動審查通過後不會直接合併，先停下來等你核可。只停那一張，其他工單照做。"
      >
        <div className="rounded-lg border border-border bg-background p-4">
          <div className="text-[14px] font-bold">內建的規則（不能關）</div>
          <ul className="mt-1.5 grid list-disc gap-0.5 pl-5 text-[13.5px] text-ink2">
            {BUILT_IN_RISKS.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </div>
        <LinesField
          label="也算高風險的路徑"
          hint="一行一個，從專案根目錄寫起，寫法和工單的 paths 一樣：* 是一層裡的任何名字，** 是任何層的資料夾。例如 billing/** 或 infra/*.tf。"
          lines={risk.paths}
          placeholder={"billing/**\ninfra/*.tf"}
          error={problems["high_risk.paths"]}
          onChange={(paths) => setRisk({ paths })}
        />
        <NumberField
          label="一次刪掉超過幾個檔案算高風險"
          unit="個"
          min={1}
          value={risk.delete_threshold}
          fallback={defaults.delete_threshold}
          error={problems["high_risk.delete_threshold"]}
          onChange={(delete_threshold) => setRisk({ delete_threshold })}
        />
      </Part>
    </div>
  );
}

/** FormProps are what each part of the form is given. */
interface FormProps {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults["config"];
  problems: Record<string, string>;
}

/** choicesOf are the providers a role may pick, by their names; one a role names that is none of them is shown, so it is seen. */
function providerChoices(providers: ProviderSettings[], named: string, taken: string[]): { value: string; label: string }[] {
  const names = [...new Set(providers.map((p) => p.name.trim()).filter((n) => n && !taken.includes(n)))];
  const out = names.map((n) => ({ value: n, label: `${n}（其他廠商）` }));
  if (named.trim() && !taken.includes(named.trim()) && !names.includes(named.trim())) out.push({ value: named, label: `${named.trim()}（找不到）` });
  return out;
}

/** ProviderModel is a model and an effort of a provider's: names that vendor gives them, typed as they are. */
function ProviderModel({
  provider,
  model,
  effort,
  inherit,
  problems,
  at,
  onChange,
}: {
  provider: ProviderSettings | undefined;
  model: string;
  effort?: string;
  inherit?: string;
  problems: Record<string, string>;
  at: string;
  onChange: (change: { model?: string; effort?: string }) => void;
}) {
  const fallback = inherit ?? (provider?.model.trim() ? `預設（${provider.model.trim()}）` : "這家沒有設預設模型，要填");
  return (
    <>
      <TextField label="模型" mono value={model} placeholder={fallback} error={problems[`${at}.model`]} onChange={(value) => onChange({ model: value })} hint="這家自己的模型名稱，例如 gpt-5-mini。" />
      {effort !== undefined && (
        <TextField
          label="想多深"
          mono
          value={effort}
          placeholder="預設（不指定）"
          onChange={(value) => onChange({ effort: value })}
          hint="這家的 reasoning_effort，例如 OpenAI 的 minimal、low、medium、high；不支援的廠商空著。"
        />
      )}
    </>
  );
}

/**
 * HelperFields edit a role with no tools: the judge (agents.judge), the small model that reads a text, the triage
 * (agents.triage), which says what becomes of a ticket whose step ended with an error, and the interpreter
 * (agents.interpreter), which reads the person's plain words as a draft of commands. Each runs on an agent CLI or a
 * provider; empty is the default: the reviewer's tool. The triage's card also says how often a ticket's errors are
 * triaged (engine.triage.max).
 */
function HelperFields({ role, config, onChange, defaults, problems }: FormProps & { role: HelperRoleName }) {
  const set = config.agents[role] ?? NO_ROLE;
  const update = (change: Partial<AgentRole>) => onChange({ ...config, agents: { ...config.agents, [role]: { ...set, ...change } } });
  const providers = providersOf(config);
  const reviewer = agentProfile("reviewer", config.agents.reviewer, config.agents.implementer, defaults).backend;
  const runs = helperOf(role, config, defaults);
  const base = helperOf(role, { ...config, agents: { ...config.agents, [role]: { ...set, model: "", effort: "" } } }, defaults);
  const backend = runs.backend;
  const provider = providerNamed(providers, backend);
  const cli = defaults.backends.includes(backend);
  const tool = BACKENDS[backend]?.name ?? backend;
  const max = defaults.agents.max_minutes[role] ?? 15;
  const { models: catalogs } = useModels();
  const listed = catalogCLI(backend);
  const efforts = effortsFor(backend, set.model, defaults, catalogs);
  const engine = config.engine ?? { max_parallel: null, max_per_backend: {} };
  const mostTriages = defaults.max_triages ?? 10;
  return (
    <div className="grid min-w-0 content-start gap-3 rounded-lg border border-border bg-background p-4" data-agent={role}>
      <div>
        <div className="text-[15px] font-extrabold">{AGENT_WORDS[role].title}</div>
        <p className="text-[13px] text-muted-foreground">{AGENT_WORDS[role].sub}</p>
      </div>
      {role === "triage" && (
        <NumberField
          label="一張工單最多問它幾次"
          hint={`問到這麼多次之後，那張工單再出錯就直接交給你；你放行之後重新算。0 是不問：步驟一出錯就交給你。最多 ${mostTriages} 次。`}
          unit="次"
          min={0}
          max={mostTriages}
          value={engine.triages ?? null}
          fallback={defaults.triages ?? 3}
          error={problems["engine.triages"]}
          onChange={(triages) => onChange({ ...config, engine: { ...engine, triages } })}
        />
      )}
      <SelectField
        label="用哪一個"
        value={set.backend}
        error={problems[`${role}.backend`]}
        options={[
          { value: "", label: `預設（跟審查者一樣：${BACKENDS[reviewer]?.label ?? reviewer}）` },
          ...defaults.backends.map((id) => ({ value: id, label: BACKENDS[id]?.label ?? id })),
          ...providerChoices(providers, set.backend, defaults.backends),
        ]}
        // Another one's model and effort have other names: they start from its own.
        onChange={(value) => update({ backend: value, model: "", effort: "" })}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        {backend === "claude-code" ? (
          <ModelSelect label="模型" value={set.model} inherit={`預設（${modelLabel(base.model)}）`} onChange={(model) => update({ model })} />
        ) : listed ? (
          <CliModelSelect cli={listed} label="模型" value={set.model} inherit={`預設（${tool} 自己決定）`} onChange={(model) => update({ model })} />
        ) : cli ? (
          <TextField label="模型" mono value={set.model} placeholder={`預設（${tool} 自己決定）`} onChange={(model) => update({ model })} hint={`${tool} 的模型名稱。`} />
        ) : null}
        {cli && (
          <EffortSelect
            label="想多深"
            value={set.effort}
            inherit={`預設（${tool} 自己決定）`}
            efforts={efforts.efforts}
            error={efforts.wrong(set.effort)}
            onChange={(effort) => update({ effort })}
          />
        )}
        {!cli && <ProviderModel provider={provider} model={set.model} effort={set.effort} problems={problems} at={role} onChange={update} />}
        <NumberField
          label="一次最多跑多久"
          hint={`最多 ${max} 分鐘；${HELPER_TIMEOUT[role]}`}
          unit="分鐘"
          min={1}
          max={max}
          value={set.minutes}
          fallback={base.minutes}
          error={problems[`${role}.minutes`]}
          onChange={(minutes) => update({ minutes })}
        />
        <MoneyField
          label="一次最多花多少"
          hint={
            backend === "claude-code"
              ? "空著就是不限。"
              : cli
                ? `空著就是不限。${tool} 不回報金額，這個上限對它沒有作用；它只受時間限制。`
                : "空著就是不限。這家有填價錢才算得出金額；沒填就只受時間限制。"
          }
          value={set.usd}
          error={problems[`${role}.usd`]}
          onChange={(usd) => update({ usd })}
        />
      </div>
    </div>
  );
}

/** DistillerFields edit who distills the lessons (lessons.distiller): the Claude CLI, or a provider, and its model. */
function DistillerFields({ config, onChange, defaults, problems }: FormProps) {
  const distiller = distillerOf(config);
  const set = (change: Partial<typeof distiller>) => onChange({ ...config, distiller: { ...distiller, ...change } });
  const providers = providersOf(config);
  const claude = defaults.providers?.claude ?? "claude";
  const agy = defaults.providers?.agy ?? "agy";
  const codex = defaults.providers?.codex ?? "codex";
  const onCLI = onClaudeCLI(distiller.provider);
  const onAgyCLI = onAgy(distiller.provider);
  const onCodexCLI = onCodex(distiller.provider);
  return (
    <div className="grid min-w-0 content-start gap-3 rounded-lg border border-border bg-background p-4" data-agent="distiller">
      <div>
        <div className="text-[15px] font-extrabold">濃縮教訓</div>
        <p className="text-[13px] text-muted-foreground">把審查意見和你在 PR 上的修正濃縮成教訓，之後派工時附給 AI。一次讀很多，用中型的模型。</p>
      </div>
      <SelectField
        label="用哪一個"
        value={distiller.provider}
        error={problems["distiller.provider"]}
        options={[
          { value: "", label: "預設（Claude CLI）" },
          ...(distiller.provider.trim() === claude ? [{ value: distiller.provider, label: "Claude CLI" }] : []),
          { value: agy, label: BACKENDS.agy.label },
          { value: codex, label: BACKENDS.codex.label },
          ...providerChoices(providers, distiller.provider, [claude, agy, codex]),
        ]}
        onChange={(provider) => set({ provider, model: "" })}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        {onCLI ? (
          <ModelSelect label="模型" value={distiller.model} inherit={`預設（${modelLabel(defaults.distiller_model ?? "sonnet")}）`} onChange={(model) => set({ model })} />
        ) : onAgyCLI || onCodexCLI ? (
          <CliModelSelect cli={onAgyCLI ? "agy" : "codex"} label="模型" value={distiller.model} inherit={`預設（${onAgyCLI ? "agy" : "Codex"} 自己決定）`} onChange={(model) => set({ model })} />
        ) : (
          <ProviderModel provider={providerNamed(providers, distiller.provider)} model={distiller.model} problems={problems} at="distiller" onChange={(change) => set({ model: change.model ?? distiller.model })} />
        )}
      </div>
    </div>
  );
}

/** PRICES are a provider's prices, in the page's words. */
const PRICES: { key: "input_usd" | "output_usd" | "cached_usd"; label: string; empty: string }[] = [
  { key: "input_usd", label: "輸入", empty: "不算金額" },
  { key: "output_usd", label: "輸出", empty: "不算金額" },
  { key: "cached_usd", label: "讀快取的輸入", empty: "跟輸入一樣" },
];

/**
 * ProviderFields edit the APIs of other vendors (providers, design.md §5.5, 5.1): their names, addresses, the
 * environment variable their key is in, their model and prices. The key itself is never on the page. Each says what uses
 * it: a renamed one takes the judge, the triage, the interpreter and the distiller that named it along.
 */
function ProviderFields({ config, onChange, defaults, problems, roster }: FormProps & { roster?: { provider: string } | null }) {
  const providers = providersOf(config);
  const refocus = useRef<string | null>(null);
  useEffect(() => {
    if (!refocus.current) return;
    const target = document.querySelector<HTMLElement>(refocus.current);
    refocus.current = null;
    target?.focus();
  });
  const setProvider = (i: number, change: Partial<ProviderSettings>) => onChange({ ...config, providers: providers.map((p, j) => (j === i ? { ...p, ...change } : p)) });
  const apis = defaults.providers?.apis ?? Object.keys(APIS);
  const judge = (config.agents.judge ?? NO_ROLE).backend.trim();
  const triage = (config.agents.triage ?? NO_ROLE).backend.trim();
  const interpreter = (config.agents.interpreter ?? NO_ROLE).backend.trim();
  const distiller = distillerOf(config).provider.trim();
  return (
    <div className="grid gap-3 px-5 pb-5">
      {problems["providers.roster"] && (
        <p role="alert" className="rounded-lg border-l-4 border-destructive bg-destructive/5 px-4 py-2.5 text-[13.5px] font-bold text-destructive">
          {problems["providers.roster"]}
        </p>
      )}
      {providers.length === 0 && <p className="text-[14px] text-muted-foreground">還沒有。沒有設定的話，判讀、分診、白話指令、濃縮教訓、議會都用 AI 工具。</p>}
      <ol className="grid grid-cols-[minmax(0,1fr)] gap-3">
        {providers.map((p, i) => {
          const name = p.name.trim();
          const at = `providers.${i}`;
          const users = [
            name && judge === name && "判讀者",
            name && triage === name && "分診",
            name && interpreter === name && "白話指令",
            name && distiller === name && "濃縮教訓",
            name && roster?.provider.trim() === name && "議會",
          ].filter(Boolean);
          return (
            // The fields are the provider's: the place is its key while the page has it.
            <li key={i} data-provider={i} className="min-w-0 rounded-lg border border-border bg-background p-4">
              <div className="flex items-start gap-3">
                <div className="min-w-0 flex-1">
                  <TextField
                    label="名字"
                    mono
                    value={p.name}
                    error={problems[`${at}.name`]}
                    onChange={(value) => onChange(renameProvider(config, i, value))}
                    hint="其他地方用這個名字選它。小寫英文、數字和連字號，例如 openai。"
                  />
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="mt-5"
                  aria-label={`拿掉 ${name || `第 ${i + 1} 家`}`}
                  onClick={() => {
                    refocus.current = providers.length > 1 ? `[data-provider="${Math.min(i, providers.length - 2)}"] input` : "[data-add-provider]";
                    onChange({ ...config, providers: providers.filter((_, j) => j !== i) });
                  }}
                >
                  <Trash2 aria-hidden />
                </Button>
              </div>
              <p className="mt-1 text-[12.5px] text-muted-foreground" data-provider-users>
                {users.length > 0 ? `用到它的：${users.join("、")}。` : "還沒有用到它：在上面的「判讀、分診、白話指令與濃縮」或「議會名單」選它。"}
              </p>
              <div className="mt-3 grid gap-3 sm:grid-cols-2">
                <SelectField
                  label="API 的種類"
                  value={p.api}
                  error={problems[`${at}.api`]}
                  options={[...apis.map((a) => ({ value: a, label: APIS[a] ?? a })), ...(p.api && !apis.includes(p.api) ? [{ value: p.api, label: p.api }] : [])]}
                  onChange={(api) => setProvider(i, { api })}
                />
                <TextField
                  label="網址"
                  mono
                  value={p.base_url}
                  placeholder="https://api.openai.com/v1"
                  error={problems[`${at}.base_url`]}
                  onChange={(base_url) => setProvider(i, { base_url })}
                  hint="API 的網址，通常到 /v1 為止。這台電腦上的（localhost）才可以用 http://。"
                />
                <TextField
                  label="金鑰放在哪個環境變數"
                  mono
                  value={p.key_env}
                  placeholder="OPENAI_API_KEY"
                  error={problems[`${at}.key_env`]}
                  onChange={(key_env) => setProvider(i, { key_env })}
                  hint="金鑰不寫進設定檔：在這台電腦設好這個環境變數，再開工作台。健康檢查會看它在不在、連不連得到。"
                />
                <TextField
                  label="預設模型"
                  mono
                  value={p.model}
                  placeholder="例如 gpt-5-mini"
                  error={problems[`${at}.model`]}
                  onChange={(model) => setProvider(i, { model })}
                  hint="用它的地方沒有指定模型時用這個。"
                />
              </div>
              <div className="mt-3 grid gap-1" data-provider-prices>
                <div className="text-[13px] font-bold text-muted-foreground">價錢（每一百萬個 token）</div>
                <div className="grid gap-3 sm:grid-cols-3">
                  {PRICES.map((price) => (
                    <DecimalField
                      key={price.key}
                      label={price.label}
                      prefix="US$"
                      step={0.01}
                      empty={price.empty}
                      value={p[price.key]}
                      error={problems[`${at}.${price.key}`]}
                      onChange={(value) => setProvider(i, { [price.key]: value })}
                    />
                  ))}
                </div>
                <p className="text-[12.5px] text-muted-foreground">填了才算得出花了多少，預算才管得到它；不填就只受時間限制。價錢照這家公布的填。</p>
              </div>
            </li>
          );
        })}
      </ol>
      <div>
        <Button
          type="button"
          variant="outline"
          data-add-provider
          onClick={() => {
            refocus.current = `[data-provider="${providers.length}"] input`;
            onChange({ ...config, providers: [...providers, newProvider(providers)] });
          }}
        >
          <Plus aria-hidden /> 加一家
        </Button>
      </div>
    </div>
  );
}

/** ConfigForm edits the part of the configuration a person changes: the name, the commands, who writes the code, the review. */
export function ConfigForm({
  config,
  onChange,
  defaults,
  problems,
  roster,
}: {
  config: Config;
  onChange: (config: Config) => void;
  defaults: Defaults;
  problems: Record<string, string>;
  /** The council's provider as its form has it, when the roster can be read: it says it uses a provider. */
  roster?: { provider: string } | null;
}) {
  const d = defaults.config;
  const backend = config.agents.implementer.backend || d.backend;
  const setRepo = (i: number, key: "setup" | "build" | "test", value: string) =>
    onChange({ ...config, repos: config.repos.map((r, j) => (j === i ? { ...r, [key]: value } : r)) });

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <Panel>
        <PanelHead title="專案" />
        <div className="grid gap-4 px-5 pb-5 sm:grid-cols-2">
          <TextField label="名稱" value={config.name} error={problems.name} onChange={(name) => onChange({ ...config, name })} hint="寫進給 AI 看的說明檔。" />
          <TextField label="說明" value={config.description} onChange={(description) => onChange({ ...config, description })} placeholder="給看這份設定的人" hint="AWK 不讀它，只是讓人知道這是什麼專案。" />
        </div>
      </Panel>

      <Panel>
        <PanelHead title="分支" sub="只能看，不能在這裡改。" />
        <dl className="grid gap-3 px-5 pb-4 sm:grid-cols-2">
          {[
            { label: "整合分支", value: config.integration_branch, sub: "每個 PR 都合併到這裡。" },
            { label: "發版分支", value: config.release_branch, sub: "發新版本時才合併到這裡。" },
          ].map((b) => (
            <div key={b.label} className="flex items-start gap-3 rounded-lg border border-border px-3 py-2.5">
              <GitBranch className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
              <div className="min-w-0">
                <dt className="text-[13px] font-bold text-muted-foreground">{b.label}</dt>
                <dd className="break-all font-mono text-[14px] font-bold">{b.value || "（沒有設定）"}</dd>
                <dd className="text-[12.5px] text-muted-foreground">{b.sub}</dd>
              </div>
            </div>
          ))}
        </dl>
        <p className="border-t border-border px-5 py-3 text-[13px] text-muted-foreground">
          換分支要先在 GitHub 上建好那個分支，再到終端機改 <code className="rounded bg-muted px-1 font-mono text-[12.5px]">.ai/config.yaml</code>，改完跑{" "}
          <code className="rounded bg-muted px-1 font-mono text-[12.5px]">awkit doctor</code> 檢查。
        </p>
      </Panel>

      <Panel>
        <PanelHead title="建置與測試" sub="執行者交 PR 前會跑這些指令，審查會再跑一次測試。開始工作前，建置和測試都要填。" />
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-5 pb-5">
          {config.repos.map((repo, i) => (
            <div key={repo.name} className="min-w-0 rounded-lg border border-border bg-background p-4">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[15px] font-extrabold">{repo.name}</span>
                <span className="font-mono text-[12.5px] text-muted-foreground">{repo.path}</span>
                {repo.language && <Tag>{repo.language}</Tag>}
                {(!repo.build.trim() || !repo.test.trim()) && (
                  <Tag tone="caution" icon={TriangleAlert} className="ml-auto">
                    {!repo.build.trim() && !repo.test.trim() ? "建置和測試都還沒填" : !repo.build.trim() ? "建置還沒填" : "測試還沒填"}
                  </Tag>
                )}
              </div>
              <div className="mt-3 grid gap-3 lg:grid-cols-3">
                <TextField label="準備（可以不填）" mono value={repo.setup} placeholder={exampleOf(repo.language, "setup")} onChange={(v) => setRepo(i, "setup", v)} hint="建置前先跑，例如安裝套件。" />
                <TextField label="建置" mono value={repo.build} placeholder={exampleOf(repo.language, "build")} onChange={(v) => setRepo(i, "build", v)} />
                <TextField label="測試" mono value={repo.test} placeholder={exampleOf(repo.language, "test")} onChange={(v) => setRepo(i, "test", v)} />
              </div>
            </div>
          ))}
          {config.repos.length === 0 && <p className="text-[14px] text-muted-foreground">設定裡沒有列出任何 repo。</p>}
          <p className="text-[12.5px] text-muted-foreground">改了這些指令，存檔時也會一起更新 CI 的 workflow。</p>
        </div>
      </Panel>

      <Panel data-settings="implementer">
        <PanelHead title="誰來寫程式" sub="執行者照工單寫程式、跑檢查。它用的 AI 工具要先在這台電腦裝好並登入，健康檢查會檢查。" />
        <div className="grid gap-4 px-5 pb-5" data-agent="implementer">
          <fieldset className="grid gap-2 sm:grid-cols-2">
            <legend className="sr-only">執行者用的工具</legend>
            {d.backends.map((id) => (
              <label key={id} className="flex cursor-pointer gap-3 rounded-lg border border-border p-3 has-[:checked]:border-foreground/70 has-[:focus-visible]:ring-3 has-[:focus-visible]:ring-ring/50">
                <input
                  type="radio"
                  name="backend"
                  value={id}
                  checked={backend === id}
                  // Another tool's model and effort have other names: they start from its own.
                  onChange={() => onChange({ ...config, agents: { ...config.agents, implementer: { ...config.agents.implementer, backend: id, model: "", effort: "" } } })}
                  className="mt-1 accent-[var(--foreground)]"
                />
                <span className="min-w-0">
                  <span className="block text-[15px] font-bold">
                    {BACKENDS[id]?.label ?? id}
                    {id === d.backend && <span className="ml-1.5 text-[12.5px] font-normal text-muted-foreground">預設</span>}
                  </span>
                  <span className="block text-[13px] text-muted-foreground">{BACKENDS[id]?.sub}</span>
                </span>
              </label>
            ))}
          </fieldset>
          <AgentTuning role="implementer" config={config} onChange={onChange} defaults={d} problems={problems} />
        </div>
      </Panel>

      <Panel data-settings="agents">
        <PanelHead title="審查與解衝突" sub="engine 用它們審 PR，以及解 PR 和整合分支的衝突。空著就用預設，預設跟著上面的執行者。" />
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-5 pb-5 xl:grid-cols-2">
          {FOLLOWING_ROLES.map((role) => (
            <AgentFields key={role} role={role} config={config} onChange={onChange} defaults={d} problems={problems} />
          ))}
        </div>
      </Panel>

      <Panel data-settings="written-tests">
        <PanelHead
          title="另寫測試"
          sub="審查前，讓另一個 AI（測試者）替這次的改動另寫幾個測試，engine 自己跑一次，結果交給審查者當第二道檢查。寫的測試不會進 PR。"
        />
        <WrittenTestsFields config={config} onChange={onChange} defaults={d} problems={problems} />
      </Panel>

      <Panel data-settings="engine">
        <PanelHead title="同時做幾件事" sub="engine 同時寫、審、解衝突的工單數。不填就一次一件。" />
        <EngineFields config={config} onChange={onChange} defaults={d} problems={problems} />
      </Panel>

      <Panel data-settings="budget">
        <PanelHead title="預算與異常" sub="AI 用了多少、做得對不對勁。到了就先停下那張工單（或這一輪）等你。" />
        <BudgetFields config={config} onChange={onChange} defaults={d} problems={problems} />
      </Panel>

      <Panel data-settings="guardrails">
        <PanelHead title="防護" sub="AI 讀到什麼、寫出什麼之前的檢查。擋下或記下的每一筆，都在「防護紀錄」頁看得到。" />
        <GuardrailFields config={config} onChange={onChange} defaults={d} problems={problems} />
      </Panel>

      <Panel data-settings="judge">
        <PanelHead
          title="判讀、分診、白話指令與濃縮"
          sub="不用工具、讀一段文字就回答的工作。可以用 AI 工具，也可以用下面「其他廠商的模型」。空著就用預設。"
        />
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-5 pb-5 xl:grid-cols-2">
          <HelperFields role="judge" config={config} onChange={onChange} defaults={d} problems={problems} />
          <HelperFields role="triage" config={config} onChange={onChange} defaults={d} problems={problems} />
          <HelperFields role="interpreter" config={config} onChange={onChange} defaults={d} problems={problems} />
          <DistillerFields config={config} onChange={onChange} defaults={d} problems={problems} />
        </div>
      </Panel>

      <Panel data-settings="providers">
        <PanelHead
          title="其他廠商的模型"
          sub="判讀、分診、白話指令、濃縮教訓、議會這類只要一段文字回答的工作，可以交給別家的 API：OpenAI，或講 OpenAI 相容 API 的（Gemini、DeepSeek、OpenRouter、這台電腦上的 Ollama）。寫程式、審查、解衝突、寫測試要用工具，只能用 AI 工具。"
        />
        <ProviderFields config={config} onChange={onChange} defaults={d} problems={problems} roster={roster} />
      </Panel>

      <Panel>
        <PanelHead title="審查與合併" />
        <div className="grid gap-4 px-5 pb-5 sm:grid-cols-2">
          <NumberField
            label="過關分數"
            hint="審查給 1 到 10 分，達到這個分數 PR 才合併。"
            min={1}
            max={10}
            unit="分（滿分 10）"
            value={config.review.score_threshold}
            fallback={d.score_threshold}
            error={problems.score}
            onChange={(score_threshold) => onChange({ ...config, review: { ...config.review, score_threshold } })}
          />
          <SelectField
            label="合併的方式"
            value={config.review.merge_strategy || d.merge_strategy}
            options={d.strategies.map((s) => ({ value: s, label: STRATEGIES[s] ?? s }))}
            onChange={(merge_strategy) => onChange({ ...config, review: { ...config.review, merge_strategy } })}
          />
        </div>
      </Panel>

      <Panel>
        <PanelHead title="重試與時限" sub="不填就用預設。" />
        <div className="grid gap-4 px-5 pb-5 sm:grid-cols-2 lg:grid-cols-3">
          <NumberField
            label="審查重試、解衝突，各最多幾次"
            hint="審查沒能做完要重來、PR 和整合分支衝突要解，各到這個次數就停下來等你。審查要求修改的次數在「預算與異常」設。"
            unit="次"
            value={config.retries.review_attempts}
            fallback={d.review_attempts}
            error={problems.attempts}
            onChange={(review_attempts) => onChange({ ...config, retries: { ...config.retries, review_attempts } })}
          />
          <NumberField
            label="執行者失敗後再試幾次"
            hint="寫工單的 agent 沒能交出改動時，重寫幾次；用完那張工單就停下來等你。0 就是不重試。"
            min={0}
            unit="次"
            value={config.retries.worker}
            fallback={d.worker_retries}
            error={problems.retries}
            onChange={(worker) => onChange({ ...config, retries: { ...config.retries, worker } })}
          />
          <NumberField
            label="一個建置或測試指令最多跑多久"
            hint="超過就停掉，算驗證失敗。測試跑得久的專案調高一點。"
            unit="分鐘"
            value={config.verify_minutes}
            fallback={d.verify_minutes}
            error={problems.minutes}
            onChange={(verify_minutes) => onChange({ ...config, verify_minutes })}
          />
        </div>
      </Panel>
    </div>
  );
}
