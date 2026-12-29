import type { MCPConfig, MCPProtocolMode } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import type { ExtensionsLabels } from "./extensions-types";
import { MCPToolList } from "./MCPToolList";
import { MCPConnectionFields } from "./MCPConnectionFields";
import { daemonMCPFormProblem } from "./daemon-mcp-form";
import type { MCPWorkspaceController } from "./useMCPWorkspaceController";
import { DraftBar } from "../settings/DraftBar";
import { ExpandList, ExpandRow, useFolded } from "../settings/ExpandRow";
import { SettingSection, SettingSwitch } from "../settings/SettingRow";

type Props = {
  workspace: string;
  labels: ExtensionsLabels;
  controller: MCPWorkspaceController;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  trusting: boolean;
  onTrust: () => void;
};

/** MCP pane: the servers in force, each a row that opens to its connection, its tools and its state. */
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
  const [folded, setFolded] = useFolded({ count: configs.length, held: dirty, asking: pending !== null });
  if (controller.initialRead === "loading") return <p className="setting-waiting" role="status">{labels.loading}</p>;
  if (controller.initialRead === "failed") return (
    <div className="pane-toolbar"><Button size="sm" onClick={() => void readConfigs()}>{mcpCopy.readAgain}</Button></div>
  );
  const running = Boolean(selectedStatus?.running);
  const isNew = creating && !selectedId;
  const problem = daemon ? daemonMCPFormProblem(form, scopedMaskedConfig, secretEdits) : !form.command.trim() ? "commandRequired" : undefined;
  const invalid = !form.id.trim() ? labels.mcpIdRequired : problem === "commandRequired" ? labels.mcpCommandRequired : problem && mcpCopy[problem];
  // A project server that was started while the workspace was trusted keeps running after trust is
  // withdrawn, so Stop stays available; only Start is refused. Core starts the saved entry, so an
  // unsaved switch in the form does not decide this.
  const startBlocked = !running && (Boolean(daemon ? configs.find((config) => config.id === selectedId)?.disabled : selectedConfig?.disabled) || selectedBlocked);

  const rowState = (config: MCPConfig) => {
    const status = statusById.get(config.id);
    if (config.blockedByTrust) return { tone: "is-warn", text: labels.trustRequired };
    if (status?.running && (daemon || !config.disabled)) return { tone: "is-ok", text: labels.running };
    if (status?.lastError) return { tone: "is-bad", text: labels.lastError };
    if (config.disabled) return { tone: "", text: labels.disabled };
    return { tone: "", text: daemon && !status ? mcpCopy.runtimeUnknown : labels.stopped };
  };
  const rowMeta = (config: MCPConfig) => {
    const project = (config.scope ?? (projectConfigs.some((item) => item.id === config.id) ? "project" : "global")) === "project";
    return `${config.id} · ${project ? labels.projectSource : labels.globalSource} · ${statusById.get(config.id)?.tools ?? 0} ${labels.tools}`;
  };

  const fields = (
    <div className="extensions-form">
      {maskedConfig?.shadowed && <p className="extensions-note" role="note"><span>{mcpCopy.shadowed}</span></p>}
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
        <div className="field extensions-enabled">
          <span className="field-label">{labels.enabled}</span>
          <SettingSwitch
            checked={!form.disabled}
            label={labels.enabled}
            disabled={daemon && busy}
            onChange={(next) => setForm((current) => ({ ...current, disabled: !next }))}
          />
        </div>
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
    </div>
  );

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
        {daemon && <IconButton size="sm" icon={<Icon name="refresh" size={14} />} label={mcpCopy.readAgain} disabled={busy} onClick={() => void readConfigs()} />}
      </div>

      {daemonMutation && (
        <p className="setting-note" role="status">
          <strong>{mcpCopy.saved}</strong> {daemonMutation.reload.required ? mcpCopy.reloadRequired : mcpCopy.noReload}
        </p>
      )}

      {isNew && <SettingSection title={labels.addServer}><div className="extensions-new">{fields}</div></SettingSection>}

      <SettingSection
        title={labels.mcpServers}
        count={configs.length}
        actions={!isNew && <Button size="sm" variant="ghost" icon={<Icon name="plus" size={13} />} onClick={beginNew}>{labels.addServer}</Button>}
        note={labels.noAutoStart}
      >
        {configs.length === 0 ? <p className="setting-empty">{labels.noServers}</p> : (
          <ExpandList label={labels.mcpServers}>
            {configs.map((config) => {
              const current = config.id === selectedId;
              const open = current && !folded;
              const state = rowState(config);
              return (
                <ExpandRow
                  key={config.id}
                  open={open}
                  onToggle={() => {
                    setFolded(open);
                    if (!open) select(config.id);
                  }}
                  tile={<Icon name="mcp" size={15} />}
                  title={config.name || config.id}
                  meta={rowMeta(config)}
                  state={<span className={`setting-state ${state.tone}`}>{state.text}</span>}
                  unsaved={current && dirty ? labels.draftBar.draftUnsaved : undefined}
                  actions={open && (
                    <>
                      {workspace && running && (
                        <IconButton size="sm" icon={<Icon name="refresh" size={14} />} label={labels.refresh} disabled={busy} onClick={() => void refreshTools()} />
                      )}
                      {selectedScopedConfig && (
                        <IconButton size="sm" className="is-danger" icon={<Icon name="delete" size={14} />} label={labels.delete} disabled={busy} onClick={() => setDeleteOpen(true)} />
                      )}
                      {workspace && (
                        <Button size="sm" disabled={busy || startBlocked} title={!running && selectedBlocked ? labels.trustRequired : undefined} onClick={() => void toggleServer()}>
                          {running ? labels.stop : labels.start}
                        </Button>
                      )}
                    </>
                  )}
                >
                  {workspace && (selectedBlocked || startRefused) && (
                    <p className="extensions-note" role="status">
                      <Icon name="lock" size={13} />
                      <span>{labels.trustRequired}</span>
                      <Button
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
                  {selectedStatus?.lastError && (
                    <p className="extensions-note is-error">
                      <Icon name="failed" size={13} />
                      <span><strong>{labels.lastError}</strong> {selectedStatus.lastError}</span>
                    </p>
                  )}
                  {inherited && <p className="extensions-quiet">{daemon && maskedConfig?.scope === "workspace" ? labels.projectSource : labels.inherited}</p>}
                  {fields}
                  {workspace && (
                    <>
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
                      {!daemon && (
                        <p className="extensions-quiet mono">
                          {[selectedStatus?.protocolVersion || selectedConfig?.protocolMode || "legacy", `${labels.pid} ${selectedStatus?.pid || "—"}`, `${labels.pending} ${selectedStatus?.pendingRequests ?? 0}`].join(" · ")}
                        </p>
                      )}
                    </>
                  )}
                </ExpandRow>
              );
            })}
          </ExpandList>
        )}
      </SettingSection>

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
