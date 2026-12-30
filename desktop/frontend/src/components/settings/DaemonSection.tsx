/*
 * Settings → About: the Host this window talks to (DT-08). In the daemon session it shows the daemon's
 * health and the projects it keeps open, and offers the explicit lifecycle controls: pause new work
 * (quiesce), resume (cancel_quiesce) and stop. Closing a window or quitting never sends any of them
 * (LIFE-01/02): runs, terminals and servers keep going in the daemon. A stop with work still active
 * comes back unconfirmed with that work listed; only a second, explicit confirmation forces it.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { useUpdateBlocksRuns } from "../../lib/desktop-update";
import { activeResources, type DaemonDrainAction, type DaemonDrainOutcome, type DaemonManagedWorkspace, type DaemonStatus } from "../../lib/daemon-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { presentError } from "../../lib/error-presentation";
import type { ConfigState } from "../../types";
import { SettingRow, SettingSection } from "./SettingRow";

const KNOWN_STATES: Record<string, true> = { ready: true, degraded: true, quiescing: true, stopping: true };

export function daemonStateLabel(labels: AppCopy, state: string): string {
  switch (state) {
    case "ready": return labels.daemonStateReady;
    case "degraded": return labels.daemonStateDegraded;
    case "quiescing": return labels.daemonStateQuiescing;
    case "stopping": return labels.daemonStateStopping;
    default: return fill(labels.daemonStateOther, { state: state || "—" });
  }
}

function newCommandId(action: DaemonDrainAction): string {
  return `desk-drain-${action}-${crypto.randomUUID()}`;
}

// A single owner for the window banner and its in-settings presentation. A
// restart request is never retried automatically, including an uncertain stop.
export function useSettingsNotice({ labels, config, configError, error, workspace, settingsVisible, onConfigChanged, onDaemonRestarted, onClearError }: {
  labels: AppCopy;
  config: ConfigState;
  configError?: string;
  error: string;
  workspace: string;
  settingsVisible: boolean;
  onConfigChanged: () => void;
  onDaemonRestarted?: () => Promise<void>;
  onClearError: () => void;
}) {
  const [upgrade, setUpgrade] = useState<DaemonStatus>();
  const updating = useUpdateBlocksRuns();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const schemaError = /SCHEMA_TOO_NEW|database schema is newer/.test(error);
  const sequence = useRef(0);
  const project = useRef(workspace);
  project.current = workspace;
  useEffect(() => {
    // ConfigGet drives initial connection. Status alone must never start a daemon.
    if (!config.globalPath && !configError && !schemaError && !settingsVisible) return;
    const n = ++sequence.current;
    void (async () => {
      try {
        const status = await bridge.daemonStatus();
        if (sequence.current === n) setUpgrade(status.restartRequired ? status : undefined);
      } catch {
        // The config read remains authoritative when status is unavailable.
      }
    })();
    return () => { sequence.current++; };
  }, [config, configError, schemaError, workspace, settingsVisible]);

  const restart = async () => {
    if (busy) return;
    setBusy(true);
    setFailure("");
    try {
      const outcome = await bridge.drainDaemon("restart", false, newCommandId("restart")).catch(async (error) => {
        // The old daemon may already have retired before a replacement failed to attach.
        if (workspace === project.current && workspace) await onDaemonRestarted?.().catch(() => undefined);
        throw error;
      });
      if (outcome.unconfirmed || !["ready", "degraded"].includes(outcome.state)) {
        setFailure(outcome.state === "stopping" ? labels.daemonStopUnconfirmed : labels.daemonStillBusy);
        return;
      }
      sequence.current++;
      if (workspace === project.current && workspace) await onDaemonRestarted?.();
      setUpgrade(undefined);
      if (workspace !== project.current) return;
      if (schemaError) onClearError();
      onConfigChanged();
    } catch (cause) {
      setFailure(presentError(labels, String(cause)));
    } finally {
      setBusy(false);
    }
  };
  if (!configError && !upgrade) return null;
  const canRestart = upgrade?.restartBlocked === "busy";
  const explanation = canRestart ? labels.daemonRestartBusy
    : upgrade?.restartBlocked === "newer" ? labels.daemonRestartNewer : labels.daemonRestartUnknown;
  const detail = configError && presentError(labels, configError);
  return (
    <div className="config-notice" role="alert">
      <Icon name="stale" size={16} />
      <div>
        {upgrade && <p>{failure || explanation}</p>}
        {detail && <p>{detail === configError ? `${labels.errConfigRead} ${detail.replace(/^Error:\s*/, "")}` : detail}</p>}
      </div>
      {canRestart
        ? <Button size="sm" disabled={busy || updating} onClick={() => void restart()}>{labels.daemonRestart}</Button>
        : <Button size="sm" onClick={onConfigChanged}>{labels.retry}</Button>}
    </div>
  );
}

export function DaemonSection({ labels }: { labels: AppCopy }) {
  const [status, setStatus] = useState<DaemonStatus | null>(null);
  const updating = useUpdateBlocksRuns();
  const [outcome, setOutcome] = useState<DaemonDrainOutcome | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);

  const refresh = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const next = await bridge.daemonStatus();
      if (mine === seq.current) setStatus(next);
    } catch (cause) {
      if (mine === seq.current) setError(String(cause));
    }
  }, []);

  useEffect(() => {
    void refresh();
    return () => { seq.current++; };
  }, [refresh]);

  // One user click is one daemon.drain with its own command id; a failure is shown, never re-sent.
  const drain = async (action: DaemonDrainAction, confirm: boolean) => {
    setBusy(true);
    setError("");
    try {
      const result = await bridge.drainDaemon(action, confirm, newCommandId(action));
      setOutcome(result);
      if (action !== "stop") await refresh();
    } catch (cause) {
      setError(String(cause));
    } finally {
      setBusy(false);
    }
  };

  if (!status) return null;
  if (status.mode === "embedded") {
    return (
      <SettingSection title={labels.daemonTitle} data-testid="daemon-section">
        <p className="setting-empty">{labels.daemonEmbedded}</p>
      </SettingSection>
    );
  }
  const health = status.connected ? status.health : undefined;
  const state = outcome?.state ?? health?.state ?? "";
  const active = (outcome?.workspaces ?? status.workspaces).filter((w) => activeResources(w.inventory) > 0);
  const stopUnconfirmed = outcome?.unconfirmed === true && outcome.state !== "stopping";
  const problems = Boolean(status.error || status.lastReleaseError || error || outcome?.unconfirmed || (!status.connected && !status.error));
  return (
    <>
      <SettingSection
        title={labels.daemonTitle}
        data-testid="daemon-section"
        note={labels.daemonDetachNote}
        actions={
          <Button size="sm" variant="ghost" icon={<Icon name="refresh" size={13} />} disabled={busy} onClick={() => { setOutcome(null); void refresh(); }}>
            {labels.daemonRefresh}
          </Button>
        }
      >
        {health && (
          <>
            <SettingRow title={labels.daemonState}>
              <span className={`setting-state ${state === "ready" ? "is-ok" : state === "degraded" ? "is-warn" : ""}`} data-known={KNOWN_STATES[state] === true}>
                {daemonStateLabel(labels, state)}
              </span>
            </SettingRow>
            <SettingRow title={labels.daemonInstance} className="is-path"><span className="setting-value mono">{health.serverInstanceId}</span></SettingRow>
            <SettingRow title={labels.daemonHostApi} className="is-path"><span className="setting-value mono">{health.hostApi} · {health.productVersion}</span></SettingRow>
            <SettingRow title={labels.daemonWorkspaces}><span className="setting-value">{health.workspaceCount}</span></SettingRow>
          </>
        )}
        {status.workspaces.map((w) => <WorkspaceRow key={w.workspace.workspaceId} labels={labels} row={w} />)}
        {problems && (
          <div className="setting-messages">
            {!status.connected && !status.error && <p role="status" data-testid="daemon-disconnected">{labels.daemonNotConnected}</p>}
            {status.error && <p className="is-bad" role="alert">{fill(labels.daemonReadFailed, { error: presentError(labels, status.error) })}</p>}
            {status.lastReleaseError && <p className="is-bad" role="alert" data-testid="daemon-release-failed">{fill(labels.daemonReleaseFailed, { error: status.lastReleaseError })}</p>}
            {outcome?.unconfirmed && (
              <p role="status" data-testid="daemon-unconfirmed">
                {outcome.state === "stopping" ? labels.daemonStopUnconfirmed : fill(labels.daemonActiveInventory, { count: String(active.length) })}
              </p>
            )}
            {error && <p className="is-bad" role="alert">{presentError(labels, error)}</p>}
          </div>
        )}
      </SettingSection>
      {/* What ends or holds work stands apart from what only reports. */}
      {!updating && <div className="setting-danger">
        {state === "quiescing"
          ? <Button size="sm" disabled={busy} onClick={() => void drain("cancel_quiesce", false)}>{labels.daemonResume}</Button>
          : <Button size="sm" disabled={busy || !health || state === "stopping"} onClick={() => void drain("quiesce", false)}>{labels.daemonQuiesce}</Button>}
        {stopUnconfirmed
          ? <Button size="sm" variant="danger" disabled={busy} onClick={() => void drain("stop", true)}>{labels.daemonStopConfirm}</Button>
          : <Button size="sm" className="is-danger" disabled={busy || !health || state === "stopping"} onClick={() => void drain("stop", false)}>{labels.daemonStop}</Button>}
      </div>}
    </>
  );
}

function WorkspaceRow({ labels, row }: { labels: AppCopy; row: DaemonManagedWorkspace }) {
  const inv = row.inventory;
  const parts = [
    inv.activeRunSessions.length ? fill(labels.daemonRuns, { count: String(inv.activeRunSessions.length) }) : "",
    inv.activeJobs + inv.admittingJobs ? fill(labels.daemonJobs, { count: String(inv.activeJobs + inv.admittingJobs) }) : "",
    inv.lspServers + inv.mcpServers + inv.runningPlugins ? fill(labels.daemonServers, { count: String(inv.lspServers + inv.mcpServers + inv.runningPlugins) }) : "",
    inv.activeDebugSessions ? fill(labels.daemonDebug, { count: String(inv.activeDebugSessions) }) : "",
  ].filter(Boolean);
  return (
    <SettingRow
      data-testid="daemon-workspace"
      title={row.workspace.displayName || row.workspace.path}
      hint={`${fill(labels.daemonAttachments, { count: String(row.attachments) })} · ${parts.length ? parts.join(" · ") : labels.daemonIdle}`}
    />
  );
}
