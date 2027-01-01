import { presentError } from "../../lib/error-presentation";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { CheckArtifact, CheckInfo, CheckResult, RuntimeEvent } from "../../types";
import { checkProvenanceLabel, checkState, checkStatusLabel, checkTime } from "./check-state";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { InspectorSection } from "./Section";
import { useChecks } from "./useChecks";

type Props = {
  sessionId: string;
  events: RuntimeEvent[];
  configKey: string;
  trusting: boolean;
  verificationBlocked?: boolean;
  labels: AppCopy;
  onTrust: () => void;
};

function ArtifactButtons({ result, labels, open, onToggle }: { result: CheckResult; labels: AppCopy; open?: string; onToggle: (hash: string) => void }) {
  const hashes = result.artifacts ?? [];
  if (!hashes.length) return null;
  // Core stores a result's log first and, for a result that did not pass, the diff second
  // (internal/evaluator run). The viewer shows the artifact's own kind once opened.
  return (
    <div className="check-artifacts">
      {hashes.map((hash, index) => (
        <button key={hash} type="button" aria-pressed={open === hash} className="btn btn-sm btn-ghost" onClick={() => onToggle(hash)}>
          {index === 0 ? labels.checksArtifactLog : labels.checksArtifactDiff}
        </button>
      ))}
    </div>
  );
}

function CheckCard({
  check,
  labels,
  canAccept,
  accepting,
  openArtifact,
  onAccept,
  onToggleArtifact,
}: {
  check: CheckInfo;
  labels: AppCopy;
  canAccept: boolean;
  accepting: boolean;
  openArtifact?: string;
  onAccept: () => void;
  onToggleArtifact: (hash: string) => void;
}) {
  const { spec, satisfied, newest } = check;
  const { tone, detail } = checkState(check, labels);
  return (
    <li className={`check-card ${tone}`}>
      <div className="check-card-head">
        <span className="check-dot" aria-hidden />
        <strong>{spec.id}</strong>
        <span className="chip is-static">{spec.kind}</span>
        <span className="chip is-static">{spec.required ? labels.checksRequired : labels.checksOptional}</span>
        <span className="check-source">{spec.source === "workspace" ? labels.checksSourceWorkspace : labels.checksSourceGlobal}</span>
      </div>
      {spec.commandSummary && <p className="tp-pane-muted">{labels.checksCommandConfigured}</p>}
      <p className="check-detail">
        {detail}
      </p>
      {!satisfied && check.refused === "spec_unapproved" && <p className="tp-pane-muted">{labels.checksSpecUnapproved}</p>}
      {!satisfied && check.refused === "input_changed" && <p className="tp-pane-muted">{labels.checksInputChanged}</p>}
      <div className="check-actions">
        {!satisfied && newest && <ArtifactButtons result={newest} labels={labels} open={openArtifact} onToggle={onToggleArtifact} />}
        {!satisfied && (
          <button type="button" className="btn btn-sm btn-secondary check-accept" disabled={!canAccept || accepting} onClick={onAccept}>
            {accepting ? labels.checksAccepting : labels.checksAccept}
          </button>
        )}
      </div>
    </li>
  );
}

function ArtifactViewer({ artifact, labels, onClose }: { artifact: CheckArtifact; labels: AppCopy; onClose: () => void }) {
  return (
    <section className="check-artifact" aria-label={artifact.kind === "diff" ? labels.checksArtifactDiff : labels.checksArtifactLog}>
      <header>
        <span>{artifact.kind === "diff" ? labels.checksArtifactDiff : labels.checksArtifactLog}</span>
        <code className="mono">{artifact.hash.slice(0, 19)}</code>
        <button type="button" className="btn btn-sm btn-ghost" onClick={onClose}>{labels.checksArtifactClose}</button>
      </header>
      {artifact.truncated && <p className="tp-pane-muted">{labels.checksArtifactTruncated}</p>}
      <pre>{artifact.text}</pre>
    </section>
  );
}

