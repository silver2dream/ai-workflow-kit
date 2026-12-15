// What the workbench's server answers, as internal/workbench writes it.
import type { ApprovalState, MeetingState } from "@/lib/council";

export type OnboardingStatus = "new" | "touring" | "paused" | "ended" | "done" | "skipped";

export interface Onboarding {
  status: OnboardingStatus;
  step: number;
  done: string[];
  list_hidden: boolean;
}

export interface ProjectView {
  id: string;
  path: string;
  name: string;
  problem?: string;
}

export interface Session {
  version: string;
  settings_path: string;
  projects: ProjectView[];
  onboarding: Onboarding;
}

/** The run's state: whether a run holds the project's lock, and whether it is alive. */
export type RunState = "running" | "no_lock" | "stale_lock" | "lock_corrupt" | "unknown";

export interface StatusReport {
  timestamp_utc: string;
  root: string;
  run: {
    state: RunState;
    pid?: number;
    process_alive?: boolean;
    start_time?: string;
    session: {
      session_id?: string;
      started_at?: string;
      ended_at?: string;
      exit_reason?: string;
      actions_count?: number;
    };
  };
  control: { stop_present: boolean; loop_count?: number };
  suggestions?: string[];
  warnings?: string[];
}

export type Stage = "needs_you" | "in_review" | "in_progress" | "rework" | "ready" | "waiting";

export interface Ticket {
  number: number;
  title: string;
  url?: string;
  stage: Stage;
  why?: string;
  waits_for?: number[];
}

export interface TicketsView {
  /** done_titles are the titles of the tickets that are done, by number. */
  tickets?: { open: Ticket[]; done: number; done_titles?: Record<string, string> };
  stages: { stage: Stage; title: string }[];
  error?: string;
  asked_at: string;
}

export interface TraceEvent {
  seq: number;
  ts: string;
  component: string;
  type: string;
  level: string;
  issue_id?: number;
  pr_number?: number;
  data?: Record<string, unknown>;
}

/** Who dispatched a run: what the worker's functions write is under the Principal's name whichever calls them. */
export type Dispatcher = "engine" | "principal";

export interface EventsView {
  session?: string;
  dispatcher?: Dispatcher;
  events: TraceEvent[];
}

/** A check of awkit doctor: which, what it found and its facts (said by lib/checks), and the terminal's words. */
export interface Check {
  /** The check's code: "agent-image". */
  id: string;
  /** What it found, among its check's: "not-built". */
  found: string;
  facts: Record<string, unknown> | null;
  /** The check's name in the terminal. */
  name: string;
  status: "ok" | "warning" | "error" | string;
  /** What the terminal says of it, in English. */
  message: string;
  /** The page clears what it found, by clean_key, as awkit reset does. */
  can_clean?: boolean;
  clean_key?: string;
}

/** What clearing did: each thing cleared, or not, with what awkit reset said. */
export interface CleanView {
  results: { name: string; done: boolean; message: string }[];
}

/** Where the project's agent image is (internal/workbench/image.go). */
export interface ImageView {
  /** The image's name; "" when the configuration makes none (problem says why). */
  image: string;
  /** The agents run in containers: no run starts without the image. */
  containers: boolean;
  /** The build the page started goes on, since started_at. */
  building: boolean;
  started_at?: string;
  /** docker has the image. */
  built: boolean;
  /** What keeps docker from being asked. */
  docker?: string;
  problem?: string;
  /** The build the page started last said something: the log named image. */
  log: boolean;
}

/** awkit doctor, both halves. */
export interface Health {
  /** What a run needs: the tools, the configuration, the remote. */
  setup: Check[];
  /** What earlier runs left behind. */
  state: Check[];
}

export interface Milestone {
  key: string;
  title: string;
  goal: string;
  done_when: string[];
}

export interface PlanView {
  id: string;
  brief: string;
  milestones: Milestone[];
  tickets: { key: string; title: string; repo: string; issue?: number; depends_on?: string[] }[];
  approved: number;
  /** Where its meeting is; none for a plan held before meetings said so. */
  meeting?: MeetingState;
  /** Where its approval from the workbench is. */
  approval?: ApprovalState;
}

/** A log of a run: the run's own, of a run started from the page. */
export interface RunLog {
  name: string;
  size: number;
  updated: string;
}

/** A piece of a log, from where the page read last. */
export interface RunOutput {
  exists: boolean;
  text: string;
  next: number;
  /** The text does not follow what was read before: the log started over, or only its end is given. */
  fresh: boolean;
}

