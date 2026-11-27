import { useEffect, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { bridge } from "../../lib/bridge";
import type { RuntimeEvent, RuntimeEventDetails, SubagentNode } from "../../types";
import { Button } from "../primitives/Button";
import { useExecutionInspector } from "./useExecutionInspector";
import { InspectorArtifact } from "./InspectorArtifact";
import { AgentDebuggerControls } from "./AgentDebuggerControls";
import { ProgramDebugPanel } from "./ProgramDebugPanel";
import { KernelPanel } from "./KernelPanel";
import { EditingPanel } from "./EditingPanel";
import { AgentHubPanel } from "./AgentHubPanel";
import { ContextEvidencePanel } from "./ContextEvidencePanel";
import { ResourceInspector } from "./ResourceInspector";
import "./runtime-inspector.css";

function WorkerBranch({ node, selected, onSelect, labels }: {
  node: SubagentNode; selected: string; onSelect: (id: string) => void; labels: AppCopy;
}) {
  return <li>
    <button className="ri-worker" aria-pressed={selected === node.sessionId} onClick={() => onSelect(node.sessionId)}>
      <strong>{node.withdrawn ? labels.notebookWithdrawn : node.agent || node.goal || node.sessionId}</strong>
      <span>{node.status}</span>
      <span>{node.modelRef || labels.runtimeUnknown}</span>
      <span>{labels.runtimeUsage}: {node.usage?.totalTokens ?? labels.runtimeUnknown}</span>
    </button>
    {Boolean(node.children?.length) && <ul>{node.children?.map(child => <WorkerBranch key={child.sessionId} node={child} selected={selected} onSelect={onSelect} labels={labels} />)}</ul>}
  </li>;
}

export function RuntimeInspectorWorkspace({ sessionId, labels, onOpenSession }: {
  sessionId: string; labels: AppCopy; onOpenSession: (id: string) => void;
}) {
  const [selectedSession, setSelectedSession] = useState(sessionId);
  const [selectedId, setSelectedId] = useState("");
  const [draft, setDraft] = useState({ search: "", type: "", runId: "", taskId: "" });
  const [filters, setFilters] = useState(draft);
  const view = useExecutionInspector(sessionId, selectedSession, filters);
  const selected = view.events.find(event => (event.id ?? String(event.seq)) === selectedId);
  const elapsed = view.snapshot ? Math.max(0, Math.floor((Date.parse(view.snapshot.active ? view.snapshot.capturedAt : view.snapshot.session.updatedAt) - Date.parse(view.snapshot.session.createdAt)) / 1000)) : undefined;

  return <section className="ri-workspace" aria-label={labels.runtimeInspector}>
    <header className="ri-header">
      <h2>{labels.runtimeInspector}</h2>
      <label><input type="checkbox" checked={view.live} onChange={event => view.setLive(event.target.checked)} />{labels.runtimeLive}</label>
      <Button size="sm" onClick={view.refresh}>{labels.runtimeRefresh}</Button>
      <Button size="sm" onClick={() => onOpenSession(selectedSession)}>{labels.runtimeOpenThread}</Button>
    </header>
    <form className="ri-filters" onSubmit={event => { event.preventDefault(); setSelectedId(""); setFilters({ ...draft }); }}>
      {(["search", "type", "runId", "taskId"] as const).map(key => <label key={key}>
        <span>{{ search: labels.runtimeSearch, type: labels.runtimeType, runId: labels.runtimeRun, taskId: labels.runtimeTask }[key]}</span>
        <input value={draft[key]} maxLength={key === "search" ? 256 : 128} onChange={event => setDraft(current => ({ ...current, [key]: event.target.value }))} />
      </label>)}
      <Button type="submit" size="sm">{labels.runtimeSearch}</Button>
    </form>
    {view.error && <div className="ri-error" role="alert"><strong>{labels.runtimeUnavailable}</strong><pre>{view.error}</pre></div>}
    {view.loading && <p role="status">{labels.runtimeLoading}</p>}
    {Boolean(view.page?.prunedThrough) && <p className="ri-notice">{labels.runtimePruned}</p>}
    {view.trimmed && <p className="ri-notice">{labels.runtimeBounded}</p>}
    <div className="ri-columns">
      <nav className="ri-tree" aria-label={labels.runtimeTree}>
        <h3>{labels.runtimeTree}</h3>
        <ul>{view.tree && <WorkerBranch node={view.tree.root} selected={selectedSession} onSelect={id => { setSelectedSession(id); setSelectedId(""); }} labels={labels} />}</ul>
        {view.snapshot && <dl>
          <dt>{labels.runtimeSession}</dt><dd>{selectedSession}</dd>
          <dt>{labels.runtimeRun}</dt><dd>{view.snapshot.runId || labels.runtimeUnknown}</dd>
          <dt>{labels.runtimeDuration}</dt><dd>{elapsed ?? labels.runtimeUnknown} s</dd>
          <dt>{labels.runtimeUsage}</dt><dd>{view.snapshot.session.usage?.totalTokens ?? labels.runtimeUnknown}</dd>
        </dl>}
      </nav>
      <section className="ri-timeline" aria-label={labels.runtimeTimeline}>
        <h3>{labels.runtimeTimeline} <span>{view.events.length}</span></h3>
        {!view.loading && !view.error && !view.events.length && <p>{labels.runtimeEmpty}</p>}
        <ol>{view.events.map(event => {
          const id = event.id ?? String(event.seq);
          return <li key={id}><button aria-pressed={id === selectedId} onClick={() => setSelectedId(id)}>
            <time dateTime={event.at}>{new Date(event.at).toLocaleTimeString()}</time>
            <strong>{event.type}</strong>
            <span>{String(event.data?.name ?? event.phase ?? "")}</span>
            <small>{event.reliability} {event.sequence ? `#${event.sequence}` : ""}</small>
          </button></li>;
        })}</ol>
        {view.page?.hasMore && <Button size="sm" disabled={Boolean(view.error) || view.loading} onClick={view.more}>{labels.runtimeMore}</Button>}
      </section>
      <section className="ri-details" aria-label={labels.runtimeDetails}>
        <h3>{labels.runtimeDetails}</h3>
        {selected ? <EventDetails key={selected.id ?? selected.seq} event={selected} labels={labels} /> : <p>{labels.runtimeChooseEvent}</p>}
      </section>
    </div>
    <ContextEvidencePanel key={`evidence:${selectedSession}`} sessionId={selectedSession} labels={labels} />
    <ResourceInspector key={`resources:${selectedSession}`} sessionId={selectedSession} labels={labels} />
    <section className="ri-output" aria-label={labels.runtimeOutput}>
      <h3>{labels.runtimeOutput}</h3><p>{labels.runtimeOutputHint}</p>
      <pre>{view.output.map(event => `[${event.type}] ${String(event.data?.chunk ?? event.data?.text ?? JSON.stringify(event.data))}`).join("\n")}</pre>
    </section>
    <AgentHubPanel key={`hub:${sessionId}`} sessionId={sessionId} labels={labels} onSelect={id => { setSelectedSession(id); setSelectedId(""); }} onOpenSession={onOpenSession} />
    <AgentDebuggerControls key={selectedSession} sessionId={selectedSession} labels={labels} />
    <ProgramDebugPanel key={`program:${selectedSession}`} sessionId={selectedSession} labels={labels} />
    <KernelPanel key={`kernels:${selectedSession}`} sessionId={selectedSession} labels={labels} />
    <EditingPanel key={`editing:${selectedSession}`} sessionId={selectedSession} labels={labels} />
  </section>;
}

function EventDetails({ event, labels }: { event: RuntimeEvent; labels: AppCopy }) {
  const [detail, setDetail] = useState<RuntimeEventDetails>();
  const [error, setError] = useState("");
  useEffect(() => {
    let disposed = false;
    setDetail(undefined); setError("");
    if (event.id && event.sessionId && event.cursor) {
      bridge.runtimeEventDetails(event.sessionId, event.id).then(value => { if (!disposed) setDetail(value); }).catch(cause => { if (!disposed) setError(String(cause)); });
    }
    return () => { disposed = true; };
  }, [event.id, event.sessionId, event.cursor]);
  return <>
    <dl>{Object.entries(event).filter(([key]) => key !== "data").map(([key, value]) => <div key={key}><dt>{key}</dt><dd>{String(value)}</dd></div>)}</dl>
    <pre>{JSON.stringify(event.data, null, 2)}</pre>
    {error && <p role="alert">{labels.runtimeUnavailable} {error}</p>}
    {detail && <><p>{detail.contentStatus}</p><pre>{JSON.stringify({ arguments: detail.arguments, result: detail.result }, null, 2)}</pre></>}
    {event.sessionId && typeof event.data?.artifactId === "string" && <InspectorArtifact
      key={`${event.sessionId}:${event.data.artifactId}`} sessionId={event.sessionId} artifactId={event.data.artifactId}
      evalSessionId={typeof event.data.evalSessionId === "string" ? event.data.evalSessionId : undefined} labels={labels} />}
    <p>{labels.runtimeMetadata}</p>
  </>;
}
