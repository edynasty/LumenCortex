import { useContext, useId, useState, type ReactNode } from "react";
import { DesktopUpdateContext, UpdateBlocksRunsContext, UpdateRecoveryContext, useUpdateController, type UpdateController } from "../../lib/desktop-update";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { formatByteSize } from "../../lib/omp-import";
import type { UpdateState } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SettingSection } from "./SettingRow";

/** The update belongs to the window, not a project or a particular Settings host. */
export function DesktopUpdateProvider({ children }: { children: ReactNode }) {
  const update = useUpdateController();
  const phase = update?.state?.phase;
  return (
    <UpdateBlocksRunsContext.Provider value={phase === "draining" || phase === "applying"}>
      <UpdateRecoveryContext.Provider value={update?.state?.refreshWorkspace ? update.state.revision : 0}>
        <DesktopUpdateContext.Provider value={update}>{children}</DesktopUpdateContext.Provider>
      </UpdateRecoveryContext.Provider>
    </UpdateBlocksRunsContext.Provider>
  );
}

function status(labels: AppCopy, update: UpdateController) {
  const { state, failure, checkingActivity } = update;
  if (failure || state?.phase === "error") {
    const code = failure || state?.error || "unknown";
    const errors = labels.updateErrors;
    return Object.hasOwn(errors, code) ? errors[code as keyof typeof errors] : errors.unknown;
  }
  if (!state) return labels.loading;
  if (checkingActivity) return labels.updateProbe;
  switch (state.phase) {
    case "idle": return state.checked ? labels.updateLatest : "";
    case "checking": return labels.updateChecking;
    case "available": return fill(labels.updateAvailable, { version: state.version });
    case "downloading": return labels.updateDownloading;
    case "verifying": return labels.updateVerifying;
    case "ready": return state.needsConfirmation
      ? fill(labels.updateConfirmation, { count: state.active }) : labels.updateReady;
    case "draining": return fill(labels.updateDraining, { count: state.active ?? 0 });
    case "applying": return labels.updateApplying;
  }
}

export function UpdateBanner({ labels, hidden, onOpen }: { labels: AppCopy; hidden: boolean; onOpen: () => void }) {
  const update = useContext(DesktopUpdateContext);
  const [dismissed, setDismissed] = useState<string>();
  const state = update?.state;
  // Silent checks (including a failed background check) stay in Settings.
  if (hidden || !update || !state || state.phase === "idle" || state.phase === "checking" || (state.phase === "error" && !state.version)) return null;
  const dismissible = state.phase === "available" || state.phase === "ready" || state.phase === "error";
  const key = `${state.phase}:${state.version}`;
  if (dismissible && dismissed === key && !state.needsConfirmation) return null;
  return (
    <div className="update-banner">
      <Icon name={state.phase === "ready" ? "verified" : "refresh"} size={14} />
      <span role="status">{status(labels, update)}</span>
      <Button size="sm" variant="ghost" onClick={onOpen}>{labels.updateDetails}</Button>
      {dismissible && !state.needsConfirmation && (
        <IconButton size="sm" label={labels.updateDismiss} icon={<Icon name="close" size={14} />} onClick={() => setDismissed(key)} />
      )}
    </div>
  );
}

function DownloadProgress({ state, labels }: { state: UpdateState; labels: AppCopy }) {
  const { downloaded = 0, total = 0 } = state;
  const percent = total > 0 ? Math.min(100, Math.floor(downloaded * 100 / total)) : undefined;
  return (
    <div className="update-progress">
      <progress aria-label={labels.updateDownloading} value={percent} max={100} />
      <span>{percent === undefined ? formatByteSize(downloaded) : `${percent}% · ${formatByteSize(downloaded)} / ${formatByteSize(total)}`}</span>
    </div>
  );
}

function Actions({ labels, update, description }: { labels: AppCopy; update: UpdateController; description: string }) {
  const { state, failure, busy, send } = update;
  if (state?.phase === "error" || (failure && (!state || state.phase === "idle"))) {
    return <Button size="sm" disabled={busy} onClick={() => void send("check")}>{labels.retry}</Button>;
  }
  switch (state?.phase) {
    case "idle":
      return <Button size="sm" icon={<Icon name="refresh" size={13} />} disabled={busy} onClick={() => void send("check")}>{labels.updateCheck}</Button>;
    case "available":
      return <Button size="sm" variant="primary" disabled={busy} onClick={() => void send("download")}>{labels.updateDownload}</Button>;
    case "downloading":
      return <Button size="sm" disabled={busy} onClick={() => void send("cancel")}>{labels.updateCancelDownload}</Button>;
    case "ready":
      if (!state.needsConfirmation) {
        return <Button size="sm" variant="primary" disabled={busy} onClick={() => void send("install")}>{labels.updateInstall}</Button>;
      }
      return (
        <div className="update-confirm" role="group" aria-labelledby={description}>
          <Button size="sm" disabled={busy} onClick={() => void send("cancel")}>{labels.cancel}</Button>
          <Button size="sm" variant="primary" disabled={busy} aria-describedby={description} onClick={() => void send("confirm")}>{labels.updateConfirm}</Button>
        </div>
      );
    default: return null;
  }
}

export function SoftwareUpdate({ labels }: { labels: AppCopy }) {
  const update = useContext(DesktopUpdateContext);
  const state = update?.state;
  const description = useId();
  const error = Boolean(update?.failure || state?.phase === "error");
  const message = update ? status(labels, update) : labels.updateDesktopOnly;
  return (
    <SettingSection title={labels.updateTitle} anchor="about.update">
      <div className="update-row">
        <div className="update-status">
          {state && <span>{fill(labels.updateCurrent, { version: state.currentVersion })}</span>}
          {state?.version && (state.phase !== "available" || error) && <span>{fill(labels.updateVersion, { version: state.version })}</span>}
          <span id={description} role={error ? "alert" : "status"} className={error ? "is-bad" : ""}>{message}</span>
        </div>
        {update && <Actions labels={labels} update={update} description={description} />}
      </div>
      {state?.phase === "downloading" && <DownloadProgress labels={labels} state={state} />}
      {state?.notes && (
        <div className="update-notes">
          <h5>{labels.updateNotes}</h5>
          <p tabIndex={0}>{state.notes}</p>
        </div>
      )}
    </SettingSection>
  );
}
