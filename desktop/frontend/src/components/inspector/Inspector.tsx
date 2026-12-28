import type { FormEvent, ReactNode } from "react";
import type { LSPWorkspaceStatus } from "../../lib/lsp-status";
import { fill } from "../../lib/i18n/fill";
import type { LSPDiagnostic, RuntimeEvent, SubagentNode } from "../../types";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import type { SelectOption } from "../primitives/Select";
import { RunSettingsPanel } from "./RunSettingsPanel";
import type { InspectorLabels, InspectorPolicy, InspectorSubjectHead, InspectorTab, PolicyCeiling } from "./inspector-types";
import { ContributionBoundary } from "../primitives/ContributionBoundary";

type Props = {
  tab: InspectorTab;
  filesOnly?: boolean;
  events: RuntimeEvent[];
  modelRef: string;
  models: SelectOption[];
  policy: InspectorPolicy;
  // The selected agent's ceiling; without it every grant stays available.
  agentCeiling?: PolicyCeiling;
  maxSteps: number;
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
  workspaceGeneration?: number;
  workspaceOpen: boolean;
  selectedSessionId: string;
  running: boolean;
  busy: boolean;
  // The Task, Window and Checks panes; each loads and edits its own data.
  taskPanel: ReactNode;
  filesPanel: ReactNode;
  windowPanel: ReactNode;
  checksPanel: ReactNode;
  /** Below the run settings: the host's working memory (WindowPane's HostMemorySection). */
  hostMemory?: ReactNode;
  /** The subject session; absent when the subject is the project (nothing to pin). */
  subject?: InspectorSubjectHead;
  labels: InspectorLabels;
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
  onPinnedChange: (pinned: boolean) => void;
  /** Brings the pinned session's tab forward. */
  onOpenSubject: () => void;
};

// Inspector is the thread panel (Demo "Lumen Glass"): a compact segmented tab strip — Task ·
// Files · Window · Checks · Run — and a scrollable body of quiet sections. Legacy tab
// ids stay valid:
export function Inspector({
  tab,
  filesOnly,
  events,
  modelRef,
  models,
  policy,
  agentCeiling,
  maxSteps,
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
  workspaceOpen,
  selectedSessionId,
  running,
  busy,
  taskPanel,
  filesPanel,
  windowPanel,
  hostMemory,
  checksPanel,
  subject,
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
  onPinnedChange,
  onOpenSubject,
}: Props) {
  const tabs: { value: InspectorTab; label: string }[] = [
    { value: "task", label: labels.task },
    { value: "files", label: labels.files },
    { value: "window", label: labels.windowTab },
    { value: "checks", label: labels.checks },
    { value: "run", label: labels.run },
  ];
  const pinned = subject?.pinned === true;
  return (
    <aside className={`sheet inspector${subject ? " has-subject" : ""}${pinned ? " is-pinned" : ""}`} aria-label={labels.inspector}>
      <header className="inspector-head">
        <SegmentedControl
          size="sm"
          ariaLabel={labels.inspector}
          value={tab}
          options={filesOnly ? tabs.filter(({ value }) => value === "files") : tabs}
          onChange={onTabChange}
        />
        <IconButton label={labels.close} size="sm" icon={<Icon name="close" size={14} />} onClick={onClose} />
      </header>
      {/* The session the panel is about, with the pin beside it (VS Code's Timeline and preview lock):
          quiet while it follows the tab in front, tinted and tagged once pinned. */}
      {subject && (
        <div className="inspector-subject">
          {pinned && <span className="inspector-subject-tag">{labels.inspectorPinned}</span>}
          {subject.elsewhere ? (
            <button
              type="button"
              className="inspector-subject-title"
              aria-label={fill(labels.inspectorOpenSubject, { title: subject.title })}
              title={subject.title}
              onClick={onOpenSubject}
            >
              {subject.title}
            </button>
          ) : (
            <span className="inspector-subject-title" title={subject.title}>{subject.title}</span>
          )}
          <IconButton
            label={labels.inspectorPin}
            title={pinned ? labels.inspectorUnpinHint : labels.inspectorPinHint}
            size="sm"
            active={pinned}
            icon={<Icon name="pin" size={14} />}
            onClick={() => onPinnedChange(!pinned)}
          />
        </div>
      )}
      <div className="inspector-body">
        <ContributionBoundary region={labels.inspector} resetKeys={[tab, selectedSessionId]} labels={labels}>
        {tab === "task" && <div className="tp-pane">{taskPanel}</div>}
        {tab === "files" && filesPanel}
        {tab === "window" && windowPanel}
        {tab === "checks" && <div className="tp-pane">{checksPanel}</div>}
        {tab === "run" && (
          <RunSettingsPanel
            modelRef={modelRef}
            models={models}
            policy={policy}
            agentCeiling={agentCeiling}
            maxSteps={maxSteps}
            command={command}
            running={running}
            events={events}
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
            busy={busy}
            labels={labels}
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
            composerSettings={!subject?.elsewhere}
          />
        )}
        {tab === "run" && hostMemory && <div className="tp-pane">{hostMemory}</div>}
        </ContributionBoundary>
      </div>
    </aside>
  );
}
