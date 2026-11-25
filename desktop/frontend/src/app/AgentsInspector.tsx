/*
 * The Agents workspace's inspector (run, files, LSP, subagents, checkpoints) for the current thread or
 * new task. It reads only the fields it names, so the window can hand it its own props whole.
 */
import type { ComponentProps } from "react";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { WorkspaceInspector } from "../components/inspector/WorkspaceInspector";
import { pickerPlaceholder, type ConfiguredModelOption } from "./model-selection";

type Props = Omit<ComponentProps<typeof WorkspaceInspector>, "tab" | "models" | "modelPlaceholder" | "workspaceOpen" | "onTabChange" | "onClose"> & {
  inspectorTab: InspectorTab;
  configuredModels: ConfiguredModelOption[];
  onInspectorTabChange: (tab: InspectorTab) => void;
  onInspectorOpenChange: (open: boolean) => void;
};

export function AgentsInspector(props: Props) {
  const { labels, configuredModels } = props;
  const models = configuredModels.map((item) => ({
    value: item.ref,
    label: item.label,
    description: item.description,
    group: item.group,
    badge: item.missingSecret ? labels.missingProviderKey : item.isDefault ? labels.defaultModel : undefined,
    badgeTone: item.missingSecret ? "warning" as const : "default" as const,
  }));
  return (
    <WorkspaceInspector
      tab={props.inspectorTab}
      events={props.events}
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
      subagents={props.subagents}
      checkpoints={props.checkpoints}
      workspace={props.workspace}
      workspaceOpen={Boolean(props.workspace)}
      selectedSessionId={props.selectedSessionId}
      running={props.running}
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
      onRunShell={props.onRunShell}
      onTrustWorkspace={props.onTrustWorkspace}
    />
  );
}
