import type { MCPProtocolMode } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import type { ExtensionsLabels } from "./extensions-types";
import { MCPToolList } from "./MCPToolList";
import { MCPConnectionFields } from "./MCPConnectionFields";
import { daemonMCPFormProblem } from "./daemon-mcp-form";
import type { MCPWorkspaceController } from "./useMCPWorkspaceController";
import { DraftBar } from "../settings/DraftBar";

type Props = {
  workspace: string;
  labels: ExtensionsLabels;
  controller: MCPWorkspaceController;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  trusting: boolean;
  onTrust: () => void;
};

/** MCP pane: Demo settings-sheet style — scope toolbar, provider-style server list, editor column. */
export function MCPWorkspacePanel({ workspace, labels, controller, trusted, trusting, onTrust }: Props) {
  const {
    configs, projectConfigs, scope, setScope, selectedId, creating, select, beginNew,
    form, setForm, dirty, discard, pending, busy, deleteOpen, setDeleteOpen,
    selectedConfig, selectedScopedConfig, inherited, selectedScope, selectedBlocked,
    statusById, selectedStatus, selectedTools, selectedOverrides, startRefused, clearStartRefused,
    saveConfig, deleteConfig, toggleServer, refreshTools, setToolPermission,
    daemon, daemonMutation, maskedConfig, scopedMaskedConfig, secretEdits, readConfigs,
  } = controller;
  const mcpCopy = labels.mcpDaemon;
  // A draft needs the scope's transport, digest and attachment from the first read.
  if (controller.initialRead === "loading") return <p className="pane-intro" role="status">{labels.loading}</p>;
  if (controller.initialRead === "failed") return (
    <div className="pane-toolbar"><Button size="sm" onClick={() => void readConfigs()}>{mcpCopy.readAgain}</Button></div>
  );
  const running = Boolean(selectedStatus?.running);
  const showEditor = Boolean(selectedId) || creating || configs.length > 0;
  const problem = daemon ? daemonMCPFormProblem(form, scopedMaskedConfig, secretEdits) : !form.command.trim() ? "commandRequired" : undefined;
  const invalid = !form.id.trim() ? labels.mcpIdRequired : problem === "commandRequired" ? labels.mcpCommandRequired : problem && mcpCopy[problem];
  const runtimeState = running ? labels.running : daemon && !selectedStatus ? mcpCopy.runtimeUnknown : labels.stopped;

  return (
    <>
      <div className="pane-toolbar">
        <SegmentedControl
          ariaLabel={labels.mcpServers}
          value={scope}
          onChange={setScope}
          options={[
            { value: "global", label: labels.globalScope, title: labels.globalScope },
            { value: "project", label: labels.projectScope, title: labels.projectScope, disabled: !workspace },
          ]}
        />
        <span className="pane-hint">{scope === "global" ? labels.globalScopeHint : labels.projectScopeHint}</span>
        {daemon && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void readConfigs()}>{mcpCopy.readAgain}</Button>}
      </div>

      {daemonMutation && (
        <div className="pane-intro" role="status">
          <strong>{mcpCopy.saved}</strong>
          <p>{daemonMutation.reload.required ? mcpCopy.reloadRequired : mcpCopy.noReload}</p>
        </div>
      )}

      <div className="provider-layout">
        <ul className="provider-list">
          {configs.map((config) => {
            const status = statusById.get(config.id);
            const isRunning = Boolean(status?.running && (daemon || !config.disabled));
            return (
              <li key={config.id}>
                <button
                  type="button"
                  className={`provider-row ${config.id === selectedId ? "is-selected" : ""}`}
                  onClick={() => select(config.id)}
                >
                  <span className="provider-row-name">
                    <span className={`run-dot ${isRunning ? "is-on" : ""}`} aria-hidden />
                    {config.name || config.id}
                  </span>
                  <span className="provider-row-sub">
                    {isRunning ? labels.running : config.disabled ? labels.disabled : daemon && !status ? mcpCopy.runtimeUnknown : labels.stopped}
                    {" · "}
                    {(config.scope ?? (projectConfigs.some((item) => item.id === config.id) ? "project" : "global")) === "project"
                      ? labels.projectSource
                      : labels.globalSource}
                    {config.blockedByTrust && (
                      <>
                        {" · "}
                        <span className="tone-warn">{labels.trustRequired}</span>
                      </>
                    )}
                    {" · "}
                    {status?.tools ?? 0} {labels.tools}
                  </span>
                </button>
              </li>
            );
          })}
          <li>
            <button
              type="button"
              className={`provider-row is-add ${!selectedId && creating ? "is-selected" : ""}`}
              onClick={beginNew}
            >
              <Icon name="plus" size={14} />
              {labels.addServer}
            </button>
          </li>
        </ul>

        {!showEditor ? (
          <div className="empty-state">
            <Icon name="mcp" size={22} />
            <h3>{labels.noServers}</h3>
            <p>{labels.noAutoStart}</p>
            <Button variant="secondary" size="sm" icon={<Icon name="plus" size={14} />} onClick={beginNew}>
              {labels.addServer}
            </Button>
          </div>
        ) : (
          <div className="extensions-editor">
            <div className="extensions-editor-head">
              <div className="extensions-editor-id">
                <strong>{selectedId || labels.addServer}</strong>
                <span className="mono">
                  {selectedId && inherited
                    ? daemon && maskedConfig?.scope === "workspace" ? labels.projectSource : labels.inherited
                    : labels.noAutoStart}
                </span>
              </div>
              {selectedId && selectedScopedConfig && (
                <div className="extensions-editor-actions">
                  <Button
                    variant="ghost"
                    size="sm"
                    className="is-danger"
                    aria-label={labels.delete}
                    title={labels.delete}
                    disabled={busy}
                    onClick={() => setDeleteOpen(true)}
                  >
                    <Icon name="delete" size={13} />
                  </Button>
                </div>
              )}
            </div>

            {maskedConfig?.shadowed && <p className="pane-intro">{mcpCopy.shadowed}</p>}
            <div className="form-grid">
              <label className="field">
                <span className="field-label">{labels.serverId}</span>
                <input
                  className="input mono"
                  value={form.id}
                  disabled={Boolean(selectedId) || (daemon && busy)}
                  onChange={(event) => setForm((current) => ({ ...current, id: event.target.value }))}
                />
              </label>
              <label className="field">
                <span className="field-label">{labels.serverName}</span>
                <input
                  className="input"
                  value={form.name}
                  disabled={daemon && busy}
                  onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
                />
              </label>
              <MCPConnectionFields labels={labels} controller={controller} />
              <label className="field">
                <span className="field-label">{labels.enabled}</span>
                <button
                  type="button"
                  className="switch"
                  role="switch"
                  aria-checked={!form.disabled}
                  aria-label={labels.enabled}
                  disabled={daemon && busy}
                  onClick={() => setForm((current) => ({ ...current, disabled: !current.disabled }))}
                >
                  <span />
                </button>
              </label>
              <label className="field">
                <span className="field-label">{labels.protocol}</span>
                <DesktopSelect
                  ariaLabel={labels.protocol}
                  value={form.protocolMode}
                  placeholder={labels.legacy}
                  disabled={daemon && busy}
                  options={[
                    { value: "legacy", label: labels.legacy },
                    { value: "modern", label: labels.modern },
                  ]}
                  onChange={(value) => setForm((current) => ({
                    ...current,
                    protocolMode: value as MCPProtocolMode,
                  }))}
                />
              </label>
            </div>

            <DraftBar
              labels={labels.draftBar}
              dirty={dirty}
              saving={busy}
              invalid={invalid}
              effect={daemon ? mcpCopy.saveEffect : running ? labels.effectMcpStopped : labels.effectMcpNextStart}
              onSave={saveConfig}
              onDiscard={discard}
              pending={pending}
            />

            {workspace && selectedId ? (
              <>
                <h5 className="subhead">{runtimeState}</h5>
                <div className="extensions-runtime-row">
                  {!daemon && <span className={`badge ${running ? "tone-ok" : ""} mono`}>
                    {selectedStatus?.protocolVersion || selectedConfig?.protocolMode || "legacy"}
                  </span>}
                  <span className="toolbar-spacer" />
                  {running && (
                    <Button
                      variant="ghost"
                      size="sm"
                      icon={<Icon name="refresh" size={13} />}
                      disabled={busy}
                      onClick={() => void refreshTools()}
                    >
                      {labels.refresh}
                    </Button>
                  )}
                  <Button
                    variant={running ? "secondary" : "primary"}
                    size="sm"
                    icon={<Icon name={running ? "stop" : "send"} size={13} />}
                    // A project server that was started while the workspace was trusted keeps running
                    // after trust is withdrawn, so Stop stays available; only Start is refused. Core starts
                    // the saved entry, so an unsaved switch in the form does not decide this.
                    disabled={busy || (!running && (Boolean(daemon ? configs.find((c) => c.id === selectedId)?.disabled : selectedConfig?.disabled) || selectedBlocked))}
                    title={!running && selectedBlocked ? labels.trustRequired : undefined}
                    onClick={() => void toggleServer()}
                  >
                    {running ? labels.stop : labels.start}
                  </Button>
                </div>

                {(selectedBlocked || startRefused) && (
                  <p className="extensions-note" role="status">
                    <Icon name="lock" size={13} />
                    <span>{labels.trustRequired}</span>
                    <span className="toolbar-spacer" />
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={trusting}
                      onClick={() => {
                        clearStartRefused();
                        onTrust();
                      }}
                    >
                      {trusting ? labels.trustingWorkspace : labels.trustWorkspace}
                    </Button>
                  </p>
                )}

                <dl className="extensions-stats">
                  {!daemon && <>
                    <div><dt>{labels.pid}</dt><dd className="mono">{selectedStatus?.pid || "—"}</dd></div>
                    <div><dt>{labels.pending}</dt><dd className="mono">{selectedStatus?.pendingRequests ?? 0}</dd></div>
                  </>}
                  <div><dt>{labels.tools}</dt><dd className="mono">{selectedStatus?.tools ?? 0}</dd></div>
                </dl>

                {selectedStatus?.lastError && (
                  <p className="extensions-error">
                    <Icon name="failed" size={13} />
                    <span><strong>{labels.lastError}</strong> {selectedStatus.lastError}</span>
                  </p>
                )}

                <MCPToolList
                  labels={labels}
                  tools={selectedTools}
                  overrides={selectedOverrides}
                  scope={selectedScope}
                  daemon={daemon}
                  trusted={trusted}
                  busy={busy}
                  onSetPermission={(toolName, permission) => void setToolPermission(toolName, permission)}
                />
              </>
            ) : !selectedId && !creating ? (
              <div className="empty-state">
                <Icon name="mcp" size={22} />
                <h3>{labels.selectServer}</h3>
                <p>{labels.noAutoStart}</p>
              </div>
            ) : null}
          </div>
        )}
      </div>

      <Dialog
        open={deleteOpen}
        title={labels.deleteTitle}
        description={labels.deleteBody}
        onOpenChange={setDeleteOpen}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setDeleteOpen(false)}>{labels.cancel}</Button>
            <Button variant="danger" size="sm" disabled={busy} onClick={() => void deleteConfig()}>{labels.delete}</Button>
          </>
        }
      />
    </>
  );
}