/** What the engine does in a step: the decision it acts on, and since when. */
export interface EngineStep {
  action: string;
  issue?: number;
  pr?: number;
  /** conflict or rebase: the step resolves the pull request. */
  merge?: string;
  since: string;
}

/** The engine's run file: its process, its beat, the steps that run (lanes run side by side), and how it ended. */
export interface EngineRun {
  pid: number;
  host: string;
  started: string;
  beat: string;
  only?: number;
  /** How many steps the run runs at once: engine.max_parallel, or what a person set for the run. */
  parallel?: number;
  /** The steps that run, the oldest first. */
  steps?: EngineStep[];
  /** What the run's agents used so far. */
  spent?: Spent;
  ended?: string;
  reason?: string;
}

/** What runs of agents used in all: a ticket's, or a run's. The cost is of what was reported; unknown counts the runs that reported none (Codex). */
export interface Spent {
  runs: number;
  duration_ms: number;
  input_tokens?: number;
  cached_tokens?: number;
  output_tokens?: number;
  cost_usd: number;
  unknown?: number;
}

/** What a lane's ticket and a run may spend (engine.budget): 0 is no bound. */
export interface Budget {
  run_usd: number;
  run_minutes: number;
  lane_usd: number;
  lane_minutes: number;
}

export type LaneState =
  | "blocked"
  | "ready"
  | "implementing"
  | "checking"
  | "reviewing"
  | "review_retry"
  | "rework"
  | "awaiting_approval"
  | "queued"
  | "resolving"
  | "merged"
  | "completed"
  | "needs_you"
  | "paused"
  | "cancelled";

/** A guardrail's verdict on what was read or written for a ticket. */
export interface LaneVerdict {
  result: "block" | "flag" | string;
  class: string;
  stage: string;
  rule: string;
  piece?: string;
  source?: string;
  reason: string;
  at: string;
}

/** A ticket's way to the integration branch, as the engine keeps it. */
export interface Lane {
  issue: number;
  state: LaneState;
  pr?: number;
  /** conflict or rebase, while it is resolved. */
  resolve?: string;
  why?: string;
  note?: string;
  attempts: { failures?: number; reviews?: number; conflicts?: number; checks?: number; rounds?: number; triages?: number };
  /** The person's priority: 1 first; none is after every lane that has one. */
  priority?: number;
  /** When the person pinned it in a group to be done together: the lanes pinned at one time are a group. */
  pinned?: string;
  /** The person wants it not merged yet. */
  hold?: boolean;
  /** Where a paused lane goes back to; for one that waits over a step's error, where that step was at. */
  resume?: LaneState;
  since: string;
  /** Its place in the merge queue, 1 the next to be merged; none when it is not in it. */
  queue?: number;
  /** What the engine does on it now. */
  step?: EngineStep;
  /** The latest verdict on its ticket in the last run that was not a pass. */
  verdict?: LaneVerdict;
  /** What its ticket's agents used, over its life; none when none ran. */
  spent?: Spent;
  /** The triage it waits for the person over: set while it waits because a step of it ended with an error. */
  triage?: LaneTriage;
}

/** The triage of a step's error (engine.TriageEvent): the step, its error, and what the triage said or why it was not acted on. */
export interface LaneTriage {
  step: string;
  /** The step's error, with credentials masked. */
  error: string;
  /** What the triage chose and why, as far as it answered. */
  action?: string;
  reason?: string;
  note?: string;
  /** Why the triage was not asked, or its answer not acted on, in the person's words. */
  said?: string;
  /** What the engine did with the ticket: one of the actions, or stopped. */
  did: string;
  /** How often the ticket's errors were triaged and it went on. */
  triaged: number;
}

export interface EngineReply {
  id: string;
  kind: string;
  result: "applied" | "rejected" | string;
  reason?: string;
  at: string;
}

/** The engine's state, as `awkit status` reads it too. */
export interface EngineView {
  run?: EngineRun;
  going: boolean;
  /** Every lane not over, and those that ended in the last run, in the order they are shown. */
  lanes: Lane[];
  /** The lanes that ended before the last run: not listed. */
  earlier: number;
  limits: { failures: number; reviews: number; conflicts: number; checks?: number; rounds?: number; triages?: number };
  /** What a lane's ticket and a run may spend. */
  budget?: Budget;
  pending: EngineCommand[];
  replies: EngineReply[];
  problems?: string[];
}

/** The commands of one lane the workbench gives, by the last part of their address. */
export type LaneCommand = "pause" | "resume" | "cancel" | "note" | "priority" | "hold" | "release";

/** A command the engine has not answered yet. */
export interface EngineCommand {
  id: string;
  kind: string;
  issue?: number;
  args?: Record<string, string>;
  by: string;
  at: string;
}

