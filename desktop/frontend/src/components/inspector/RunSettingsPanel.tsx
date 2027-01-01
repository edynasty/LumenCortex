import type { ChangeEvent, FormEvent } from "react";
import type { LSPWorkspaceStatus } from "../../lib/lsp-status";
import { fill } from "../../lib/i18n/fill";
import type { LSPDiagnostic, RuntimeEvent, SubagentNode } from "../../types";
import { DesktopSelect, type SelectOption } from "../primitives/Select";
import { LSPSettingsPanel } from "./LSPSettingsPanel";
import { MilestoneList } from "./MilestoneList";
import { SubagentTreePanel } from "./SubagentTreePanel";
import { InspectorSection } from "./Section";
import { POLICY_ORDER, underCeiling } from "../../app/agent-catalog";
import type { InspectorLabels, InspectorPolicy, PolicyCeiling } from "./inspector-types";

export type RunSettingsLabels = Pick<
  InspectorLabels,
  | "provider"
  | "modelSelect"
  | "modelSearch"
  | "noModelMatches"
  | "noModels"
  | "providerConfig"
  | "runSettingsNote"
  | "run"
  | "policy"
  | "readOnly"
  | "readOnlyDescription"
  | "workspace"
  | "workspaceDescription"
  | "full"
  | "fullDescription"
  | "maxSteps"
  | "maxStepsDefault"
  | "subagents"
  | "noSubagents"
  | "active"
  | "created"
  | "completed"
  | "interrupted"
  | "waiting"
  | "runningElsewhere"
  | "unknown"
  | "failed"
  | "subagentImported"
  | "subagentTreeIncomplete"
  | "subagentWithdrawn"
  | "childRecovery"
  | "terminal"
  | "shellCommand"
  | "runCommand"
  | "shellHint"
  | "activity"
  | "noActivity"
  | "milestoneAgentStarted"
  | "milestoneAgentStopped"
  | "milestoneToolCompleted"
  | "lsp"
  | "lspCommand"
  | "lspArgs"
  | "lspLanguage"
  | "lspStart"
  | "lspStop"
  | "lspNoServers"
  | "lspStateLabel"
  | "lspPid"
  | "lspServerStarted"
  | "lspLastUsed"
  | "lspDiagnosticPath"
  | "lspDiagnosticRefresh"
  | "lspNoDiagnostics"
  | "lspSeverityError"
  | "lspSeverityWarning"
  | "lspSeverityInfo"
  | "lspSeverityHint"
  | "lspLastError"
  | "milestoneApprovalRequired"
  | "milestoneApprovalGranted"
  | "milestoneSubagentStarted"
  | "milestoneSubagentStopped"
  | "milestoneWorktreeCreated"
  | "milestoneWorktreeApplied"
  | "milestoneTaskCompleted"
  | "milestoneTaskInterrupted"
  | "milestoneWorkflowAdvanced"
  | "agentCapsControls"
  | "inspectorPinnedSettings"
>;

type Props = {
  modelRef: string;
  models: SelectOption[];
  policy: InspectorPolicy;
  // The agent the next turn runs: its ceiling caps the policy exactly as it does in the composer.
  agentCeiling?: PolicyCeiling;
  maxSteps: number;
  command: string;
  running: boolean;
  events: RuntimeEvent[];
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPWorkspaceStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  lspDiagnosticsState?: "not-running" | "not-published" | "stale" | "clean" | "published" | "";
  subagents: SubagentNode[];
  subagentsIncomplete?: boolean;
  workspaceGeneration?: number;
  workspaceOpen: boolean;
  selectedSessionId: string;
  busy: boolean;
  labels: RunSettingsLabels;
  onModelChange: (value: string) => void;
  onOpenProviders: () => void;
  onPolicyChange: (value: InspectorPolicy) => void;
  onMaxStepsChange: (value: number) => void;
  onCommandChange: (value: string) => void;
  onLSPCommandChange: (value: string) => void;
  onLSPArgsChange: (value: string) => void;
  onLSPLanguageChange: (value: string) => void;
  onLSPDiagnosticPathChange: (value: string) => void;
  onRefreshLSPDiagnostics: () => void;
  onStartLSP: () => void;
  onStopLSP: () => void;
  onOpenSubagent: (sessionId: string) => void;
  onRunShell: (event: FormEvent<HTMLFormElement>) => void;
  /**
   * Whether the composer's run settings (model, permission, step budget) and the language server show.
   * They belong to the session in front, so a panel pinned to another session leaves them out.
   */
  composerSettings?: boolean;
};