// ChecksPanel shows the session's configured checks against the workspace's current state, the result
// history with its logs and diffs, and lets the user accept a check for the current state (design §7,
// M4.2). Core decides everything: satisfaction, reuse and the completion gate.
export function ChecksPanel({ sessionId, events, configKey, trusting, verificationBlocked, labels, onTrust }: Props) {
  const { info, results, hasMore, artifact, error, accepting, refresh, loadMore, accept, toggleArtifact, closeArtifact } = useChecks({
    sessionId,
    events,
    configKey,
  });

  if (!sessionId) return <EmptyState compact icon={<Icon name="checkRun" size={18} />} title={labels.checksNoSession} />;

  const checks = info?.checks ?? [];
  const head = info?.env.head ?? "";
  const canAccept = checks.some((check) => !check.satisfied && Boolean(check.acceptance?.fingerprint));
  const trustAction = info?.trustActionAllowed && (
    <button type="button" className="btn btn-sm btn-secondary" disabled={trusting} onClick={onTrust}>
      {trusting ? labels.configTrusting : labels.configTrustWorkspace}
    </button>
  );

  return (
    <>
      {verificationBlocked && (
        <InspectorSection title={labels.sessionVerification}>
          <p className="tp-pane-muted" role="status">{trustAction ? labels.verificationTrustRequired : labels.hostErrors.WORKSPACE_UNTRUSTED}</p>
          {trustAction}
        </InspectorSection>
      )}
      <InspectorSection
        title={labels.checks}
        action={
          <IconButton
            label={labels.checksRefresh}
            size="sm"
            icon={<Icon name="refresh" size={13} />}
            onClick={() => void refresh()}
          />
        }
      >
        {info && (
          <p className="tp-pane-muted">
            {info.env.truncated ? labels.checksEnvTruncated : head
              ? `${fill(labels.checksEnvHead, { head: head.slice(0, 7) })} · ${info.env.dirtyHash ? labels.checksEnvDirty : labels.checksEnvClean}`
              : labels.checksEnvNoGit}
          </p>
        )}

        {info?.warningCodes?.includes("untrusted_override") && (
          <div className="config-warnings" role="status" aria-label={labels.configWarningsTitle}>
            <p>{labels.checksUntrusted}</p>
            {!verificationBlocked && trustAction}
          </div>
        )}

        {info && checks.length === 0 ? (
          <p className="tp-pane-muted">{labels.checksEmpty}</p>
        ) : (
          <ul className="check-list">
            {checks.map((check) => (
              <CheckCard
                key={check.spec.id}
                check={check}
                labels={labels}
                canAccept={Boolean(check.acceptance?.fingerprint) && !accepting && info?.sessionId === sessionId}
                accepting={accepting === check.spec.id}
                openArtifact={artifact?.hash}
                onAccept={() => { if (check.acceptance) void accept(check.spec.id, check.acceptance); }}
                onToggleArtifact={(hash) => void toggleArtifact(hash)}
              />
            ))}
          </ul>
        )}
        {checks.some((check) => !check.satisfied) && canAccept && <p className="tp-pane-muted">{labels.checksAcceptHint}</p>}
      </InspectorSection>

      {artifact && <ArtifactViewer artifact={artifact} labels={labels} onClose={closeArtifact} />}

      <InspectorSection title={labels.checksHistory}>
        {results.length === 0 ? (
          <p className="tp-pane-muted">{labels.checksHistoryEmpty}</p>
        ) : (
          <ol className="check-history">
            {results.map((result) => (
              <li key={result.seq} className={`check-row ${result.status}`}>
                <div>
                  <span className="check-dot" aria-hidden />
                  <strong>{result.check}</strong>
                  <span className="check-status">{checkStatusLabel(labels, result.status)}</span>
                  <span className="check-source">{checkProvenanceLabel(labels, result.provenance)}</span>
                </div>
                <div className="check-row-meta">
                  <time dateTime={result.at}>{checkTime(result.at)}</time>
                  <ArtifactButtons result={result} labels={labels} open={artifact?.hash} onToggle={(hash) => void toggleArtifact(hash)} />
                </div>
              </li>
            ))}
          </ol>
        )}
        {hasMore && (
          <button type="button" className="btn btn-sm btn-secondary" onClick={() => void loadMore()}>
            {labels.checksLoadMore}
          </button>
        )}
      </InspectorSection>

      {error && (
        <p className="tp-pane-error" role="alert">
          {error.includes("PRECONDITION_FAILED: the workspace has no check fingerprint") ? labels.errNoFingerprint
            : error.includes("PRECONDITION_FAILED: the workspace changed since the acceptance was prepared") ? labels.checksAcceptStale
              : presentError(labels, error)}
        </p>
      )}
    </>
  );
}