/** Why a change is high risk: a rule, its reason in the server's words, and the files it found. */
export interface RiskReason {
  rule: string;
  reason: string;
  files?: string[];
}

/** One file of a change, as the diff the review read has it. */
export interface ChangedFile {
  path: string;
  /** The path it had, when it was renamed. */
  from?: string;
  status: "added" | "deleted" | "renamed" | "modified" | string;
  added: number;
  removed: number;
  /** The diff does not show its lines. */
  binary?: boolean;
}

/** What the review kept for the owner of a change that waits for their approval. */
/** One place the moderator pointed at in what a change adds to the product's content (guardrails.moderation). */
export interface Moderated {
  file: string;
  /** The line of the file it is on; none when it is not known. */
  line?: number;
  /** The words themselves, as the file has them; what the moderator gave, when they are not in the file. */
  quote?: string;
  /** The moderator's kind, or "unread" and "steers", which are about the reading itself. */
  kind: string;
  reason?: string;
  /** The moderator pointed at words that are not in what the change adds. */
  unlocated?: boolean;
}

export interface ApprovalRequest {
  issue: number;
  pr: number;
  /** The commit the review approved. */
  head?: string;
  reasons: RiskReason[];
  /** What the moderator pointed at, whatever the change waits for; none when it read nothing or found nothing. */
  moderation?: Moderated[];
  score?: number;
  summary?: string;
  /** None in what was kept before the files were. */
  files?: ChangedFile[];
  at: string;
}

/** One check of a pull request's head, in gh's buckets. */
export interface PullCheck {
  name: string;
  bucket: "pass" | "fail" | "pending" | "skipping" | "cancel" | string;
  link?: string;
}

/** A pull request as GitHub has it now. */
export interface PullRequest {
  state: string;
  head: string;
  base?: string;
  url?: string;
  checks: PullCheck[];
}

/** Something the owner said of a ticket: a reason they returned it with. */
export interface OwnerNote {
  at: string;
  kind: string;
  by?: string;
  text: string;
}

/** What the owner is shown of a change that waits for their approval. */
export interface ApprovalView {
  lane: Lane;
  /** None when the review kept nothing, or what it kept is of another pull request. */
  request?: ApprovalRequest;
  /** The guardrails' verdicts on the ticket that were not a pass, the latest first. */
  verdicts: LaneVerdict[];
  /** The verdicts past those listed. */
  more?: number;
  notes: OwnerNote[];
  /** The ticket's commands the engine has not answered yet. */
  pending: EngineCommand[];
  problems?: string[];
  /** None when GitHub could not be asked; pr_problem says why. */
  pr?: PullRequest;
  pr_problem?: string;
}

/** What became of an approval or a return: answered by the run that goes, or left in the inbox for the next run. */
export interface LaneCommandView {
  command: EngineCommand;
  going: boolean;
  answered: boolean;
  reply?: EngineReply;
}

/**
 * A command of a draft the interpreter made of the person's plain words (interpret.Command, design.md §11, task 5.4):
 * its kind, by the engine's name, and the fields its kind uses. A priority is always said: 0 takes it off.
 */
export interface DraftCommand {
  kind: string;
  issue?: number;
  /** The tickets of a group (pin, unpin). */
  issues?: number[];
  note?: string;
  priority: number;
  parallel?: number;
}

/** A draft of commands, checked by the server. Nothing of it is given to the engine until the person sends it. */
export interface DraftView {
  commands: DraftCommand[];
  /** How the interpreter read the words, in a sentence or two. */
  explanation: string;
  /** A run went when the words were read: its commands are taken at once, or kept for the next run. */
  going: boolean;
}

/** What became of a stop: given to the engine, and answered; or the run's process ended from the workbench. */
export interface StopView {
  engine: boolean;
  answered: boolean;
  reply?: EngineReply;
  ended: boolean;
}

