/*
 * What is chosen on the Threads & files page: a thread with what it refers to and its notes, or a file
 * with the threads that refer to it. Every row is one Core recorded in a Task State.
 */
import type { ReactNode } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { formatRelative } from "../../lib/relative-time";
import { sessionUI } from "../../lib/session-ui";
import type { Session, TaskStateInfo } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { PathLabel } from "../primitives/PathLabel";
import { citingThreads, fileItem, type ContextGraph, type NoteFreshness } from "./context-page-types";
import { NoteSection } from "./ContextNotes";

function ReferenceRow({ labels, thread = false, target, state, by, note, onSelect }: {
  labels: AppCopy;
  /** The target is a thread, not a file. */
  thread?: boolean;
  target: ReactNode;
  state?: string;
  by?: string;
  note?: string;
  onSelect?: () => void;
}) {
  // Included is what a reference is; the other two say so.
  const word = state === "included" ? "" : state === "suggested" ? labels.contextSuggested : state === "excluded" ? labels.contextExcluded : state ?? "";
  const who = by === "user" ? labels.contextByUser : by === "agent" ? labels.contextByAgent : by ?? "";
  const body = (
    <>
      <Icon name={thread ? "discussion" : "file"} size={13} />
      <span className="cite-target">{target}</span>
      {note && <span className="cite-note" title={note}>{note}</span>}
      <span className="cite-meta">{[word, who].filter(Boolean).join(" · ")}</span>
    </>
  );
  return (
    <li className={state === "excluded" ? "is-excluded" : undefined}>
      {onSelect ? <button type="button" className="cite-row" onClick={onSelect}>{body}</button> : <div className="cite-row">{body}</div>}
    </li>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="context-section">
      <h3>{title}</h3>
      {children}
    </section>
  );
}

export function ThreadDetail({ session, state, freshness, threadTitle, labels, locale, now, onOpenThread, onSelectItem, onForgetNote }: {
  session: Session;
  /** Title of a referenced thread the page holds; undefined when it is outside the bound. */
  threadTitle: (sessionId: string) => string | undefined;
  state?: TaskStateInfo;
  /** Core's read_thread freshness for this Task State version; undefined when unknown. */
  freshness?: NoteFreshness;
  labels: AppCopy;
  locale: Locale;
  now: number;
  onOpenThread: (sessionId: string) => void;
  onSelectItem: (id: string) => void;
  onForgetNote: (noteId: string) => Promise<void>;
}) {
  const resolution = state?.state.resolution?.state;
  const references = state?.state.references ?? [];
  return (
    <article key={session.id} className="context-article">
      <header>
        <h2>{sessionUI(session).title}</h2>
        <Button size="sm" onClick={() => onOpenThread(session.id)}>{labels.contextOpenThread}</Button>
      </header>
      <p className="context-meta">
        {[
          resolution && (resolution === "done" ? labels.taskResolutionDone : resolution === "dropped" ? labels.taskResolutionDropped : labels.taskResolutionOpen),
          formatRelative(session.updatedAt, now, locale),
        ].filter(Boolean).join(" · ")}
        <span className="mono">{session.id}</span>
      </p>
      {state?.state.brief && <p className="context-brief">{state.state.brief}</p>}
      <Section title={labels.contextReferences}>
        {references.length === 0 ? <p className="context-quiet">{labels.contextNoReferences}</p> : (
          <ul>
            {references.map((ref) => {
              const target = ref.targetWithheld ? undefined : ref.target;
              const title = target && ref.kind !== "path" ? threadTitle(target) : undefined;
              return (
                <ReferenceRow
                  key={ref.id} labels={labels} thread={ref.kind !== "path"} state={ref.state} by={ref.by} note={ref.note}
                  target={!target ? labels.taskReferenceWithheld : ref.kind === "path" ? <PathLabel path={target} /> : title ?? <span className="mono">{target}</span>}
                  onSelect={target && ref.kind === "path" ? () => onSelectItem(fileItem(target)) : target && title !== undefined ? () => onSelectItem(target) : undefined}
                />
              );
            })}
          </ul>
        )}
      </Section>
      <Section title={labels.taskNotes}>
        <NoteSection notes={state?.state.notes ?? []} freshness={freshness} labels={labels} onSelectItem={onSelectItem} onForgetNote={onForgetNote} />
      </Section>
    </article>
  );
}

/** A file is nothing Core stores: what there is to say of it is which threads refer to it, and how. */
export function FileDetail({ path, graph, labels, sessions, onSelectItem }: {
  path: string;
  graph: ContextGraph;
  labels: AppCopy;
  sessions: Session[];
  onSelectItem: (id: string) => void;
}) {
  const citing = citingThreads(graph, fileItem(path));
  const byId = new Map(sessions.map((session) => [session.id, session]));
  return (
    <article key={path} className="context-article">
      <header><h2><PathLabel path={path} /></h2></header>
      <Section title={labels.contextCitedBy}>
        {citing.length === 0 ? <p className="context-quiet">{labels.contextNotCited}</p> : (
          <ul>
            {citing.map((edge) => {
              const session = byId.get(edge.from);
              return (
                <ReferenceRow
                  key={edge.id} labels={labels} thread state={edge.kind === "includes" ? "included" : "suggested"} by={edge.by} note={edge.note}
                  target={session ? sessionUI(session).title : edge.from}
                  onSelect={() => onSelectItem(edge.from)}
                />
              );
            })}
          </ul>
        )}
      </Section>
    </article>
  );
}
