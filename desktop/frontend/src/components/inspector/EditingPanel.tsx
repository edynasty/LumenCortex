import { useEffect, useState } from "react";
import { bridge, onRuntimeEvent } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { editEventOf } from "../../lib/editing-types";
import type { EditEvent, WriteLease } from "../../lib/editing-types";
import { Button } from "../primitives/Button";
import "./runtime-inspector.css";

// EditingPanel shows Core's editing facts for the session: the live edit.committed/edit.conflict
// events (path, both revisions, actor, tool, conflict code/hint/holder), the diff of a selected
// commit, a file's current revision, and the live write leases with their holder and expiry. Core
// does not persist edit events, so the list is what this run observed, not history.
export function EditingPanel({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const [events, setEvents] = useState<EditEvent[]>([]);
  const [leases, setLeases] = useState<WriteLease[]>();
  const [selected, setSelected] = useState("");
  const [diff, setDiff] = useState("");
  const [diffError, setDiffError] = useState("");
  const [path, setPath] = useState("");
  const [revision, setRevision] = useState("");
  const [revisionNote, setRevisionNote] = useState("");
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);

  // Live events: the Desktop forwarder emits runtime:event; edit.* are projected here.
  useEffect(() => {
    return onRuntimeEvent(event => {
      const edit = editEventOf(event);
      if (!edit || (sessionId && edit.sessionId !== sessionId)) return;
      setEvents(current => [...current.slice(-99), edit]);
    });
  }, [sessionId]);

  useEffect(() => {
    let closed = false;
    bridge.writeLeases().then(value => { if (!closed) setLeases(value); }).catch(cause => { if (!closed) setError(String(cause)); });
    return () => { closed = true; };
  }, [refresh]);

  const chosen = events.find(event => keyOf(event) === selected);

  useEffect(() => {
    let closed = false;
    setDiff(""); setDiffError("");
    if (!chosen || chosen.kind !== "edit.committed" || !chosen.path) return;
    bridge.editDiff(chosen.path, chosen.oldRev ?? "", chosen.newRev ?? "")
      .then(value => { if (!closed) setDiff(value); })
      .catch(cause => { if (!closed) setDiffError(String(cause)); });
    return () => { closed = true; };
  }, [chosen?.kind, chosen?.path, chosen?.oldRev, chosen?.newRev]);

  return <section className="ri-evidence" aria-label={labels.editing}>
    <div className="ri-debug-actions"><h3>{labels.editing}</h3><Button size="sm" onClick={() => setRefresh(n => n + 1)}>{labels.runtimeRefresh}</Button></div>
    <p>{labels.editingHint}</p>
    {error && <p className="ri-error" role="alert">{error}</p>}
    <h4>{labels.editingLeases} <span className="tp-pane-count">{leases?.length ?? ""}</span></h4>
    {leases?.length === 0 && <p>{labels.editingLeasesEmpty}</p>}
    {!!leases?.length && <ul className="pd-breakpoints">
      {leases.map(lease => <li key={`${lease.target}:${lease.holder}`}>
        <code>{lease.target}</code>
        <span>{labels.editingLeaseHolder}: {lease.holder}{lease.prefix ? ` · ${labels.editingLeasePrefix}` : ""}</span>
        <small>{labels.editingLeaseExpires}: {new Date(lease.expires).toLocaleTimeString()}</small>
        <Button size="sm" onClick={() => void bridge.releaseWriteLease({ path: lease.target, holder: lease.holder }).then(() => setRefresh(n => n + 1)).catch(cause => setError(String(cause)))}>{labels.editingRelease}</Button>
      </li>)}
    </ul>}
    <div className="ri-filters">
      <label>{labels.editingRevisionLookup}<input value={path} maxLength={4096} onChange={e => setPath(e.target.value)} /></label>
      <Button size="sm" disabled={!path} onClick={() => void bridge.fileRevision(path).then(value => {
        setRevision(value); setRevisionNote(value ? labels.editingRevisionValue : labels.editingRevisionMissing); setError("");
      }).catch(cause => { setError(String(cause)); setRevision(""); })}>{labels.editingRevisionLookup}</Button>
      {revision && <code>{revisionNote}: {revision}</code>}
      {!revision && revisionNote && <span className="tp-pane-muted">{revisionNote}</span>}
    </div>
    <h4>{labels.editingCommit} / {labels.editingConflict} <span className="tp-pane-count">{events.length}</span></h4>
    {!events.length && <p>{labels.editingEmptyEvents}</p>}
    <ol className="pd-breakpoints">{events.map(event => <li key={keyOf(event)}>
      <button type="button" className="pd-row" aria-pressed={keyOf(event) === selected} onClick={() => setSelected(keyOf(event))}>
        <strong>{event.kind === "edit.committed" ? labels.editingCommit : labels.editingConflict}</strong>
        <code>{event.path ?? labels.runtimeUnknown}</code>
        <span>{event.kind === "edit.committed" ? `${event.oldRev ?? "∅"} → ${event.newRev ?? "∅"}` : `${event.code ?? ""} ${event.currentRev ?? event.rev ?? ""}`}</span>
      </button>
      {event.kind === "edit.committed"
        ? <small>{labels.editingActor}: {event.actor ?? "—"} · {labels.editingTool}: {event.tool ?? "—"}{event.created ? ` · ${labels.editingCommit}` : ""}{event.deleted ? " · deleted" : ""}</small>
        : <small>{labels.editingActor}: {event.actor ?? "—"} · {labels.editingTool}: {event.tool ?? "—"} · {labels.editingCode}: {event.code ?? "—"}{event.holder ? ` · ${labels.editingHolder}: ${event.holder}` : ""}{event.hint ? ` · ${labels.editingHintField}: ${event.hint}` : ""}</small>}
    </li>)}</ol>
    {chosen?.kind === "edit.committed" && <div aria-label={labels.editingDiff}>
      <h4>{labels.editingDiff}</h4>
      {diffError && <p role="alert">{labels.editingDiffUnavailable}: {diffError}</p>}
      {diff ? <pre className="pd-value">{diff}</pre> : !diffError && <p>{labels.editingDiffEmpty}</p>}
    </div>}
  </section>;
}

function keyOf(event: EditEvent): string {
  return `${event.kind}:${event.at}:${event.path ?? ""}:${event.newRev ?? event.rev ?? ""}`;
}