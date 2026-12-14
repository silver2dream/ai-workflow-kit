import { request } from "@/lib/api";

/** The council's roster as the file has it: an empty value is the default, and is not written down. */
export interface Roster {
  language: string;
  model: string;
  effort: string;
  /** Who answers for the moderator and the roles that name none: claude, agy, codex, one of the configuration's providers, or empty for the Claude CLI. */
  provider?: string;
  limits: Limits;
  roles: Role[];
}

/** The limits of one plan; null is the default. */
export interface Limits {
  topics: number | null;
  disputes: number | null;
  dispute_rounds: number | null;
  calls: number | null;
  parallel: number | null;
  timeout_seconds: number | null;
  writing_timeout_seconds: number | null;
}

export interface Role {
  id: string;
  title: string;
  /** Who answers for this role, as the roster's provider does; empty for the roster's. */
  provider?: string;
  model: string;
  effort: string;
  stance: string;
  owns: string[];
  decides: boolean;
  plans: boolean;
  /** The id the role has in the file, for one whose id was changed: it keeps its place and its comments. */
  from?: string;
}

/** The part of the configuration a person changes here. The repos and branches are shown, not changed. */
export interface Config {
  name: string;
  description: string;
  integration_branch: string;
  release_branch: string;
  repos: RepoCommands[];
  /**
   * The agents that write a ticket, review its pull request and resolve its conflict: what is empty or null is the role's
   * default, and the reviewer's and the resolver's defaults follow the implementer. The implementer is read from the keys
   * it had before too (worker.backend and the others), and saved under agents.implementer. The judge reads a text with
   * no tools, on an agent CLI or a provider; with no backend it runs on the reviewer's. So do the triage, which says
   * what becomes of a ticket whose step ended with an error, and the interpreter, which reads the person's plain words
   * as a draft of commands.
   */
  agents: { implementer: AgentRole; reviewer: AgentRole; resolver: AgentRole; tester: AgentRole; judge: AgentRole; triage: AgentRole; interpreter: AgentRole };
  review: { score_threshold: number | null; merge_strategy: string; jittest: WrittenTests };
  retries: { review_attempts: number | null; worker: number | null };
  verify_minutes: number | null;
  /** How much the engine does at once: null is one step at a time; a backend left out has no limit of its own. And what its agents may spend, and the anomaly rules. */
  engine: {
    max_parallel: number | null;
    max_per_backend: Record<string, number>;
    budget?: BudgetSettings;
    anomalies?: AnomalySettings;
    /** How often one ticket's steps' errors are triaged (engine.triage.max): null is the default, 0 asks no model. */
    triages?: number | null;
  };
  /** What the project adds to the built-in high-risk rules: paths (globs, as a ticket's), and how many deleted files make a change high risk (null is the default). */
  high_risk: HighRisk;
  /** The rest of the guardrails (design.md §9.8, 4.5): "" and null are the defaults. */
  guardrails?: GuardrailSettings;
  /** The APIs of other vendors (providers), by their names in order (design.md §5.5, 5.1). */
  providers?: ProviderSettings[];
  /** Who distills the lessons (lessons.distiller): an empty provider is the Claude CLI, an empty model its default. */
  distiller?: { provider: string; model: string };
}

/**
 * A provider as the page edits it. Its key is not here: key_env names the environment variable that holds it. The
 * prices are dollars a million tokens, null where not known.
 */
export interface ProviderSettings {
  name: string;
  api: string;
  base_url: string;
  key_env: string;
  model: string;
  input_usd: number | null;
  output_usd: number | null;
  cached_usd: number | null;
  /** The name the file has for it, for one whose name was changed: it keeps its place and its comments. */
  from?: string;
}

/**
 * guardrails.injection, .moderation, .personal_data and .egress. The lists (paths, hosts) are kept as typed, a line
 * each: the server trims them and leaves the empty ones out. The policy is a text of its own, of several lines.
 */
export interface GuardrailSettings {
  injection: { classifier: string; threshold: number | null };
  moderation: { paths: string[]; action: string; policy: string };
  personal_data: { reader: string };
  egress: { sources: string[]; module_hosts: string[] };
}

/**
 * review.jittest: the tests another agent, the tester, writes of a change before its review. They are written where
 * enabled; null and "" are the defaults: no number of test files is no limit, and the tester writes what the change
 * needs; 0 redos is none.
 */
export interface WrittenTests {
  enabled: boolean;
  max_tests: number | null;
  failure_policy: string;
  max_redo: number | null;
}

/** engine.budget: what a lane's ticket and a run may spend, in dollars of the costs reported and in minutes; null is no bound. */
export interface BudgetSettings {
  lane_usd: number | null;
  lane_minutes: number | null;
  run_usd: number | null;
  run_minutes: number | null;
}

