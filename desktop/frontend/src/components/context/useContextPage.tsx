/*
 * The Threads & files page: the threads, the files they refer to, their notes, and how all of it hangs
 * together. One derivation (contextGraph) feeds the lists, the graph and the detail, from what Core
 * recorded: the workspace's sessions and each thread's Task State. The Task States of the most recent
 * threads are read while the page is in front; leaving it cancels the read.
 */
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { isExternal } from "../../app/hooks/useHarness";
import { bridge } from "../../lib/bridge";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { formatRelative } from "../../lib/relative-time";
import { sessionUI } from "../../lib/session-ui";
import type { Session, TaskStateInfo } from "../../types";
import { RegionBanner } from "../primitives/ContributionBoundary";
import { EmptyState } from "../primitives/EmptyState";
import { FilterRow } from "../primitives/FilterRow";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { PathLabel } from "../primitives/PathLabel";
import { FileDetail, ThreadDetail } from "./ContextDetail";
import { ContextGraphView } from "./ContextGraphView";
import { boundThreads, contextGraph, CONTEXT_THREAD_BOUND, fileOf, type ContextView } from "./context-page-types";
import { useContextNotes } from "./useContextNotes";
import "./context.css";

type Input = {
  enabled: boolean;
  workspace: string;
  sessions: Session[];
  labels: AppCopy;
  locale: Locale;
  onOpenThread: (sessionId: string) => void;
  onError: (message: string) => void;
};

/** A row of the list; it stands for the thread or the file it shows beside the list. */
type Row = { key: string; item: string; icon: IconName; title: ReactNode; tip?: string; sub: ReactNode; end?: string };

