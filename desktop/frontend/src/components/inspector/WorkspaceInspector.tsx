import { lazy, type FormEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { LSPWorkspaceStatus } from "../../lib/lsp-status";
import type {
  Health,
  LSPDiagnostic,
  RuntimeEvent,
  SessionCheckpoint,
  SubagentNode,
} from "../../types";
import { Button } from "../primitives/Button";
import type { SelectOption } from "../primitives/Select";
import { ChecksPanel } from "./ChecksPanel";
import { FilesPanel } from "./FilesPanel";
import { Inspector } from "./Inspector";
import { InspectorSection } from "./Section";
import { VerificationSection } from "./SessionAuthoritySections";
import { TaskStatePanel } from "./TaskStatePanel";
import { HostMemorySection, WindowPane } from "./WindowPane";
import type { InspectorLabels, InspectorPolicy, InspectorSubjectHead, InspectorTab, PolicyCeiling } from "./inspector-types";

type Props = {
  tab: InspectorTab;
  external?: boolean;
  events: RuntimeEvent[];
  modelRef: string;
  models: SelectOption[];
  // Shown when modelRef is not one of models (none configured, or a pinned model that is unavailable).
  modelPlaceholder: string;
  policy: InspectorPolicy;
  // The selected agent's ceiling; without it every grant stays available.
  agentCeiling?: PolicyCeiling;
  maxSteps: number;
  health?: Health;
  pressure: number;
  command: string;
  lspCommand: string;
  lspArgs: string;
  lspLanguage: string;
  lspStatus: LSPWorkspaceStatus;
  lspDiagnosticPath: string;
  lspDiagnostics: LSPDiagnostic[];
  lspDiagnosticsState?: "not-running" | "not-published" | "stale" | "clean" | "published" | "";
  subagents: SubagentNode[];
  subagentsIncomplete?: boolean;
  checkpoints: SessionCheckpoint[];
  // The open workspace path: the Files tree and the terminal restart when it changes.
  workspace: string;
  workspaceGeneration?: number;
  workspaceOpen: boolean;
  /** Whether a session works in the project checkout, whose tree the Files page shows (FilesPanel). */
  editsHere: (sessionId: string) => boolean;
  selectedSessionId: string;
  /** The selected session's durable status (Core's), for what the task pane says about it. */
  sessionStatus?: string;
  /** The subject session as the header shows it; absent when the subject is the project. */
  subject?: InspectorSubjectHead;
  running: boolean;
  busy: boolean;
  // The global configuration digest: the Checks panel re-reads when it changes (trust adds checks).
  configKey: string;
  trusted?: boolean;
  trusting: boolean;
  labels: AppCopy;
  onTabChange: (tab: InspectorTab) => void;
  onClose: () => void;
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
  onTrustWorkspace: () => void;
  onPinnedChange: (pinned: boolean) => void;
  onOpenSubject: () => void;
  /** Opens a file of the project checkout in the IDE (the Files page, CP-F09). */
  onOpenFile?: (path: string) => void;
};

export function WorkspaceInspector({
  tab,
  external,
  events,
  modelRef,
  models,
  modelPlaceholder,
  policy,
  agentCeiling,
  maxSteps,
  health,
  pressure,
  command,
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
  checkpoints,
  workspace,
  workspaceOpen,
  editsHere,
  selectedSessionId,
  sessionStatus,
  subject,
  running,
  busy,
  configKey,
  trusted,
  trusting,
  labels,
  onTabChange,
  onClose,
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
  onTrustWorkspace,
  onPinnedChange,
  onOpenSubject,
  onOpenFile,
}: Props) {
  const needsTrust = Boolean(selectedSessionId) && trusted === false;
  return (
    <Inspector
      tab={external ? "files" : tab}
      filesOnly={external}
      events={events}
      modelRef={modelRef}
      models={models}
      policy={policy}
      agentCeiling={agentCeiling}
      maxSteps={maxSteps}
      command={command}
      lspCommand={lspCommand}
      lspArgs={lspArgs}
      lspLanguage={lspLanguage}
      lspStatus={lspStatus}
      lspDiagnosticPath={lspDiagnosticPath}
      lspDiagnostics={lspDiagnostics}
      lspDiagnosticsState={lspDiagnosticsState}
      subagents={subagents}
      subagentsIncomplete={subagentsIncomplete}
      workspaceGeneration={workspaceGeneration}
      workspaceOpen={workspaceOpen}
      selectedSessionId={selectedSessionId}
      running={running}
      busy={busy}
      taskPanel={
        <TaskStatePanel
          pane="task"
          sessionId={selectedSessionId}
          running={running}
          events={events}
          labels={labels}
          onOpenTask={onOpenSubagent}
          sessionStatus={sessionStatus}
        />
      }
      filesPanel={<FilesPanel workspace={workspace} workspaceOpen={workspaceOpen} editsHere={editsHere} labels={labels} onOpenFile={onOpenFile} />}
      windowPanel={
        <WindowPane
          sessionId={selectedSessionId}
          running={running}
          events={events}
          checkpoints={checkpoints}
          labels={labels}
          configKey={configKey}
          trustNotice={needsTrust ? (
            <InspectorSection title={labels.ctxWindowTitle}>
              <p className="tp-pane-muted" role="status">{labels.ctxTrustRequired}</p>
              <Button size="sm" variant="secondary" disabled={trusting} onClick={onTrustWorkspace}>
                {trusting ? labels.mcpTrusting : labels.mcpTrustWorkspace}
              </Button>
            </InspectorSection>
          ) : undefined}
        />
      }
      hostMemory={<HostMemorySection health={health} pressure={pressure} labels={labels} />}
      checksPanel={
        <>
          {!needsTrust && <VerificationSection sessionId={selectedSessionId} events={events} labels={labels} configKey={configKey} />}
          <ChecksPanel
            verificationBlocked={needsTrust}
            sessionId={selectedSessionId}
            events={events}
            configKey={configKey}
            trusting={trusting}
            labels={labels}
            onTrust={onTrustWorkspace}
          />
        </>
      }
      subject={subject}
      labels={{ ...labels, noModels: modelPlaceholder } satisfies InspectorLabels}
      onTabChange={onTabChange}
      onClose={onClose}
      onModelChange={onModelChange}
      onOpenProviders={onOpenProviders}
      onPolicyChange={onPolicyChange}
      onMaxStepsChange={onMaxStepsChange}
      onCommandChange={onCommandChange}
      onLSPCommandChange={onLSPCommandChange}
      onLSPArgsChange={onLSPArgsChange}
      onLSPLanguageChange={onLSPLanguageChange}
      onLSPDiagnosticPathChange={onLSPDiagnosticPathChange}
      onRefreshLSPDiagnostics={onRefreshLSPDiagnostics}
      onStartLSP={onStartLSP}
      onStopLSP={onStopLSP}
      onOpenSubagent={onOpenSubagent}
      onRunShell={onRunShell}
      onPinnedChange={onPinnedChange}
      onOpenSubject={onOpenSubject}
    />
  );
}
