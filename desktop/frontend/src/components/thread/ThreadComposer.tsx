import type { FormEvent, ReactNode, Ref } from "react";
import type { AgentEffort, AgentPolicy, SessionRuntimeView } from "../../types";
import type { PickerOption } from "../composer/ComposerPickers";
import { Composer, type ComposerAgent, type ComposerCopy } from "../composer/Composer";
import type { QuoteChips } from "../composer/SelectionQuotes";
import { EnvironmentStrip } from "../composer/EnvironmentStrip";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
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
  /** When set (e.g. child sessions, SR-09), replaces interactive follow-up input with a read-only notice while keeping Stop. */
  readOnlyHint?: string;
  /** One line above the card, about what it would send. */
  notice?: ReactNode;
  /** Floats over the transcript's last lines (the way back to its end). */
  overlay?: ReactNode;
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
  readOnlyHint,
  notice,
  overlay,
  onCancel,
  onSubmit,
}: Props) {
  if (readOnlyHint) {
    return (
      <div className="composer-dock">
        {overlay}
        <div className="composer composer-thread composer-readonly">
          <EnvironmentStrip
            variant="thread"
            copy={copy}
            projectName={projectName}
            projectPath={projectPath}
            runtime={runtime}
          />
          <div className="composer-card composer-readonly-bar" role="status">
            <p className="thread-outcome-hint">{readOnlyHint}</p>
            {running && (
              <Button size="sm" variant="secondary" icon={<Icon name="stop" size={13} />} disabled={busy} onClick={onCancel}>
                {copy.stop}
              </Button>
            )}
          </div>
        </div>
      </div>
    );
  }
  return (
    <div className="composer-dock">
      {overlay}
      {notice}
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