export function useContextPage({ enabled, sessions, labels, locale, onOpenThread, onError }: Input): ReactNode {
  const [view, setView] = useState<ContextView>("threads");
  const [query, setQuery] = useState("");
  const [picked, setPicked] = useState<string | null>(null);
  const [states, setStates] = useState<Record<string, TaskStateInfo>>({});
  const [reading, setReading] = useState(false);
  const [failed, setFailed] = useState(0);
  const [retry, setRetry] = useState(0);
  const statesRef = useRef(states);

  const threads = useMemo(() => boundThreads(sessions.filter((session) => !isExternal(session))), [sessions]);
  // Read again only when the bound itself moves (a thread updates, appears or scrolls out).
  const revision = useMemo(() => threads.map((s) => `${s.id}:${s.updatedAt}`).join("|"), [threads]);

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    const ids = threads.map((session) => session.id);
    setReading(ids.length > 0);
    setFailed(0);
    void Promise.all(ids.map((id) => bridge.taskState(id).catch(() => null))).then((rows) => {
      if (cancelled) return;
      const next = { ...statesRef.current };
      rows.forEach((row, index) => {
        if (row) next[ids[index]] = row;
        else delete next[ids[index]];
      });
      statesRef.current = next;
      setStates(next);
      setReading(false);
      setFailed(rows.filter((row) => row === null).length);
    });
    return () => {
      cancelled = true;
      setReading(false);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- read again for another bound or on request only
  }, [enabled, revision, retry]);

  const graph = useMemo(() => contextGraph(threads, new Map(Object.entries(states))), [threads, states]);
  const byId = useMemo(() => new Map(sessions.map((session) => [session.id, session])), [sessions]);
  const { freshnessFor, rows: notes } = useContextNotes({ enabled, view, states, threads, selectedThread: picked && !fileOf(picked) ? picked : null });

  if (!enabled) return null;
  if (threads.length === 0) {
    return (
      <section className="page context-page" aria-label={labels.contextPage}>
        <EmptyState icon={<Icon name="context" size={22} />} title={labels.contextEmptyTitle} body={labels.contextEmptyBody} />
      </section>
    );
  }

  const now = Date.now();
  const words = query.trim().toLowerCase();
  const found = (...texts: string[]) => !words || texts.some((text) => text.toLowerCase().includes(words));

  const lists: Record<Exclude<ContextView, "graph">, Row[]> = { threads: [], files: [], notes: [] };
  for (const node of graph.nodes) {
    if (node.kind === "thread") {
      const refs = states[node.sessionId]?.state.references?.length ?? 0;
      if (found(node.title, node.sessionId)) lists.threads.push({
        key: node.id, item: node.id, title: node.title, tip: node.title, icon: node.finished ? "done" : node.pinned ? "pin" : "discussion",
        sub: [node.finished && labels.taskResolutionDone, refs > 0 && labels.contextReferenceCount(refs)].filter(Boolean).join(" · "),
        end: formatRelative(byId.get(node.sessionId)!.updatedAt, now, locale),
      });
    } else if (found(node.path)) lists.files.push({
      key: node.id, item: node.id, icon: "file", title: <PathLabel path={node.path} />,
      sub: `${labels.contextCiteCount(graph.edges.filter((edge) => edge.to === node.id).length)}${node.suggestedOnly ? ` · ${labels.contextSuggested}` : ""}`,
    });
  }
  for (const note of notes) {
    if (found(note.text, note.title)) lists.notes.push({
      key: note.id, item: note.sessionId, icon: note.by === "user" ? "human" : "note", title: note.text, tip: note.text,
      sub: (
        <>
          <span>{[note.by === "user" ? labels.taskNoteByUser : labels.taskNoteByAgent, note.title, note.cites > 0 && labels.contextNoteCites(note.cites)].filter(Boolean).join(" · ")}</span>
          {note.stale && <span className="context-stale">{labels.contextNoteStale}</span>}
        </>
      ),
    });
  }

  const rows = view === "graph" ? [] : lists[view];
  const selectedFile = fileOf(picked);
  const selectedThread = picked && !selectedFile ? byId.get(picked) : undefined;

  // Forget removes the note through Core as the user; the returned state replaces the held one.
  const forgetNote = async (sessionId: string, noteId: string) => {
    try {
      const updated = await bridge.editTaskNote(sessionId, { id: noteId, remove: true });
      const next = { ...statesRef.current, [sessionId]: updated };
      statesRef.current = next;
      setStates(next);
    } catch {
      onError(labels.contextNoteForgetError);
    }
  };

  return (
    <section className="page context-page" aria-label={labels.contextPage}>
      <div className="page-tools">
        <FilterRow<ContextView>
          label={labels.contextLensLabel}
          value={view}
          onChange={setView}
          filters={[
            { value: "threads", label: labels.contextFilterThreads, count: threads.length },
            { value: "files", label: labels.contextFilterFiles, count: graph.nodes.length - threads.length },
            { value: "notes", label: labels.contextFilterNotes, count: notes.length },
            { value: "graph", label: labels.contextLensGraph },
          ]}
        />
        {view !== "graph" && (
          <div className="page-tools-end">
            <label className="search-field page-search">
              <Icon name="search" size={13} />
              <input type="search" value={query} placeholder={labels.contextSearchLabel} aria-label={labels.contextSearchLabel} onChange={(event) => setQuery(event.target.value)} />
            </label>
          </div>
        )}
      </div>
      {failed > 0 && <RegionBanner text={labels.contextStatePartialError(failed)} retry={{ label: labels.retry, run: () => setRetry((value) => value + 1) }} />}
      <div className={`page-split${view === "graph" ? " is-graph" : ""}`} aria-busy={reading}>
        <div className="page-list">
          {view === "graph" ? <ContextGraphView graph={graph} labels={labels} selected={picked} onSelect={setPicked} /> : (
            <GlideList role="list" aria-label={labels.contextPage} row=".context-row" current=".context-row.is-current">
              {rows.map((row) => (
                <div key={row.key} role="listitem">
                  <button
                    type="button" className={`context-row${picked === row.item ? " is-current" : ""}`} title={row.tip} data-mark-key={row.key}
                    aria-current={picked === row.item ? "true" : undefined} onClick={() => setPicked(row.item)}
                  >
                    <Icon name={row.icon} size={15} />
                    <span className="context-row-text">
                      <span className="context-row-title">{row.title}</span>
                      {row.sub && <span className="context-row-sub">{row.sub}</span>}
                    </span>
                    {row.end && <span className="context-row-end">{row.end}</span>}
                  </button>
                </div>
              ))}
            </GlideList>
          )}
          {view !== "graph" && rows.length === 0 && !reading && <p className="context-none">{labels.contextNoResults}</p>}
          {threads.length === CONTEXT_THREAD_BOUND && <p className="context-none">{labels.contextBoundNote(CONTEXT_THREAD_BOUND)}</p>}
        </div>
        <div className="page-body context-detail">
          {selectedThread ? (
            <ThreadDetail
              session={selectedThread}
              state={states[selectedThread.id]}
              freshness={freshnessFor(selectedThread.id)}
              threadTitle={(sessionId) => {
                const session = byId.get(sessionId);
                return session && sessionUI(session).title;
              }}
              labels={labels}
              locale={locale}
              now={now}
              onOpenThread={onOpenThread}
              onSelectItem={setPicked}
              onForgetNote={(noteId) => forgetNote(selectedThread.id, noteId)}
            />
          ) : selectedFile ? (
            <FileDetail path={selectedFile} graph={graph} labels={labels} sessions={sessions} onSelectItem={setPicked} />
          ) : (
            <EmptyState icon={<Icon name="context" size={20} />} title={labels.contextSelectHint} />
          )}
        </div>
      </div>
    </section>
  );
}
