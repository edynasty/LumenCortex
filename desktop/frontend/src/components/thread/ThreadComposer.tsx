import type { FormEvent, ReactNode, Ref } from "react";
import type { AgentEffort, AgentPolicy, SessionRuntimeView } from "../../types";
import type { PickerOption } from "../composer/ComposerPickers";
import { Composer, type ComposerAgent, type ComposerCopy } from "../composer/Composer";
import type { QuoteChips } from "../composer/SelectionQuotes";
import { EnvironmentStrip } from "../composer/EnvironmentStrip";
import type { SettingsPane } from "../settings/SettingsView";

type Props = {
  runtime: SessionRuntimeView;
  copy: ComposerCopy;
  /** The open project, shown as a read-only label in the environment strip. */
  projectName: string;
  projectPath: string;
  modelRef: string;
  models: PickerOption[];
  modelPending?: boolean;
  recentModelRefs: string[];
  onOpenSettings: (pane: SettingsPane) => void;
  effort?: AgentEffort;
  effortOptions: string[];
  agent: ComposerAgent;
  policy: AgentPolicy;
  // The thread's delegation grant control; absent where a thread cannot hold one.
  delegationControl?: ReactNode;
  contextPaths: string[];
  goal: string;
  running: boolean;
  busy: boolean;
  textareaRef: Ref<HTMLTextAreaElement>;
  onGoalChange: (value: string) => void;
  onModelChange: (value: string) => void;
  onPolicyChange: (policy: AgentPolicy) => void;
  onEffortChange: (effort: AgentEffort | undefined) => void;
  onPickContextFiles: () => void;
  onPickContextFolder: () => void;
  onRemoveContextPath: (path: string) => void;
  /** ⌘L's editor selection excerpts (DT-D12); only the IDE's Agent panel has any. */
  quotes?: QuoteChips;
  onCancel: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
};

// The follow-up composer: the shared Composer card docked at the thread's foot. The session's
// runtime identity rides in the strip above the input, read-only — the execution environment was
// chosen at session creation and never switches mid-session (ADR-0005).
export function ThreadComposer({
  runtime,
  copy,
  projectName,
  projectPath,
  modelRef,
  models,
  modelPending,
  recentModelRefs,
  onOpenSettings,
  effort,
  effortOptions,
  agent,
  policy,
  delegationControl,
  contextPaths,
  goal,
  running,
  busy,
  textareaRef,
  onGoalChange,
  onModelChange,
  onPolicyChange,
  onEffortChange,
  onPickContextFiles,
  onPickContextFolder,
  onRemoveContextPath,
  quotes,
  onCancel,
  onSubmit,
}: Props) {
  return (
    <div className="composer-dock">
      <Composer
        variant="thread"
        copy={copy}
        value={goal}
        onValueChange={onGoalChange}
        onSubmit={onSubmit}
        textareaRef={textareaRef}
        busy={busy}
        canSubmit={Boolean(goal.trim())}
        running={running}
        onCancel={onCancel}
        contextPaths={contextPaths}
        onPickContextFiles={onPickContextFiles}
        onPickContextFolder={onPickContextFolder}
        onRemoveContextPath={onRemoveContextPath}
        quotes={quotes}
        agent={agent}
        policy={policy}
        onPolicyChange={onPolicyChange}
        delegationControl={delegationControl}
        models={models}
        modelRef={modelRef}
        modelPending={modelPending}
        onModelChange={onModelChange}
        recentModelRefs={recentModelRefs}
        onOpenSettings={onOpenSettings}
        effort={effort}
        effortOptions={effortOptions}
        onEffortChange={onEffortChange}
        environment={
          <EnvironmentStrip
            variant="thread"
            copy={copy}
            projectName={projectName}
            projectPath={projectPath}
            runtime={runtime}
          />
        }
      />
    </div>
  );
}
