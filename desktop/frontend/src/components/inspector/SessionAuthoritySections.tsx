import { useEffect, useState, type ReactNode } from "react";
import { bridge } from "../../lib/bridge";
import { useContextOwnerEpoch } from "../../lib/context-graph-store";
import { contextWord } from "../../lib/context-inspector";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { RuntimeEvent, SessionContextWindow, SessionVerification } from "../../types";
import { RegionErrorBanner } from "../primitives/ContributionBoundary";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { InspectorSection } from "./Section";

type Props = { sessionId: string; events: readonly RuntimeEvent[]; labels: AppCopy; configKey?: string };
type SessionRead<T> = { sessionId: string; ownerEpoch: number; configKey?: string; revision?: number; refresh: number }
  & ({ view: T } | { error: unknown });
type Observation<T> = { answer?: SessionRead<T>; reload: () => void };

function useSessionObservation<T>(
  { sessionId, configKey }: Props, read: (id: string) => Promise<T>, revision: number | undefined,
): Observation<T> {
  const ownerEpoch = useContextOwnerEpoch();
  const [answer, setAnswer] = useState<SessionRead<T>>();
  const [refresh, setRefresh] = useState(0);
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
  return { answer: current, reload: () => setRefresh((value) => value + 1) };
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

export function ContextWindow({ window: view, labels }: { window: SessionContextWindow; labels: AppCopy }) {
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
  return (
    <>
      <p className="tp-pane-muted">
        {occupancy === undefined ? labels.ctxWindowOccupancyUnknown : (
          <>{fill(labels.ctxWindowOccupancy, { percent: PERCENT.format(occupancy) })} · {labels.ctxWindowQuality[quality]}</>
        )}
      </p>
      {limit !== null && occupancy !== undefined && segments.every(({ tokens }) => tokens !== null) && (
        <div className="ctx-window-track" aria-hidden="true">
          {segments.map(({ kind, tokens }) => <span key={kind} className={`ctx-window-segment is-${kind}`} style={{ width: `${(tokens ?? 0) / limit * 100}%` }} />)}
        </div>
      )}
      {used !== null && limit !== null && (
        <p className="tp-pane-muted">{fill(labels.ctxWindowBudget, { used: TOKENS.format(used), limit: TOKENS.format(limit) })}</p>
      )}
      {view.sampleRelation === "prior_window" && <p className="tp-pane-muted">{labels.ctxWindowPrior}</p>}
      <dl className="ctx-window-key">
        {segments.map(({ kind, quality, tokens }) => (
          <div key={kind}>
            <dt><span className={`ctx-window-segment is-${kind}`} aria-hidden="true" />{labels.ctxWindowSegment[kind]}</dt>
            <dd>{tokens === null ? labels.ctxWindowQuality.unknown : `${TOKENS.format(tokens)} · ${labels.ctxWindowQuality[quality]}`}</dd>
          </div>
        ))}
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
  if (!props.sessionId) return null;
  return (
    <ObservationSection title={props.labels.ctxWindowTitle} labels={props.labels} observation={observation}>
      {(view) => <ContextWindow window={view} labels={props.labels} />}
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
