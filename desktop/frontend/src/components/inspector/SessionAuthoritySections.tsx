import { useEffect, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import { useContextOwnerEpoch } from "../../lib/context-graph-store";
import { onSessionInvalidated } from "../../lib/session-invalidation";
import { contextWord } from "../../lib/context-inspector";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { RuntimeEvent, SessionContextWindow, SessionVerification } from "../../types";
import { useSessionReceipts } from "../composer/useSessionReceipts";
import type { ReceiptPoint } from "../composer/session-stats";
import { RegionErrorBanner } from "../primitives/ContributionBoundary";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { InspectorSection } from "./Section";

type Props = { sessionId: string; events: readonly RuntimeEvent[]; labels: AppCopy; configKey?: string };
type SessionRead<T> = { sessionId: string; ownerEpoch: number; configKey?: string; revision?: number; refresh: number }
  & ({ view: T } | { error: unknown });
type Observation<T> = { answer?: SessionRead<T>; reload: () => void; refresh: number };

function useSessionObservation<T>(
  { sessionId, configKey }: Props, read: (id: string) => Promise<T>, revision: number | undefined,
): Observation<T> {
  const ownerEpoch = useContextOwnerEpoch();
  const [answer, setAnswer] = useState<SessionRead<T>>();
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    if (sessionId) return onSessionInvalidated(sessionId, () => setRefresh(n => n + 1));
  }, [sessionId]);
  useEffect(() => {
    if (!sessionId) return;
    let disposed = false;
    const subject = { sessionId, ownerEpoch, configKey, revision, refresh };
    void (async () => {
      try {
        const view = await read(sessionId);
        if (!disposed) setAnswer({ ...subject, view });
      } catch (error) {
        if (!disposed) setAnswer({ ...subject, error });
      }
    })();
    return () => { disposed = true; };
  }, [sessionId, ownerEpoch, configKey, read, revision, refresh]);
  const current = answer?.sessionId === sessionId && answer.ownerEpoch === ownerEpoch &&
    answer.configKey === configKey && answer.revision === revision && answer.refresh === refresh ? answer : undefined;
  return { answer: current, refresh, reload: () => setRefresh((value) => value + 1) };
}

function ObservationSection<T>({ title, labels, observation, children }: {
  title: string; labels: AppCopy; observation: Observation<T>;
  children: (view: T) => ReactNode;
}) {
  const { answer, reload } = observation;
  return (
    <InspectorSection title={title} action={
      <IconButton label={labels.runtimeRefresh} size="sm" icon={<Icon name="refresh" size={13} />} disabled={!answer} onClick={reload} />
    }>
      {!answer ? <p className="tp-pane-muted" role="status">{labels.ctxRefreshing}</p>
        : "view" in answer ? children(answer.view)
        : <RegionErrorBanner error={answer.error} labels={labels} />}
    </InspectorSection>
  );
}

const TOKENS = new Intl.NumberFormat();
const PERCENT = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });
const SEGMENTS = ["system", "state", "tools", "history"] as const;

export function windowOccupancy(view: SessionContextWindow) {
  if (view.sampleStatus === "no_answer" || view.used.quality === "unknown" || view.used.tokens == null ||
      view.usableLimit.quality === "unknown" || !view.usableLimit.tokens) return;
  return view.occupancy;
}

