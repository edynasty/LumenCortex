import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AgentPolicy } from "../../types";

export type InspectorPolicy = "read-only" | "workspace" | "full";

// The selected agent's permission ceiling as the composer sees it (ADR-0009: Core runs
// min(grant, ceiling)). `label` is the agent's display name, used in the reason a grant is disabled.
export type PolicyCeiling = { policy: AgentPolicy; label: string };

// The panes the inspector shows (Demo "Lumen Glass" thread panel): Task · Files · Window ·
// Checks · Run. The terminal is not one of them: it is the bottom panel of the window shell. The runtime event list and the debug shell are sections of Run.
export type InspectorTab = "task" | "files" | "window" | "checks" | "run";

/**
 * The inspector's subject session as its header shows it (module-2-agents/DESIGN.md §8). `elsewhere`:
 * pinned to a session other than the one in front. Absent when the subject is the project.
 */
export type InspectorSubjectHead = { title: string; pinned: boolean; elsewhere: boolean };

// Every string the inspector chrome and its panes show; copy itself lives in app-copy.ts.
export type InspectorLabels = Omit<
  Pick<
    AppCopy,
  | "inspector"
  | "regionFailedTitle"
  | "regionFailedHint"
  | "regionRetry"
  | "inspectorPin"
  | "inspectorPinHint"
  | "inspectorUnpinHint"
  | "inspectorPinned"
  | "inspectorOpenSubject"
  | "inspectorPinnedSettings"
  | "task"
  | "files"
  | "terminal"
  | "windowTab"
  | "checks"
  | "run"
  | "close"
  | "provider"
  | "modelSelect"
  | "modelSearch"
  | "noModelMatches"
  | "noModels"
  | "providerConfig"
  | "runSettingsNote"
  | "policy"
  | "readOnly"
  | "readOnlyDescription"
  | "workspace"
  | "workspaceDescription"
  | "full"
  | "fullDescription"
  | "maxSteps"
  | "maxStepsDefault"
  | "runtime"
  | "workingMemory"
  | "softBudget"
  | "hardBudget"
  | "maxAgents"
  | "inspectorCheckpoints"
  | "inspectorNoCheckpoints"
  | "shellCommand"
  | "runCommand"
  | "shellHint"
  | "activity"
  | "noActivity"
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
  | "milestoneAgentStarted"
  | "milestoneAgentStopped"
  | "milestoneToolCompleted"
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
  >,
  "noModels"
> & {
  // The model picker placeholder is computed at runtime (no model configured, or a pinned model
  // that is unavailable), so it is a plain string rather than a copy key.
  noModels: string;
};
