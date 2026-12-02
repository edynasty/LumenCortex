/*
 * All Sessions (module-2-agents DESIGN §3) and the home page's sections (§4): the folders, the merge of
 * Core's pages with the live window, filtering, sorting, board columns and the one-line "where it
 * stands". Pure functions over the sessions Core reported; nothing here asks Core for more.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { phaseFolder, sessionPhase, type PhaseFolder, type SessionPhase } from "../../lib/session-phase";
import { kindLabel, sessionCause } from "../../lib/session-status";
import { sessionUI } from "../../lib/session-ui";
import type { Session } from "../../types";

/**
 * The phase folders, everything not archived, and the archive. "unknown" holds sessions in a status
 * this build does not know (HB-UNK-01); its row and board column show only while it holds any.
 */
export type SessionsFolder = "all" | PhaseFolder | "archived";
export type SessionsLayout = "list" | "board";
export type SessionsSort = "updated" | "created" | "title";

export const SESSIONS_FOLDERS: readonly SessionsFolder[] = ["all", "attention", "running", "created", "completed", "unknown", "archived"];
/** The board's columns, most urgent first. */
export const PHASE_FOLDERS: readonly PhaseFolder[] = ["attention", "running", "created", "completed", "unknown"];

/** The live window: the most recent sessions the app's state holds (internal/backend/runtime.go State). */
export const LIVE_WINDOW = 100;

export type SessionEntry = {
  session: Session;
  title: string;
  phase: SessionPhase;
  folder: PhaseFolder;
  archived: boolean;
  parentId?: string;
  /** Child sessions (subagents and execution tasks) Core lists under this one. */
  children: number;
};

/**
 * One entry per id from Core's pages and the live window. A session in both keeps the copy with the
 * newer `updatedAt` (the live one on a tie: it is refreshed by run events). Every write to a session
 * moves its `updated_at`, so a session that changed since the pages were read is in the live window.
 * A read session that the window held earlier and no longer holds, although it would still belong
 * there by time (the window is complete, or the session is newer than the window's oldest), was
 * deleted (DESIGN §3.3). One the window never held (created by another process before the app's state
 * refreshed) stays; one deleted by another process shows until the pages are read again. The result
 * is newest first.
 */
export function mergeSessions(fetched: readonly Session[], live: readonly Session[], seenLive: ReadonlySet<string>, liveMore = false): Session[] {
  const liveIds = new Set(live.map((session) => session.id));
  // The window ends before Core's last session: Core said it has more, or the window is at its row
  // count. A page the Host ended short of its row count is not complete (HB-D13).
  const full = liveMore || live.length >= LIVE_WINDOW;
  const oldest = full ? Math.min(...live.map((session) => time(session.updatedAt))) : 0;
  const deleted = (session: Session) =>
    seenLive.has(session.id) && !liveIds.has(session.id) && (!full || time(session.updatedAt) > oldest);
  const byId = new Map<string, Session>();
  for (const session of fetched) {
    if (deleted(session)) continue;
    const seen = byId.get(session.id);
    // Offset pages can repeat a session pushed down between two reads.
    if (!seen || newer(session, seen)) byId.set(session.id, session);
  }
  for (const session of live) {
    const seen = byId.get(session.id);
    if (!seen || !newer(seen, session)) byId.set(session.id, session);
  }
  return [...byId.values()].sort((a, b) => time(b.updatedAt) - time(a.updatedAt));
}

function newer(a: Session, b: Session): boolean {
  return time(a.updatedAt) > time(b.updatedAt);
}

function time(iso: string): number {
  const value = Date.parse(iso);
  return Number.isNaN(value) ? 0 : value;
}

export function sessionEntries(sessions: readonly Session[], activeRunIds: ReadonlySet<string>): SessionEntry[] {
  const children = new Map<string, number>();
  const parsed = sessions.map((session) => {
    const ui = sessionUI(session);
    if (ui.parentSessionId) children.set(ui.parentSessionId, (children.get(ui.parentSessionId) ?? 0) + 1);
    return { session, ui };
  });
  return parsed.map(({ session, ui }) => {
    const phase = sessionPhase(session.status, activeRunIds.has(session.id));
    return {
      session,
      title: ui.title,
      phase,
      folder: phaseFolder(phase),
      archived: ui.archived,
      parentId: ui.parentSessionId,
      children: children.get(session.id) ?? 0,
    };
  });
}

/**
 * Whether a session is listed in a folder of its own (DESIGN §2–§3.1). Filing comes first: archiving is
 * the user's arrangement, not a status, so an archived session (a child included) is listed, in the
 * archive. Any other child lives under its parent, except one that needs you, which would otherwise be
 * in no list at all. The sidebar's groups (buildSidebarGroups), and through them the Focus Pulse, list
 * by this same rule.
 */
export function listedAtTop(parentId: string | undefined, folder: PhaseFolder, archived: boolean): boolean {
  return !parentId || archived || folder === "attention";
}

