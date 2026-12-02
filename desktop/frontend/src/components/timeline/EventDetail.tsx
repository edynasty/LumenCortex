import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { RuntimeEventDetails } from "../../types";
import { Icon } from "../primitives/Icon";
import { InspectorArtifact } from "../inspector/InspectorArtifact";
import { formatByteSize } from "../../lib/omp-import";
import { clockTime, describeRow, fill } from "./timeline-copy";
import type { TimelineRow } from "./timeline-model";

function text(value: unknown): string {
  return typeof value === "string" ? value : typeof value === "number" ? String(value) : "";
}

function reliabilityWord(value: string | undefined, labels: AppCopy): string {
  if (value === "durable") return labels.tlDurable;
  if (value === "live") return labels.tlLiveOnly;
  if (value === "unavailable") return labels.tlNotStored;
  return value || labels.runtimeUnknown;
}

function contentNote(status: string, labels: AppCopy): string {
  if (status === "metadata_only") return labels.tlContentMetadata;
  if (status === "withheld") return labels.tlContentWithheld;
  // Arguments and result from the transcript, each string cut by Core's event payload bound (AC-A-18).
  if (status === "bounded_transcript") return labels.tlContentBounded;
  if (status === "unavailable") return labels.tlContentUnavailable;
  return "";
}

// The parts the Host left out for their size, each with its size.
function omittedNote(detail: RuntimeEventDetails | undefined, labels: AppCopy): string {
  if (!detail?.contentOmitted) return "";
  const parts: string[] = [];
  if (detail.arguments == null && detail.argumentsBytes) parts.push(`${labels.tlArguments} ${formatByteSize(detail.argumentsBytes)}`);
  if (detail.result == null && detail.resultBytes) parts.push(`${labels.tlResult} ${formatByteSize(detail.resultBytes)}`);
  return fill(labels.tlContentOmitted, { parts: parts.join(", ") });
}

function json(value: unknown): string {
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

/**
 * One row's detail (module-2-agents DESIGN §14.7): what it was, its facts, and the arguments and result
 * Core kept for it. When Core kept only metadata the panel says so instead of drawing empty boxes.
 */
export function EventDetail({ row, labels }: { row: TimelineRow; labels: AppCopy }) {
  const { event } = row;
  const words = describeRow(row, labels);
  const [detail, setDetail] = useState<RuntimeEventDetails>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    let disposed = false;
    setDetail(undefined);
    setError("");
    // Only a stored event has details in Core.
    if (!event.id || !event.sessionId || event.reliability === "live") return;
    setLoading(true);
    bridge.runtimeEventDetails(event.sessionId, event.id)
      .then((value) => { if (!disposed) setDetail(value); })
      .catch((cause) => { if (!disposed) setError(String(cause)); })
      .finally(() => { if (!disposed) setLoading(false); });
    return () => { disposed = true; };
  }, [event.id, event.sessionId, event.reliability]);

  const status = detail?.contentStatus ?? (event.reliability === "live" ? "metadata_only" : "");
  const note = contentNote(status, labels);
  const omitted = omittedNote(detail, labels);
  const artifact = text(event.data?.artifactId);
  const facts: Array<[string, string]> = [
    [labels.tlFactType, row.start ? `${row.start.type} → ${event.type}` : event.type],
    [labels.tlFactRun, event.runId ?? ""],
    [labels.tlFactStep, text(event.data?.step)],
    [labels.tlFactToolCall, text(event.data?.toolCallId) || (event.type.startsWith("tool.") ? event.correlationId ?? "" : "")],
    [labels.tlFactSession, event.sessionId ?? ""],
    [labels.tlFactCursor, event.cursor ? String(event.cursor) : ""],
    [labels.tlFactReliability, reliabilityWord(event.reliability, labels)],
  ];

  return (
    <div className="tl-detail-body">
      <header className={`tl-detail-head${words.tone ? ` is-${words.tone}` : ""}`}>
        <Icon name={words.icon} size={13} />
        <h3>{words.title}</h3>
        {words.end && <span className="tl-state-word">{words.end}</span>}
      </header>
      <p className="tl-detail-sub">
        <time dateTime={(row.start ?? event).at}>{clockTime((row.start ?? event).at)}</time>
        {words.detail && <span>{words.detail}</span>}
      </p>
      <dl className="tl-facts">
        {facts.filter(([, value]) => value).map(([label, value]) => <div key={label}><dt>{label}</dt><dd className="mono">{value}</dd></div>)}
      </dl>
      {loading && <p className="tl-hint">{labels.tlContentLoading}</p>}
      {error && <p className="tl-error" role="alert">{fill(labels.tlDetailFailed, { error })}</p>}
      {note && <p className="tl-hint">{note}</p>}
      {omitted && <p className="tl-hint">{omitted}</p>}
      {detail?.arguments !== undefined && detail.arguments !== null && (
        <section className="tl-section" aria-label={labels.tlArguments}>
          <div className="section-label">{labels.tlArguments}</div>
          <pre className="tl-pre">{json(detail.arguments)}</pre>
        </section>
      )}
      {detail?.result !== undefined && detail.result !== null && (
        <section className="tl-section" aria-label={labels.tlResult}>
          <div className="section-label">{labels.tlResult}</div>
          <pre className="tl-pre">{json(detail.result)}</pre>
        </section>
      )}
      {artifact && event.sessionId && (
        <InspectorArtifact
          key={`${event.sessionId}:${artifact}`}
          sessionId={event.sessionId}
          artifactId={artifact}
          evalSessionId={text(event.data?.evalSessionId) || undefined}
          labels={labels}
        />
      )}
      <details className="tl-section">
        <summary className="section-label"><Icon name="expand" size={12} className="tl-disclosure" />{labels.tlRawEvent}</summary>
        <pre className="tl-pre">{JSON.stringify(row.start ? [row.start, event] : event, null, 2)}</pre>
      </details>
    </div>
  );
}