/** An answer the server gave with an error: what it said, its status, and the code it tells the error apart by, when it gave one. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: string,
  ) {
    super(message);
  }
}

/** LOCKED_EVENT is sent on the window when the workbench no longer knows this browser. */
export const LOCKED_EVENT = "awk:locked";

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (method !== "GET") {
    // The server takes a change only with this header: a page of another
    // site cannot send it.
    headers["X-AWK-Workbench"] = "1";
  }
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(path, {
    method,
    headers,
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (response.status === 204) return undefined as T;
  let data: unknown = null;
  try {
    data = await response.json();
  } catch {
    // An answer that is not JSON is said by its status below.
  }
  if (!response.ok) {
    if (response.status === 401) {
      // The workbench was started again, and its new key is not this
      // browser's: only the address it printed lets the browser in. The
      // whole page says so, not only the part that asked.
      window.dispatchEvent(new Event(LOCKED_EVENT));
      throw new ApiError("工作台不認得這個瀏覽器了：請用終端機裡 awkit ui 最後印出的網址重新打開。", 401);
    }
    const said = data && typeof data === "object" && "error" in data ? String((data as { error: unknown }).error) : "";
    const code = data && typeof data === "object" && "code" in data ? String((data as { code: unknown }).code) : undefined;
    throw new ApiError(said || `工作台回答 ${response.status}`, response.status, code);
  }
  return data as T;
}

const project = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

/** Where the project's working tree is, against its integration branch (internal/workbench/tree.go). */
export interface TreeView {
  /** The branch the folder is on; "" when it is on none. */
  branch: string;
  integration: string;
  /** There is an integration branch to compare with, here or on GitHub. */
  known: boolean;
  /** GitHub has the integration branch, as git last fetched it. */
  origin: boolean;
  /** Commits of the integration branch the folder lacks, and the folder's it lacks. */
  behind: number;
  ahead: number;
  /** The settings files that are not in the folder as the integration branch has them. */
  settings: string[];
  busy?: { kind: "run" | "meeting" | "approval" | "settings"; plan?: string };
}

/** drafted marks a command as one of a draft made of the person's plain words, which they confirmed: the record says so. */
const drafted = (words: boolean) => (words ? { words: true } : {});

export const api = {
  session: () => request<Session>("GET", "/api/session"),
  saveOnboarding: (onboarding: Onboarding) => request<Onboarding>("PUT", "/api/onboarding", onboarding),
  addProject: (path: string) => request<ProjectView>("POST", "/api/projects", { path }),
  removeProject: (id: string) => request<void>("DELETE", project(id)),
  status: (id: string) => request<StatusReport>("GET", `${project(id)}/status`),
  tickets: (id: string, fresh = false) => request<TicketsView>("GET", `${project(id)}/tickets${fresh ? "?fresh=1" : ""}`),
  events: (id: string, last = 300) => request<EventsView>("GET", `${project(id)}/events?last=${last}`),
  health: (id: string) => request<Health>("GET", `${project(id)}/health`),
  clean: (id: string, cleanKey: string) => request<CleanView>("POST", `${project(id)}/health/clean`, { clean_key: cleanKey }),
  image: (id: string) => request<ImageView>("GET", `${project(id)}/image`),
  buildImage: (id: string) => request<void>("POST", `${project(id)}/image/build`),
  stopImage: (id: string) => request<void>("POST", `${project(id)}/image/stop`),
  plans: (id: string) => request<{ plans: PlanView[] }>("GET", `${project(id)}/plans`),
  startRun: (id: string, issue?: number) => request<void>("POST", `${project(id)}/run`, { issue: issue ?? 0 }),
  stopRun: (id: string, now: boolean) => request<StopView>("POST", `${project(id)}/run/stop`, { now }),
  engine: (id: string) => request<EngineView>("GET", `${project(id)}/engine`),
  approval: (id: string, issue: number) => request<ApprovalView>("GET", `${project(id)}/lanes/${issue}/approval`),
  approveLane: (id: string, issue: number, words = false) => request<LaneCommandView>("POST", `${project(id)}/lanes/${issue}/approve`, drafted(words)),
  returnLane: (id: string, issue: number, note: string, words = false) =>
    request<LaneCommandView>("POST", `${project(id)}/lanes/${issue}/reject`, { note, ...drafted(words) }),
  laneCommand: (id: string, issue: number, command: LaneCommand, body: { note?: string; priority?: number } = {}, words = false) =>
    request<LaneCommandView>("POST", `${project(id)}/lanes/${issue}/${command}`, { ...body, ...drafted(words) }),
  pinLanes: (id: string, issues: number[], words = false) => request<LaneCommandView>("POST", `${project(id)}/lanes/pin`, { issues, ...drafted(words) }),
  unpinLanes: (id: string, issues: number[], words = false) => request<LaneCommandView>("POST", `${project(id)}/lanes/unpin`, { issues, ...drafted(words) }),
  setParallel: (id: string, parallel: number, words = false) =>
    request<LaneCommandView>("POST", `${project(id)}/engine/parallel`, { parallel, ...drafted(words) }),
  /** interpret asks for a draft of commands of the person's plain words; a 422 says, in their words, why none was made. */
  interpret: (id: string, text: string) => request<DraftView>("POST", `${project(id)}/interpret`, { text }),
  runLogs: (id: string) => request<{ logs: RunLog[] }>("GET", `${project(id)}/run/logs`),
  runOutput: (id: string, log: string, since: number) => request<RunOutput>("GET", `${project(id)}/run/output?log=${encodeURIComponent(log)}&since=${since}`),
  lessons: (id: string) => request<LessonsView>("GET", `${project(id)}/lessons`),
  decideLesson: (id: string, lesson: string, decision: LessonDecision) =>
    request<LessonView>("POST", `${project(id)}/lessons/${encodeURIComponent(lesson)}/${decision}`),
  verdicts: (id: string, q: VerdictQuery = {}) => request<VerdictsView>("GET", `${project(id)}/verdicts${verdictParams(q)}`),
  allowed: (id: string) => request<AllowedView>("GET", `${project(id)}/allowed`),
  /** allow lets a piece through by its whole digest; resume names the ticket whose lane it held up, to resume it in the same click. */
  allow: (id: string, digest: string, resume = 0) => request<AllowView>("POST", `${project(id)}/allowed`, { digest, resume }),
  undoAllow: (id: string, digest: string) => request<AllowView>("DELETE", `${project(id)}/allowed/${encodeURIComponent(digest)}`),
  streamURL: (id: string) => `${project(id)}/stream`,
  tree: (id: string) => request<TreeView>("GET", `${project(id)}/tree`),
  syncTree: (id: string) => request<TreeView>("POST", `${project(id)}/tree/sync`),
};

/** What verdicts a page asks for: a ticket, a family's key or a rule, the blocks alone, a piece's digest, and where the page before ended. */
export interface VerdictQuery {
  issue?: number;
  rule?: string;
  blocked?: boolean;
  digest?: string;
  before?: string;
  limit?: number;
}

export function verdictParams(q: VerdictQuery): string {
  const params = new URLSearchParams();
  if (q.issue) params.set("issue", String(q.issue));
  if (q.rule) params.set("rule", q.rule);
  if (q.blocked) params.set("blocked", "1");
  if (q.digest) params.set("digest", q.digest);
  if (q.before) params.set("before", q.before);
  if (q.limit) params.set("limit", String(q.limit));
  const s = params.toString();
  return s ? `?${s}` : "";
}

/** A verdict as it is on record: where it is in the project's events, its family, and whether its piece can be, and is, let through. */
export interface VerdictOnRecord {
  result: "block" | "flag" | string;
  class: string;
  stage: string;
  rule: string;
  piece?: string;
  source?: string;
  score?: number;
  reason: string;
  /** What matched, as the check saw it: it stays on this computer. */
  evidence?: string;
  /** The sha256 of the piece that was checked: what a piece is let through by. */
  digest?: string;
  at: string;
  issue?: number;
  session: string;
  seq: number;
  family: string;
  allowable?: boolean;
  allowed?: boolean;
}

export interface VerdictsView {
  verdicts: VerdictOnRecord[];
  /** How many the query matches, on every page. */
  total: number;
  /** For each family that has any, the verdicts the query matches but for its rule, in the order they are shown. */
  families: { key: string; count: number }[];
  /** Asks for the page after this one. */
  next?: string;
  /** The tickets whose lanes wait because the guard stopped what an agent was to read. */
  waiting: number[];
  /** The tickets whose resume is in the engine's inbox, not taken yet: given already. */
  resuming: number[];
}

/** The owner's leave to give the agents a piece the guard stopped. */
export interface Allowance {
  digest: string;
  rule: string;
  source?: string;
  issue?: number;
  evidence?: string;
  at: string;
  /** workbench or terminal. */
  by: string;
}

export interface AllowedView {
  allowed: Allowance[];
}

/** What came of letting a piece through: its leave (the first, when it was let through already), and the lane resumed with it. */
export interface AllowView {
  allowance: Allowance;
  already?: boolean;
  resume?: LaneCommandView;
}

export type LessonStatus = "quarantined" | "candidate" | "active" | "proven" | "retired";
export type LessonDecision = "approve" | "reject";

/** A lesson the reviews taught, as internal/workbench writes it. */
export interface LessonView {
  id: string;
  title: string;
  description?: string;
  /** The text the AI reads, with characters a person cannot see shown as <U+200B>. */
  content: string;
  status: LessonStatus;
  hits: number;
  misses: number;
  categories: string[];
  scope: string[];
  created_at: string;
  last_hit_at?: string;
  /** distiller, human-correction or human. */
  source: string;
  /** Why the screening held it back; kept after a person turned it down. */
  held_back?: string;
  /** The text has characters a person cannot see. */
  hidden?: boolean;
  evidence: { issue: number; pr: number }[];
}

export interface LessonsView {
  lessons: LessonView[];
}