/** Which folder an entry is listed in. A listed child that needs you is in "Needs you" only, never in All. */
export function inFolder(entry: SessionEntry, folder: SessionsFolder): boolean {
  if (!listedAtTop(entry.parentId, entry.folder, entry.archived)) return false;
  if (entry.archived) return folder === "archived";
  if (entry.parentId) return folder === "attention";
  return folder === "all" || entry.folder === folder;
}

export function folderCounts(entries: readonly SessionEntry[]): Record<SessionsFolder, number> {
  const counts: Record<SessionsFolder, number> = { all: 0, attention: 0, running: 0, created: 0, completed: 0, unknown: 0, archived: 0 };
  for (const entry of entries) {
    for (const folder of SESSIONS_FOLDERS) if (inFolder(entry, folder)) counts[folder] += 1;
  }
  return counts;
}

/** A case-insensitive substring of the title or the goal. */
export function matchesQuery(entry: SessionEntry, query: string): boolean {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return true;
  return entry.title.toLocaleLowerCase().includes(needle) || entry.session.goal.toLocaleLowerCase().includes(needle);
}

export function sortEntries(entries: readonly SessionEntry[], sort: SessionsSort, locale: string): SessionEntry[] {
  const sorted = [...entries];
  if (sort === "title") {
    const collator = new Intl.Collator(locale, { sensitivity: "base", numeric: true });
    sorted.sort((a, b) => collator.compare(a.title, b.title) || time(b.session.updatedAt) - time(a.session.updatedAt));
  } else {
    const key = sort === "created" ? "createdAt" : "updatedAt";
    sorted.sort((a, b) => time(b.session[key]) - time(a.session[key]));
  }
  return sorted;
}

/** The entries of a folder that match the query, in the chosen order. */
export function visibleEntries(entries: readonly SessionEntry[], folder: SessionsFolder, query: string, sort: SessionsSort, locale: string): SessionEntry[] {
  return sortEntries(entries.filter((entry) => inFolder(entry, folder) && matchesQuery(entry, query)), sort, locale);
}

/** A phase folder is one column; All and the archive are every phase folder. */
export function boardColumns(folder: SessionsFolder): PhaseFolder[] {
  return folder === "all" || folder === "archived" ? [...PHASE_FOLDERS] : [folder];
}

/** Rows the home page shows of each section (DESIGN §4). */
export const HOME_NEEDS_YOU_ROWS = 3;
export const HOME_CONTINUE_ROWS = 4;

export type HomeEntries = {
  /** The most recently active sessions that need you, and how many need you in all. */
  needsYou: SessionEntry[];
  needsYouCount: number;
  /** The most recently active other sessions, running ones included. */
  resume: SessionEntry[];
};

/**
 * The home page's two sections (DESIGN §4): what needs you, in the inbox's order (needsYouEntries), so
 * home, the Focus Pulse and its inbox never disagree on what comes first (CP-F12); and what to pick up
 * again (the rest of "All"), most recently active first.
 */
export function homeSections(entries: readonly SessionEntry[]): HomeEntries {
  const recent = sortEntries(entries, "updated", "");
  const needsYou = needsYouEntries(entries);
  const resume = recent.filter((entry) => inFolder(entry, "all") && entry.folder !== "attention");
  return { needsYou: needsYou.slice(0, HOME_NEEDS_YOU_ROWS), needsYouCount: needsYou.length, resume: resume.slice(0, HOME_CONTINUE_ROWS) };
}

const NEEDS_YOU_ORDER: readonly SessionPhase[] = ["gate", "failed", "interrupted"];

/** Where a phase that needs you comes in every "Needs you" list: waiting for approval, failed, interrupted. */
export function needsYouRank(phase: SessionPhase): number {
  return NEEDS_YOU_ORDER.indexOf(phase);
}

/**
 * Everything that needs you, in the Focus Pulse's order (DESIGN §5): waiting for approval, failed,
 * interrupted; within one, the most recently active first. The inbox lists these in full.
 */
export function needsYouEntries(entries: readonly SessionEntry[]): SessionEntry[] {
  return sortEntries(entries.filter((entry) => inFolder(entry, "attention")), "updated", "")
    .sort((a, b) => needsYouRank(a.phase) - needsYouRank(b.phase));
}

const MARKUP = /^\s*(?:#{1,6}\s+|>\s*|[-*+]\s+|\d+[.)]\s+)+/;

/** The first non-empty line of Markdown, as text. */
export function firstLine(text: string | undefined): string {
  const line = (text ?? "").split("\n").find((item) => item.trim()) ?? "";
  return line.replace(MARKUP, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/[*_`~]+/g, "").trim();
}

/**
 * Where the session stands, in one line, from what the session already carries (DESIGN §3.6): the
 * cause of a stop, the start of the final answer, the goal of one not started. Running ones show
 * nothing more than their status.
 */
export function situation(entry: SessionEntry, labels: AppCopy): string {
  const { session, phase } = entry;
  if (entry.folder === "attention") {
    const cause = sessionCause(session);
    if (!cause) return "";
    // Core's row records the cause's kind, not its text.
    return kindLabel(labels, cause.kind);
  }
  if (phase === "completed") return firstLine(session.final);
  if (phase === "created") {
    const goal = firstLine(session.goal);
    return goal === entry.title ? "" : goal;
  }
  return "";
}