export function ContextWindow({ window: view, labels, receipt, expanded }: {
  window: SessionContextWindow; labels: AppCopy; receipt?: ReceiptPoint; expanded?: boolean;
}) {
  if (view.sampleStatus === "no_answer") return <p className="tp-pane-muted">{labels.ctxWindowNoAnswer}</p>;

  const used = view.used.quality === "unknown" ? null : view.used.tokens;
  const limit = view.usableLimit.quality === "unknown" ? null : view.usableLimit.tokens;
  const segments = SEGMENTS.map((kind) => {
    const source = view.segments.find((segment) => segment.kind === kind);
    if (source?.tokens == null || source.quality === "unknown") return { kind, quality: "unknown" as const, tokens: null };
    return source;
  });
  // Never derive an occupancy when the Host withheld it, including after a context reset.
  const occupancy = windowOccupancy(view);
  const quality = view.used.quality;
  const split = occupancy != null && segments.every(({ tokens }) => tokens !== null);
  const free = used != null && limit != null && limit >= used && occupancy != null ? limit - used : null;
  const proportional = expanded && split && limit != null && limit > 0 && used != null && free != null &&
    segments.reduce((sum, segment) => sum + (segment.tokens ?? 0), 0) === used;
  return (
    <>
      <p className="tp-pane-muted">
        {occupancy === undefined ? labels.ctxWindowOccupancyUnknown : (
          <>{fill(labels.ctxWindowOccupancy, { percent: PERCENT.format(occupancy) })} · {labels.ctxWindowQuality[quality]}</>
        )}
      </p>
      {expanded && used != null && limit != null && occupancy != null && <div className="ctx-window-metrics">
        <div><span>{labels.ctxUsed}</span><div><strong>{TOKENS.format(used)}</strong> / {TOKENS.format(limit)}</div></div>
        {receipt?.hit != null && <div><span>{labels.sessionStats.lastHit}</span><div><strong>{PERCENT.format(receipt.hit)}</strong></div>
          <span>{TOKENS.format(receipt.cached!)} / {TOKENS.format(receipt.input!)}</span></div>}
      </div>}
      {limit !== null && split && (
        <div className="ctx-window-track" aria-hidden="true">
          {segments.map(({ kind, tokens }) => <span key={kind} className={`ctx-window-segment is-${kind}`} style={{ width: `${(tokens ?? 0) / limit * 100}%` }} />)}
        </div>
      )}
      {proportional && <div className="ctx-window-map" aria-hidden="true">
        <div style={{ width: `${used / limit * 100}%` }}>
          {segments.map(({ kind, tokens }) => tokens != null && tokens > 0 && (
            <span key={kind} className={`ctx-window-segment is-${kind}`} style={{ flexGrow: tokens }} />
          ))}
        </div>
        {free > 0 && <div className="ctx-window-free">
          {free / limit > .35 && <span>{labels.ctxFree} · {PERCENT.format(free / limit)}</span>}
        </div>}
      </div>}
      {!expanded && used !== null && limit !== null && (
        <p className="tp-pane-muted">{fill(labels.ctxWindowBudget, { used: TOKENS.format(used), limit: TOKENS.format(limit) })}</p>
      )}
      {view.sampleRelation === "prior_window" && <p className="tp-pane-muted">{labels.ctxWindowPrior}</p>}
      <dl className="ctx-window-key">
        {segments.map(({ kind, quality, tokens }) => (
          <div key={kind}>
            <dt><span className={`ctx-window-segment is-${kind}`} aria-hidden="true" />{labels.ctxWindowSegment[kind]}</dt>
            <dd>{tokens === null ? labels.ctxWindowQuality.unknown : `${TOKENS.format(tokens)} · ${labels.ctxWindowQuality[quality]}`}
              {expanded && split && used && tokens != null ? <small title={labels.ctxShare}>{PERCENT.format(tokens / used)}</small> : null}
            </dd>
          </div>
        ))}
        {expanded && free != null && <div><dt>{labels.ctxFree}</dt><dd>{TOKENS.format(free)}</dd></div>}
        {expanded && view.droppedGroups != null && <div><dt>{labels.ctxOmitted}</dt><dd>{view.droppedGroups}</dd></div>}
        {expanded && view.firstIncludedSeq != null && <div><dt>{labels.ctxStart}</dt><dd>#{view.firstIncludedSeq}</dd></div>}
        {expanded && view.lastCompaction && <div><dt>{labels.ctxCompaction}</dt><dd>#{view.lastCompaction.sequence}</dd></div>}
      </dl>
    </>
  );
}

export function useContextWindow(props: Props) {
  // The step ledger is committed before checkpoint.saved, not when llm.complete is emitted.
  const revision = props.events.findLast((event) => event.sessionId === props.sessionId && (
    event.type === "checkpoint.saved" || event.type === "run.stopped" || event.type === "context.reset"
  ))?.seq;
  return useSessionObservation(props, bridge.sessionContextWindow, revision);
}

export function ContextWindowSection(props: Props) {
  const observation = useContextWindow(props);
  const { totals } = useSessionReceipts(props.sessionId, props.events, undefined, observation.refresh);
  if (!props.sessionId) return null;
  const view = observation.answer && "view" in observation.answer ? observation.answer.view : undefined;
  const receipt = totals?.recent.samples.at(-1);
  // The envelope is marked answered just after llm.complete, before the next tool or checkpoint.
  // A pinned inspector can receive a newer window while its old session is not being watched.
  const answered = Date.parse(view?.answeredAt ?? "");
  const match = receipt?.step != null && String(receipt.step) === view?.step && Date.parse(receipt.at) <= answered &&
    answered <= (totals?.nextBoundary ?? Date.parse(receipt.at));
  return (
    <ObservationSection title={props.labels.ctxWindowTitle} labels={props.labels} observation={observation}>
      {(window) => <ContextWindow window={window} labels={props.labels} receipt={match ? receipt : undefined} expanded />}
    </ObservationSection>
  );
}

function Verification({ view, labels }: { view: SessionVerification; labels: AppCopy }) {
  const now = view.verifiedNow === null ? "unknown" : view.verifiedNow ? "yes" : "no";
  const status = Object.hasOwn(labels.sessionVerificationStatus, view.recordStatus)
    ? labels.sessionVerificationStatus[view.recordStatus as keyof AppCopy["sessionVerificationStatus"]] : view.recordStatus;
  const freshness = contextWord(view.freshness, labels) ?? view.freshness;
  const { updatedAt, claims: { required, confirmed, stale, unsettled, rejected, complete } } = view;
  return (
    <>
      <p className="tp-pane-muted" role="status"><strong>{labels.sessionVerificationNow[now]}</strong></p>
      <p className="tp-pane-muted">
        {fill(labels.sessionVerificationRecord, { status, freshness })}
        {updatedAt && <> · <time dateTime={updatedAt}>{new Date(updatedAt).toLocaleString()}</time></>}
      </p>
      {required > 0 && (
        <p className="tp-pane-muted">
          {fill(labels.sessionVerificationClaims, { confirmed, required })}
          {!complete && <><br />{fill(labels.sessionVerificationClaimDetails, { stale, unsettled, rejected })}</>}
        </p>
      )}
    </>
  );
}

export function VerificationSection(props: Props) {
  const revision = props.events.findLast((event) => event.sessionId === props.sessionId && (
    event.type === "run.stopped" || event.type === "check.accepted" || event.type.startsWith("task_state.")
  ))?.seq;
  const observation = useSessionObservation(props, bridge.verification, revision);
  if (!props.sessionId) return null;
  return (
    <ObservationSection title={props.labels.sessionVerification} labels={props.labels} observation={observation}>
      {(view) => <Verification view={view} labels={props.labels} />}
    </ObservationSection>
  );
}
