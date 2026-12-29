import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { formatRelative } from "../../lib/relative-time";
import { sessionRuntime } from "../../lib/session-runtime";
import { PHASE_HINT, type SessionPhase } from "../../lib/session-phase";
import { phaseLabel } from "../../app/presentation-model";
import { isExternal, harnessName } from "../../app/hooks/useHarness";
import type { HarnessDescriptor, Session } from "../../types";
import { situation, type SessionEntry } from "./sessions-model";

/** One session as a row or a card draws it: every string already in the interface language. */
export type SessionRowView = {
  id: string;
  session: Session;
  title: string;
  phase: SessionPhase;
  status: string;
  /** The status text's colour class (the words carry the meaning; the colour only repeats it). */
  hint: string;
  situation: string;
  /** "In <parent>" for a child session listed because it needs you. */
  parent: string;
  children: string;
  agent: string;
  model: string;
  runtime: { kind: "local" | "worktree" | "unknown"; label: string };
  time: string;
};

type Context = {
  workspace: string;
  labels: AppCopy;
  locale: Locale;
  now: number;
  titles: ReadonlyMap<string, string>;
  harnesses?: HarnessDescriptor[];
  agentLabel: (id: string | undefined) => string;
};

export function sessionRowView(entry: SessionEntry, context: Context): SessionRowView {
  const { session } = entry;
  const { labels } = context;
  const runtime = sessionRuntime(session, context.workspace);
  const parentTitle = entry.parentId ? context.titles.get(entry.parentId) : undefined;
  return {
    id: session.id,
    session,
    title: entry.title,
    phase: entry.phase,
    status: phaseLabel(labels, entry.phase, session.status),
    hint: PHASE_HINT[entry.phase],
    situation: situation(entry, labels),
    parent: parentTitle ? labels.sessionsInParent(parentTitle) : "",
    children: entry.children > 0 ? labels.sessionsChildren(entry.children) : "",
    agent: isExternal(session) ? harnessName(session.harness!, context.harnesses) : context.agentLabel(session.agent),
    model: isExternal(session) ? "" : session.model ?? "",
    runtime: runtime.kind === "worktree"
      ? { kind: "worktree", label: runtime.branch || labels.worktreeRuntime }
      : runtime.kind === "local"
        ? { kind: "local", label: labels.localRuntime }
        : { kind: "unknown", label: labels.runtimeUnknown },
    time: formatRelative(session.updatedAt, context.now, context.locale),
  };
}