// The Run pane (Demo RunPane): provider and model, permissions and the step budget, the subagent
// tree, LSP, the debug shell and the bounded event list. Every control goes straight to Core.
export function RunSettingsPanel({
  modelRef,
  models,
  policy,
  agentCeiling,
  maxSteps,
  command,
  running,
  events,
  lspCommand,
  lspArgs,
  lspLanguage,
  lspStatus,
  lspDiagnosticPath,
  lspDiagnostics,
  lspDiagnosticsState,
  subagents,
  subagentsIncomplete,
  workspaceGeneration,
  workspaceOpen,
  selectedSessionId,
  busy,
  labels,
  onModelChange,
  onOpenProviders,
  onPolicyChange,
  onMaxStepsChange,
  onCommandChange,
  onLSPCommandChange,
  onLSPArgsChange,
  onLSPLanguageChange,
  onLSPDiagnosticPathChange,
  onRefreshLSPDiagnostics,
  onStartLSP,
  onStopLSP,
  onOpenSubagent,
  onRunShell,
  composerSettings = true,
}: Props) {
  // Core runs min(grant, ceiling) (ADR-0009). The select shows what will actually run and disables
  // the grants above the ceiling with the reason, so the inspector cannot promise more than Core does.
  const ceiling = underCeiling(POLICY_ORDER, policy, agentCeiling?.policy ?? "full");
  const capReason = agentCeiling
    ? fill(labels.agentCapsControls, { agent: agentCeiling.label })
    : undefined;

  return (
    <div className="tp-pane">
      {!composerSettings && <p className="tp-pane-muted">{labels.inspectorPinnedSettings}</p>}
      {composerSettings && (
        <InspectorSection title={labels.provider}>
          <label className="field">
            <span className="field-label">{labels.modelSelect}</span>
            <DesktopSelect
              ariaLabel={labels.modelSelect}
              value={modelRef}
              placeholder={labels.noModels}
              options={models}
              search={{
                ariaLabel: labels.modelSearch,
                placeholder: labels.modelSearch,
                emptyLabel: labels.noModelMatches,
              }}
              onChange={onModelChange}
              popoverPlacement="bottom"
              className="tp-select"
            />
          </label>
          <button className="link-btn" type="button" onClick={onOpenProviders}>
            {labels.providerConfig}
          </button>
          <p className="tp-pane-muted">{labels.runSettingsNote}</p>
        </InspectorSection>
      )}

      {composerSettings && (
        <InspectorSection title={labels.run}>
          <label className="field">
            <span className="field-label">{labels.policy}</span>
            <DesktopSelect
              ariaLabel={labels.policy}
              value={ceiling.effective}
              placeholder={labels.workspace}
              options={[
                { value: "read-only", label: labels.readOnly, description: labels.readOnlyDescription },
                { value: "workspace", label: labels.workspace, description: labels.workspaceDescription },
                { value: "full", label: labels.full, description: labels.fullDescription },
              ].map((option) => (ceiling.allowed.includes(option.value as InspectorPolicy)
                ? option
                : { ...option, disabled: true, disabledReason: capReason }))}
              onChange={(value) => onPolicyChange(value as InspectorPolicy)}
              popoverPlacement="bottom"
              className="tp-select"
            />
          </label>
          <label className="field">
            <span className="field-label">{labels.maxSteps}</span>
            <input
              className="input"
              type="number"
              min={1}
              max={1_000_000}
              aria-label={labels.maxSteps}
              placeholder={labels.maxStepsDefault}
              value={maxSteps || ""}
              onChange={({ currentTarget: input }) => {
                if (input.validity.badInput) return;
                onMaxStepsChange(input.value === "" ? 0 : Math.min(Number(input.max), Math.max(1, Math.trunc(input.valueAsNumber))));
              }}
            />
          </label>
        </InspectorSection>
      )}

      {selectedSessionId && (
        <SubagentTreePanel
          nodes={subagents}
          incomplete={subagentsIncomplete}
          parentId={selectedSessionId}
          workspaceGeneration={workspaceGeneration}
          labels={{
            title: labels.subagents,
            empty: labels.noSubagents,
            active: labels.active,
            created: labels.created,
            completed: labels.completed,
            interrupted: labels.interrupted,
            waiting: labels.waiting,
            runningElsewhere: labels.runningElsewhere,
            unknown: labels.unknown,
            failed: labels.failed,
            imported: labels.subagentImported,
            incomplete: labels.subagentTreeIncomplete,
            withdrawn: labels.subagentWithdrawn,
            childRecovery: labels.childRecovery,
          }}
          onOpenSession={onOpenSubagent}
        />
      )}

      {composerSettings && (
        <LSPSettingsPanel
          command={lspCommand}
          args={lspArgs}
          language={lspLanguage}
          status={lspStatus}
          diagnosticPath={lspDiagnosticPath}
          diagnostics={lspDiagnostics}
          diagnosticsState={lspDiagnosticsState}
          busy={busy}
          workspaceOpen={workspaceOpen}
          labels={labels}
          onCommandChange={onLSPCommandChange}
          onArgsChange={onLSPArgsChange}
          onLanguageChange={onLSPLanguageChange}
          onDiagnosticPathChange={onLSPDiagnosticPathChange}
          onRefreshDiagnostics={onRefreshLSPDiagnostics}
          onStart={onStartLSP}
          onStop={onStopLSP}
        />
      )}

      <InspectorSection title={labels.terminal}>
        <form className="shell-form" onSubmit={onRunShell}>
          <textarea
            className="mono"
            aria-label={labels.shellCommand}
            value={command}
            rows={4}
            onChange={(event: ChangeEvent<HTMLTextAreaElement>) => onCommandChange(event.target.value)}
            disabled={!selectedSessionId || running}
          />
          <button
            className="btn btn-sm btn-secondary"
            type="submit"
            disabled={busy || !selectedSessionId || running || !command.trim()}
          >
            {labels.runCommand}
          </button>
        </form>
        <p className="tp-pane-muted">{labels.shellHint}</p>
      </InspectorSection>

      <InspectorSection title={labels.activity}>
        <MilestoneList
          events={events}
          labels={{
            empty: labels.noActivity,
            agentStarted: labels.milestoneAgentStarted,
            agentStopped: labels.milestoneAgentStopped,
            toolCompleted: labels.milestoneToolCompleted,
            approvalRequired: labels.milestoneApprovalRequired,
            approvalGranted: labels.milestoneApprovalGranted,
            subagentStarted: labels.milestoneSubagentStarted,
            subagentStopped: labels.milestoneSubagentStopped,
            worktreeCreated: labels.milestoneWorktreeCreated,
            worktreeApplied: labels.milestoneWorktreeApplied,
            taskCompleted: labels.milestoneTaskCompleted,
            taskInterrupted: labels.milestoneTaskInterrupted,
            workflowAdvanced: labels.milestoneWorkflowAdvanced,
          }}
        />
      </InspectorSection>
    </div>
  );
}