/** engine.anomalies: the anomaly rules' thresholds; null is the default, 0 turns a rule off. */
export interface AnomalySettings {
  rounds: number | null;
  spike: number | null;
  repeated: number | null;
}

/** guardrails.high_risk: the paths are kept as typed, a line each; the server trims them and leaves the empty ones out. */
export interface HighRisk {
  paths: string[];
  delete_threshold: number | null;
}

export interface GuardrailDefaults {
  classifier: string;
  classifiers: string[];
  removed: Record<string, string>;
  threshold: number;
  action: string;
  actions: string[];
  /** How long the moderation policy may be, in characters. */
  max_policy: number;
  reader: string;
  readers: string[];
}

export type AgentRoleName = "implementer" | "reviewer" | "resolver" | "tester" | "judge" | "triage" | "interpreter";

/** The roles with no tools, which run on an agent CLI or a provider, and on the reviewer's tool where they name none. */
export type HelperRoleName = "judge" | "triage" | "interpreter";

/** One of the engine's agents as the file sets it. */
export interface AgentRole {
  backend: string;
  model: string;
  effort: string;
  minutes: number | null;
  usd: number | null;
}

export interface RepoCommands {
  name: string;
  path: string;
  language: string;
  setup: string;
  build: string;
  test: string;
}

export interface Defaults {
  roster: { model: string; limits: Limits; efforts: string[] };
  config: {
    backend: string;
    model: string;
    score_threshold: number;
    merge_strategy: string;
    review_attempts: number;
    worker_retries: number;
    verify_minutes: number;
    max_parallel: number;
    /** How many deleted files make a change high risk. */
    delete_threshold: number;
    /** The anomaly rules' thresholds when the file sets none. */
    anomalies: { rounds: number; spike: number; repeated: number };
    /** How often a ticket's errors are triaged when the file does not say, and the most it may say. */
    triages?: number;
    max_triages?: number;
    backends: string[];
    strategies: string[];
    efforts: string[];
    /** What the agents' settings may be: their default and largest minutes by role, and codex's efforts (efforts are Claude Code's). */
    agents: { minutes: Record<AgentRoleName, number>; max_minutes: Record<AgentRoleName, number>; codex_efforts: string[]; agy_efforts?: string[] };
    /** The written tests' defaults, the most redos a project may set, and the policies there are. The number of test files has neither. */
    jittest: { failure_policy: string; max_redo: number; max_redo_limit: number; policies: string[] };
    /** The guardrails' defaults and the values each choice may take; removed are the classifiers awkit took out, with why. */
    guardrails: GuardrailDefaults;
    /** What a provider may be: the APIs awkit speaks, the names it may not have, and the Claude CLI's name. */
    providers?: { apis: string[]; reserved: string[]; claude: string; agy?: string; codex?: string };
    /** The distiller's model on the Claude CLI where the file names none. */
    distiller_model?: string;
  };
}

export type ApplyStep = "check" | "change" | "checks" | "sync" | "done";
export type ApplyState = "working" | "done" | "failed" | "stopped";

/** Where a change of the settings is: `awkit settings apply` writes it as it goes. */
export interface ApplyRecord {
  pid: number;
  state: ApplyState;
  step: ApplyStep;
  what: ("roster" | "config")[];
  /** How it stopped: invalid, conflict, run, branch, checks, noci, slow, refused, stopped, error. */
  why?: string;
  error?: string;
  pr?: number;
  url?: string;
  unchanged?: boolean;
  /** Why the working tree was not brought up to the integration branch. */
  left?: string;
  lines: string[];
  started: string;
  updated: string;
}

/** What keeps the settings from being changed now. */
export interface Busy {
  kind: "run" | "meeting" | "approval" | "settings";
  plan?: string;
}

/** A role a roster can take on, written for the project's repos: "add a role" offers these. */
export interface RoleTemplate {
  id: string;
  title: string;
  stance: string;
  owns: string[];
  /** The preset whose roster has it, or "library" for the roles no preset starts with. */
  from: string;
}

export interface SettingsView {
  version: string;
  roster: Roster | null;
  roster_missing?: boolean;
  roster_problem?: string;
  role_templates?: RoleTemplate[];
  config: Config | null;
  config_problem?: string;
  defaults: Defaults;
  origin: boolean;
  busy: Busy | null;
  apply: ApplyRecord | null;
}

const project = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

export const settings = {
  get: (id: string) => request<SettingsView>("GET", `${project(id)}/settings`),
  save: (id: string, version: string, roster?: Roster, config?: Config) => request<void>("PUT", `${project(id)}/settings`, { version, roster, config }),
  retry: (id: string) => request<void>("POST", `${project(id)}/settings/retry`),
};
