/*
 * The Agents workspace's inspector (run, files, LSP, subagents, checkpoints) for its subject: the session
 * it is pinned to, else the current thread or new task (module-2-agents DESIGN §8). It reads only the
 * fields it names, so the window can hand it its own props whole.
 */
import type { ComponentProps, FormEvent } from "react";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { WorkspaceInspector } from "../components/inspector/WorkspaceInspector";
import { sessionRuntime } from "../lib/session-runtime";
import { sessionUI } from "../lib/session-ui";
import type { RuntimeEvent, Session } from "../types";
import { workbench } from "../workbench/store/store";
import type { InspectorSubject } from "./hooks/useInspectorSubject";
import { isExternal } from "./hooks/useHarness";
import { pickerPlaceholder, type ConfiguredModelOption } from "./model-selection";
import type { WorkspaceRoute } from "./workspace-route";

/** What follows the subject rather than the thread in front; the props below supply it. */
type SubjectFields = "events" | "selectedSessionId" | "subject" | "subagents" | "subagentsIncomplete" | "checkpoints" | "running" | "onRunShell" | "onPinnedChange" | "onOpenSubject";

type Props = Omit<ComponentProps<typeof WorkspaceInspector>, "tab" | "models" | "modelPlaceholder" | "workspaceOpen" | "editsHere" | "onTabChange" | "onClose" | SubjectFields> & {
  inspectorTab: InspectorTab;
  configuredModels: ConfiguredModelOption[];
  inspectorSubject: InspectorSubject;
  /** The subject session's runtime events. */
  inspectorEvents: RuntimeEvent[];
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  /** Whether the thread in front is running (its conversation knows best). */
  frontRunning: boolean;
  onInspectorTabChange: (tab: InspectorTab) => void;
  onInspectorOpenChange: (open: boolean) => void;
  onRunShell: (event: FormEvent<HTMLFormElement>, sessionId: string) => void;
  onSetRoute: (route: WorkspaceRoute) => void;
};

export function AgentsInspector(props: Props) {
  const { labels, configuredModels, inspectorSubject: subject } = props;
  const models = configuredModels.map((item) => ({
    value: item.ref,
    label: item.label,
    description: item.description,
    group: item.group,
    badge: item.missingSecret ? labels.missingProviderKey : item.isDefault ? labels.defaultModel : undefined,
    badgeTone: item.missingSecret ? "warning" as const : "default" as const,
  }));
  const subjectSession = subject.sessionId ? props.sessions.find((session) => session.id === subject.sessionId) : undefined;
  return (
    <WorkspaceInspector
      tab={props.inspectorTab}
      external={subjectSession ? isExternal(subjectSession) : Boolean(subject.sessionId || props.external)}
      events={props.inspectorEvents}
      modelRef={props.modelRef}
      models={models}
      modelPlaceholder={pickerPlaceholder(props.modelRef, configuredModels, labels)}
      policy={props.policy}
      agentCeiling={props.agentCeiling}
      maxSteps={props.maxSteps}
      health={props.health}
      pressure={props.pressure}
      command={props.command}
      lspCommand={props.lspCommand}
      lspArgs={props.lspArgs}
      lspLanguage={props.lspLanguage}
      lspStatus={props.lspStatus}
      lspDiagnosticPath={props.lspDiagnosticPath}
      lspDiagnostics={props.lspDiagnostics}
      lspDiagnosticsState={props.lspDiagnosticsState}
      subagents={subject.subagents}
      subagentsIncomplete={subject.subagentsIncomplete}
      checkpoints={subject.checkpoints}
      workspace={props.workspace}
      workspaceGeneration={props.workspaceGeneration}
      editsHere={(sessionId) => {
        const session = props.sessions.find((candidate) => candidate.id === sessionId);
        return session !== undefined && sessionRuntime(session, props.workspace).kind === "local";
      }}
      workspaceOpen={Boolean(props.workspace)}
      selectedSessionId={subject.sessionId}
      sessionStatus={subjectSession?.status}
      running={subject.elsewhere ? props.activeRunIds.has(subject.sessionId) : props.frontRunning}
      subject={subjectSession && { title: sessionUI(subjectSession).title, pinned: subject.pinned, elsewhere: subject.elsewhere }}
      busy={props.busy}
      configKey={props.configKey}
      trusting={props.trusting}
      labels={labels}
      onTabChange={props.onInspectorTabChange}
      onClose={() => props.onInspectorOpenChange(false)}
      onModelChange={props.onModelChange}
      onOpenProviders={props.onOpenProviders}
      onPolicyChange={props.onPolicyChange}
      onMaxStepsChange={props.onMaxStepsChange}
      onCommandChange={props.onCommandChange}
      onLSPCommandChange={props.onLSPCommandChange}
      onLSPDiagnosticPathChange={props.onLSPDiagnosticPathChange}
      onRefreshLSPDiagnostics={props.onRefreshLSPDiagnostics}
      onLSPArgsChange={props.onLSPArgsChange}
      onLSPLanguageChange={props.onLSPLanguageChange}
      onStartLSP={props.onStartLSP}
      onStopLSP={props.onStopLSP}
      onOpenSubagent={props.onOpenSubagent}
      onTrustWorkspace={props.onTrustWorkspace}
      onRunShell={(event) => props.onRunShell(event, subject.sessionId)}
      onPinnedChange={(pinned) => workbench.dispatch({ type: "inspectorPin", sessionId: pinned ? subject.sessionId : "" })}
      onOpenSubject={() => props.onSetRoute({ kind: "thread", sessionId: subject.sessionId })}
      onOpenFile={props.onOpenFile}
    />
  );
}
