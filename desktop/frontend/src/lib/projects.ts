/*
 * The projects the window lists and their threads, the way the sidebar shows them. Pure: what is read,
 * and when, is app/hooks/useProjects.ts.
 */
import { listedAtTop } from "../components/sessions/sessions-model";
import type { ProjectState, RunStep, Session } from "../types";
import { phaseFolder, sessionPhase, type SessionPhase } from "./session-phase";
import { sessionUI } from "./session-ui";

export type ListedThread = {
  /** The project it belongs to. */
  path: string;
  session: Session;
  title: string;
  phase: SessionPhase;
  pinned: boolean;
  /** The step its run is on. */
  step?: RunStep;
  /** Its run ended while nobody looked. */
  unseen: boolean;
  /** The title of its parent: a child is listed only while it needs the user. */
  parent?: string;
};

export type ListedProject = {
  path: string;
  name: string;
  /** The folder it lies in, when another listed project has the same name. */
  within?: string;
  /** Holds the conversations that belong to no project. */
  loose: boolean;
  /** The one the window has open. */
  open: boolean;
  missing: boolean;
  loaded: boolean;
  /** Why its threads cannot be read. */
  error: string;
  /** The latest to have moved first, without the pinned ones. */
  threads: ListedThread[];
  pinned: ListedThread[];
};

export function basename(path: string): string {
  return segments(path).pop() || path;
}

const segments = (path: string) => path.replace(/\\/g, "/").split("/").filter(Boolean);

/** Where a conversation runs, as the window names it. */
export type Place = {
  path: string;
  name: string;
  /** It belongs to no project. */
  loose: boolean;
};

/** `path` as a place; the folder of the conversations without a project is called `looseName`. */
export function placeOf(path: string, loosePath: string, looseName: string): Place {
  const loose = path !== "" && path === loosePath;
  return { path, name: loose ? looseName : basename(path), loose };
}

/** Each project's name, with the folder it lies in when the name alone would not tell it apart. */
export function projectNames(paths: readonly string[]): Map<string, { name: string; within?: string }> {
  const count = new Map<string, number>();
  for (const path of paths) count.set(basename(path), (count.get(basename(path)) ?? 0) + 1);
  return new Map(paths.map((path) => {
    const name = basename(path);
    return [path, count.get(name)! > 1 ? { name, within: segments(path).at(-2) } : { name }];
  }));
}

/** The order the user keeps the projects in. Opening one never moves it; one that is new comes first. */
export function settleOrder(order: readonly string[], recent: readonly string[]): string[] {
  return [...recent.filter((path) => !order.includes(path)), ...order.filter((path) => recent.includes(path))];
}

/** `path` taken out and put before the project that stands at `before`, or last without one. */
export function moveProject(order: readonly string[], path: string, before: string | undefined): string[] {
  if (path === before) return [...order];
  const rest = order.filter((item) => item !== path);
  const at = before === undefined ? -1 : rest.indexOf(before);
  return at < 0 ? [...rest, path] : [...rest.slice(0, at), path, ...rest.slice(at)];
}

type Source = Pick<ProjectState, "doing" | "unseen"> & { sessions: readonly Session[]; activeRunIds: ReadonlySet<string> };

/** The threads a project lists, in the order Core gave them. */
export function listThreads(path: string, { sessions, activeRunIds, doing, unseen }: Source): ListedThread[] {
  const titles = new Map(sessions.map((session) => [session.id, sessionUI(session).title]));
  const listed: ListedThread[] = [];
  for (const session of sessions) {
    const ui = sessionUI(session);
    const phase = sessionPhase(session.status, activeRunIds.has(session.id));
    if (ui.archived || !listedAtTop(ui.parentSessionId, phaseFolder(phase), false)) continue;
    const parent = ui.parentSessionId ? titles.get(ui.parentSessionId) : undefined;
    listed.push({
      path, session, title: ui.title, phase, pinned: ui.pinned, unseen: unseen?.includes(session.id) ?? false,
      ...(phase === "running" && doing?.[session.id] ? { step: doing[session.id] } : {}),
      ...(parent ? { parent } : {}),
    });
  }
  return listed;
}

/** When a thread last moved, for the order it is listed in. */
export type Position = { at: number; live: boolean };

/**
 * A run writes its thread at every step, so a thread keeps the place its run started with: two that run
 * at once would trade places under the pointer otherwise.
 */
export function settlePositions(before: ReadonlyMap<string, Position>, threads: readonly ListedThread[]): Map<string, Position> {
  return new Map(threads.map(({ session, phase }) => {
    const live = phase === "running" || phase === "elsewhere";
    const was = before.get(session.id);
    return [session.id, live && was?.live ? was : { at: Date.parse(session.updatedAt) || 0, live }];
  }));
}

export function byPosition(positions: ReadonlyMap<string, Position>) {
  const at = (thread: ListedThread) => positions.get(thread.session.id)?.at ?? 0;
  return (a: ListedThread, b: ListedThread) => at(b) - at(a);
}

/** Threads that stay on the list however old they are. */
export function standsOut({ phase, unseen }: ListedThread): boolean {
  return unseen || phase === "gate" || phase === "running" || phase === "elsewhere";
}

/** The first `limit` threads and, in their places, the later ones that `keep` names. */
export function shortList(threads: readonly ListedThread[], limit: number, keep: (thread: ListedThread) => boolean) {
  const shown = threads.filter((thread, index) => index < limit || keep(thread));
  return { shown, hidden: threads.length - shown.length };
}

/** What a folded project says about the threads in it: the one thing that matters most. */
export type ProjectMark = "gate" | "failed" | "running" | "unseen";

export function projectMark(threads: readonly ListedThread[]): ProjectMark | undefined {
  if (threads.some((thread) => thread.phase === "gate")) return "gate";
  if (threads.some((thread) => thread.unseen && thread.phase === "failed")) return "failed";
  if (threads.some((thread) => thread.phase === "running")) return "running";
  return threads.some((thread) => thread.unseen) ? "unseen" : undefined;
}

export function matchesThread(thread: ListedThread, query: string): boolean {
  return thread.title.toLowerCase().includes(query) || thread.session.goal.toLowerCase().includes(query);
}
