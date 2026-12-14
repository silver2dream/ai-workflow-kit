import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type EngineView, type EventsView, type LessonsView, type PlanView, type ProjectView, type StatusReport, type TicketsView, type TreeView } from "@/lib/api";
import { useResource, useStream, type Area, type Resource } from "@/lib/resource";
import { council, type RosterView } from "@/lib/council";

export interface ProjectData {
  project: ProjectView;
  status: Resource<StatusReport>;
  /** The engine's run and lanes: what it does now, and where each ticket is in its hands. */
  engine: Resource<EngineView>;
  tickets: Resource<TicketsView>;
  events: Resource<EventsView>;
  plans: Resource<{ plans: PlanView[] }>;
  /** Who sits at the council's table. */
  roster: Resource<RosterView>;
  /** What the reviews taught, the lessons held back first. */
  lessons: Resource<LessonsView>;
  /** Where the project folder is against the integration branch: a folder on another branch meets with settings the settings page no longer shows. */
  tree: Resource<TreeView>;
  /** Whether the page hears the project's changes as they happen. */
  online: boolean;
  /** Ask GitHub again now, rather than when the server's answer gets old. */
  refreshTickets: () => void;
  /** Counts the times a meeting of the project moved: a page that shows one asks again when it changes. */
  meetingMoved: number;
  /** Counts the times a change of the settings moved. */
  settingsMoved: number;
  /** Counts the times putting the project on GitHub (awkit connect) moved. */
  connectMoved: number;
  /** Counts the times the record of model calls moved: a call began or ended. */
  callsMoved: number;
}

const Context = createContext<ProjectData | null>(null);

/** ProjectProvider reads a project, and reads again what its stream says changed. */
export function ProjectProvider({ project, children }: { project: ProjectView; children: ReactNode }) {
  const fresh = useRef(false);
  const status = useResource(() => api.status(project.id), [project.id]);
  const engine = useResource(() => api.engine(project.id), [project.id]);
  const tickets = useResource(() => {
    const askGitHub = fresh.current;
    fresh.current = false;
    return api.tickets(project.id, askGitHub);
  }, [project.id]);
  const events = useResource(() => api.events(project.id), [project.id]);
  const plans = useResource(() => api.plans(project.id), [project.id]);
  const [meetingMoved, setMeetingMoved] = useState(0);
  const [settingsMoved, setSettingsMoved] = useState(0);
  const [connectMoved, setConnectMoved] = useState(0);
  const [callsMoved, setCallsMoved] = useState(0);
  const roster = useResource(() => council.roster(project.id), [project.id]);
  const lessons = useResource(() => api.lessons(project.id), [project.id]);
  const tree = useResource(() => api.tree(project.id), [project.id]);

  const online = useStream(api.streamURL(project.id), (areas: Area[]) => {
    if (areas.includes("status")) status.reload();
    if (areas.includes("engine")) engine.reload();
    if (areas.includes("lessons")) lessons.reload();
    if (areas.includes("events")) events.reload();
    if (areas.includes("plans") || areas.includes("meeting")) plans.reload();
    if (areas.includes("meeting") || areas.includes("plans")) {
      setMeetingMoved((n) => n + 1);
      // A project's first plan writes its roster.
      if (roster.data?.missing) roster.reload();
    }
    if (areas.includes("calls")) setCallsMoved((n) => n + 1);
    if (areas.includes("connect")) {
      setConnectMoved((n) => n + 1);
      tree.reload();
    }
    if (areas.includes("settings")) {
      setSettingsMoved((n) => n + 1);
      // A change of the roster reaches the project folder at its end.
      roster.reload();
      tree.reload();
    }
    // What a run does to a ticket shows in its state, its lanes and events
    // first; the server asks GitHub again once its answer is old.
    if ((["tickets", "status", "events", "engine"] as Area[]).some((a) => areas.includes(a))) tickets.reload();
  });

  const reloadTickets = tickets.reload;
  const refreshTickets = useCallback(() => {
    fresh.current = true;
    reloadTickets();
  }, [reloadTickets]);

  const value = useMemo<ProjectData>(
    () => ({ project, status, engine, tickets, events, plans, roster, lessons, tree, online, refreshTickets, meetingMoved, settingsMoved, connectMoved, callsMoved }),
    [project, status, engine, tickets, events, plans, roster, lessons, tree, online, refreshTickets, meetingMoved, settingsMoved, connectMoved, callsMoved],
  );
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function useProject(): ProjectData {
  const value = useContext(Context);
  if (!value) throw new Error("useProject outside a ProjectProvider");
  return value;
}
