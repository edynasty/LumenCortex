import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import type { RecoveryCurrentEffect, RecoveryDecision, RecoveryObservation, RecoveryReadObservation, RecoverySubject } from "../../types";
import { Button } from "../primitives/Button";
import type { ChildRecoveryLabels } from "./ChildRecoveryPanel";

type ReadResult<T> = { value?: T; pending: boolean; error?: string };

function ReadStatus({ read, labels }: { read: ReadResult<unknown>; labels: ChildRecoveryLabels }) {
  if (read.pending) return <p className="tp-pane-muted" role="status">{labels.loading}</p>;
  if (read.error) return <p className="tp-pane-error" role="alert">{labels.readError}: {read.error}</p>;
  return null;
}

function Observation({ record }: { record: RecoveryObservation }) {
  return (
    <div className="child-recovery-record">
      <code>{record.recordId}</code>
      <time dateTime={record.createdAt}>{record.createdAt}</time>
      <span>{[record.observation, record.decision, record.disposition].filter(Boolean).join(" · ")}</span>
      {record.reason && <span>{record.reason}</span>}
      {record.evidenceDigest && <code>{record.evidenceDigest}</code>}
    </div>
  );
}

function RecoveryPages<T>({ title, empty, labels, getPage, renderItem }: {
  title: string;
  empty: string;
  labels: ChildRecoveryLabels;
  getPage: (cursor: string) => Promise<{ rows: T[]; next?: string }>;
  renderItem: (row: T) => ReactNode;
}) {
  const [read, setRead] = useState<ReadResult<T[]>>({ pending: true });
  const [cursor, setCursor] = useState("");
  const [next, setNext] = useState<string>();
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const page = await getPage(cursor);
        if (cancelled) return;
        setRead((prior) => ({ value: cursor ? [...(prior.value ?? []), ...page.rows] : page.rows, pending: false }));
        setNext(page.next);
      } catch (error) {
        if (!cancelled) setRead((prior) => ({ ...prior, pending: false, error: String(error) }));
      }
    })();
    return () => { cancelled = true; };
    // ChildRecoveryEvidence keys these pages by the subject, so getPage only changes with a remount.
  }, [cursor]);
  return (
    <section className="child-recovery-group" aria-label={title}>
      <h5>{title}</h5>
      {read.value?.length ? <ul className="child-recovery-list">{read.value.map(renderItem)}</ul>
        : read.value && <p className="tp-pane-muted">{empty}</p>}
      <ReadStatus read={read} labels={labels} />
      {next && !read.error && (
        <Button size="sm" disabled={read.pending} onClick={() => {
          setRead((prior) => ({ ...prior, pending: true }));
          setCursor(next);
        }}>{labels.more}</Button>
      )}
    </section>
  );
}

function RecoveryLookup<T>({ title, fields, labels, lookup, renderValue }: {
  title: string;
  fields: [string, string];
  labels: ChildRecoveryLabels;
  lookup: (first: string, second: string) => Promise<T>;
  renderValue: (value: T) => ReactNode;
}) {
  const [read, setRead] = useState<ReadResult<T>>({ pending: false });
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (read.pending) return;
    const [first, second] = new FormData(event.currentTarget).values();
    if (typeof first !== "string" || typeof second !== "string" || !first.trim() || !second.trim()) return;
    setRead({ pending: true });
    try {
      setRead({ pending: false, value: await lookup(first.trim(), second.trim()) });
    } catch (error) {
      setRead({ pending: false, error: String(error) });
    }
  }
  return (
    <form className="child-recovery-group" aria-label={title} onSubmit={(event) => void submit(event)}>
      <h5>{title}</h5>
      {fields.map((field, index) => (
        <label key={field} className="child-recovery-field">
          <span>{field}</span>
          <input name={`field-${index}`} required disabled={read.pending} />
        </label>
      ))}
      <Button type="submit" size="sm" disabled={read.pending}>{title}</Button>
      <ReadStatus read={read} labels={labels} />
      {read.value !== undefined && renderValue(read.value)}
    </form>
  );
}

type EvidenceProps = { generation: number; subject: RecoverySubject; labels: ChildRecoveryLabels };

/** One recovery subject's identity: any field of a new subject, its revision included, starts over. */
function subjectKey(generation: number, subject: RecoverySubject): string {
  const { scope, parentId, runId, runEpoch, subjectRevision } = subject;
  return JSON.stringify([generation, scope.workspaceId, scope.sessionId, parentId, runId, runEpoch, subjectRevision]);
}

/** Pages, selection and lookups belong to one subject: a changed subject remounts them empty. */
export function ChildRecoveryEvidence(props: EvidenceProps) {
  return <RecoveryEvidence key={subjectKey(props.generation, props.subject)} {...props} />;
}

function RecoveryEvidence({ generation, subject, labels }: EvidenceProps) {
  const [selected, setSelected] = useState<ReadResult<{ record: RecoveryObservation; current: RecoveryCurrentEffect }> & { id?: string }>({ pending: false });
  async function openRecord(id: string) {
    setSelected({ id, pending: true });
    try {
      setSelected({ id, pending: false, value: await bridge.recoveryChildInspection(generation, subject, id) });
    } catch (error) {
      setSelected({ id, pending: false, error: String(error) });
    }
  }
  return (
    <>
      <RecoveryPages
        title={labels.effects} empty={labels.effectEmpty} labels={labels}
        getPage={async (cursor) => {
          const page = await bridge.recoveryChildEffects(generation, subject, cursor);
          return { rows: page.effects, next: page.next };
        }}
        renderItem={(effect) => (
          <li key={effect.executionId} className="child-recovery-record">
            <strong>{effect.tool}</strong>
            <code>{effect.executionId}</code>
            <span>{effect.current.reviewSatisfied ? labels.reviewSatisfied : labels.reviewOutstanding}</span>
          </li>
        )}
      />
      <RecoveryPages
        title={labels.inspections} empty={labels.inspectionEmpty} labels={labels}
        getPage={async (cursor) => {
          const page = await bridge.recoveryChildInspections(generation, subject, cursor);
          return { rows: page.records, next: page.next };
        }}
        renderItem={(record) => (
          <li key={record.recordId}>
            <Observation record={record} />
            <Button size="sm" disabled={selected.pending} aria-pressed={selected.id === record.recordId}
              onClick={() => void openRecord(record.recordId)}>{labels.openRecord}</Button>
            {selected.id === record.recordId && <>
              <ReadStatus read={selected} labels={labels} />
              {selected.value && <div className="child-recovery-record">
                <Observation record={selected.value.record} />
                <span>{selected.value.current.reviewSatisfied ? labels.reviewSatisfied : labels.reviewOutstanding}</span>
              </div>}
            </>}
          </li>
        )}
      />
      <RecoveryLookup<RecoveryReadObservation>
        title={labels.readObservation} fields={[labels.requestId, labels.toolCallId]} labels={labels}
        lookup={(requestId, toolCallId) => bridge.recoveryChildReadObservation(generation, subject, requestId, toolCallId)}
        renderValue={(value) => <p className="tp-pane-muted">{value.observation}{value.reason && `: ${value.reason}`}</p>}
      />
    </>
  );
}

export function ChildRecoveryDecision({ generation, parentId, childId, labels }: {
  generation: number; parentId: string; childId: string; labels: ChildRecoveryLabels;
}) {
  return (
    <RecoveryLookup<RecoveryDecision>
      key={JSON.stringify([generation, parentId, childId])}
      title={labels.decision} fields={[labels.namespace, labels.commandId]} labels={labels}
      lookup={(commandNamespace, commandId) => bridge.recoveryChildDecision(generation, parentId, childId, { commandNamespace, commandId })}
      renderValue={(value) => (
        <div className="child-recovery-record" role="status">
          <p className="tp-pane-muted">{value.state === "proven" ? labels.decisionProven : labels.decisionUnknown}</p>
          {value.inspection && <Observation record={value.inspection} />}
          {value.grant && <span>{value.grant.state}</span>}
          {value.recovery && <span>{value.recovery.action} · {value.recovery.stage} · {value.recovery.resultSessionId}</span>}
        </div>
      )}
    />
  );
}
