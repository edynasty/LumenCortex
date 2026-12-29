import {
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  type FormEvent,
  type ReactNode,
  type Ref,
} from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { AgentEffort, AgentPolicy } from "../../types";
import { agentDescription, agentName, POLICY_ORDER, underCeiling, type ComposerAgent } from "../../app/agent-catalog";
import { AUTO_EFFORT, EFFORT_LABEL_KEY } from "../../app/model-selection";
import { ContextAttachments, ContextAttachTrigger } from "./ContextAttachments";
import { SelectionQuotes, type QuoteChips } from "./SelectionQuotes";
import { ModelPicker, type ModelPickerHandle, type PickerOption } from "./ComposerPickers";
import { MenuPicker } from "./MenuPicker";
import { HarnessContext } from "../../app/hooks/useHarness";
import { HarnessOptions, HarnessStatus } from "./HarnessControls";
import { Icon } from "../primitives/Icon";
import type { SettingsPane } from "../settings/SettingsView";
import "./composer.css";

/** The composer's copy: the whole app copy plus the picker placeholder, which depends on config. */
export type ComposerCopy = AppCopy & { noModels: string };

/** Each mounted composer's model menu, by its input (CP-F06). */
const pickers = new WeakMap<HTMLTextAreaElement, () => void>();

/** Opens the model menu of the composer whose input this is; false when it has none on screen. */
export function openModelPicker(textarea: HTMLTextAreaElement | null): boolean {
  const open = textarea ? pickers.get(textarea) : undefined;
  if (!open) return false;
  open();
  return true;
}

export type { ComposerAgent };

export const COMPOSER_MAX_HEIGHT = 220;

type Props = {
  /** "new" is the new-task card; "thread" is the docked follow-up composer. */
  variant: "new" | "thread";
  copy: ComposerCopy;
  value: string;
  onValueChange: (value: string) => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  textareaRef?: Ref<HTMLTextAreaElement>;
  autoFocus?: boolean;
  busy: boolean;
  canSubmit: boolean;
  /** A run is live: the right edge becomes Stop. */
  running?: boolean;
  onCancel?: () => void;
  // Context attachments (chips row above the input; the (+) trigger opens the pick menu).
  contextPaths: string[];
  contextDisabled?: boolean;
  onPickContextFiles: () => void;
  onPickContextFolder: () => void;
  onRemoveContextPath: (path: string) => void;
  /** ⌘L's editor selection excerpts (DT-D12); only the IDE's Agent panel has any. */
  quotes?: QuoteChips;
  // The catalog agents the thread may run; the thread's pinned agent is the selection.
  agent: ComposerAgent;
  // The user's authorization policy and delegation grant; the agent's ceiling caps them in Core.
  policy: AgentPolicy;
  onPolicyChange: (policy: AgentPolicy) => void;
  delegationControl?: ReactNode;
  // Model + reasoning effort, on the right next to Send/Stop.
  models: PickerOption[];
  modelRef: string;
  modelPending?: boolean;
  onModelChange: (ref: string) => void;
  recentModelRefs: string[];
  /** Settings on a pane: the model menu ends with Models & providers, the agent menu with Agents. */
  onOpenSettings: (pane: SettingsPane) => void;
  effort?: AgentEffort;
  effortOptions: string[];
  onEffortChange: (effort: AgentEffort | undefined) => void;
  /** The environment strip attached above the input card (shared by both variants). */
  environment?: ReactNode;
  /** Replaces the send button's tooltip when the task cannot start (e.g. no project open). */
  sendTitle?: string;
};

const policyIcon: Record<AgentPolicy, "readOnly" | "permission" | "permissionFull"> = {
  "read-only": "readOnly",
  workspace: "permission",
  full: "permissionFull",
};
const effortIconByLevel: Record<AgentEffort, "idle" | "effort" | "plan" | "workflow" | "checkRun" | "autoEffort"> = {
  none: "idle",
  minimal: "effort",
  low: "effort",
  medium: "plan",
  high: "workflow",
  xhigh: "checkRun",
  max: "checkRun",
  auto: "autoEffort",
};

// The shared composer surface: one raised card with an environment tray attached above it, an auto-growing textarea, attachment chips, and
// one compact toolbar — left: attach, permission, agent, delegation; right: model, effort,
// Send/Stop. The same component renders the new-task card and the thread follow-up so both stay
// consistent.
export function Composer({
  variant,
  copy,
  value,
  onValueChange,
  onSubmit,
  textareaRef,
  autoFocus,
  busy,
  canSubmit,
  running,
  onCancel,
  contextPaths,
  contextDisabled,
  onPickContextFiles,
  onPickContextFolder,
  onRemoveContextPath,
  quotes,
  agent,
  policy,
  onPolicyChange,
  delegationControl,
  models,
  modelRef,
  modelPending,
  onModelChange,
  recentModelRefs,
  onOpenSettings,
  effort,
  effortOptions,
  onEffortChange,
  environment,
  sendTitle,
}: Props) {
  const innerTextareaRef = useRef<HTMLTextAreaElement | null>(null);
  const modelPickerRef = useRef<ModelPickerHandle>(null);
  const harness = useContext(HarnessContext);

  // The caller's ref (the app focuses the composer on new task) and the internal one share the node.
  const setTextarea = (element: HTMLTextAreaElement | null) => {
    innerTextareaRef.current = element;
    if (typeof textareaRef === "function") textareaRef(element);
    else if (textareaRef && "current" in textareaRef) {
      const mutable = textareaRef as { current: HTMLTextAreaElement | null }; // React's Ref union lost the mutable RefObject shape
      mutable.current = element;
    }
  };

  // Auto-grow within the CSS cap: the input opens at one line and grows with its content.
  useLayoutEffect(() => {
    const element = innerTextareaRef.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, COMPOSER_MAX_HEIGHT)}px`;
  }, [value]);

  // ⌘⇧M (CP-F06): the keymap's composer.pickModel opens the model menu of the composer in front, found
  // by its input; the composer itself listens to no window key.
  useEffect(() => {
    const element = innerTextareaRef.current;
    if (!element) return;
    pickers.set(element, () => modelPickerRef.current?.open());
    return () => { pickers.delete(element); };
  }, []);

  // Enter sends, Shift+Enter breaks a line. During IME composition Enter confirms the composition
  // (isComposing, or the 229 keyCode Safari reports) and must never send.
  const onTextareaKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key !== "Enter" || event.shiftKey) return;
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    event.currentTarget.form?.requestSubmit();
  };

  // Without supported levels the picker offers nothing: the chip shows the not-configurable
  // placeholder and stays disabled, so no effort is ever claimed or sent. Auto is a request value,
  // not a level, so it sits ahead of the model's own levels and only when the model has any.
  const effortChoices: PickerOption[] = effortOptions.length
    ? [
        { value: "", label: copy.effortDefault },
        {
          value: AUTO_EFFORT,
          label: copy.effortAuto,
          description: copy.effortAutoDescription,
          icon: effortIconByLevel.auto,
        },
        ...effortOptions.map((level) => ({
          value: level,
          label: copy[EFFORT_LABEL_KEY[level as AgentEffort]],
          icon: effortIconByLevel[level as AgentEffort],
        })),
      ]
    : [];

  // The selected agent's ceiling caps the permission chip to what Core will actually run (ADR-0009).
  const selectedAgent = agent.agents.find((entry) => entry.id === agent.selectedId);
  const noAgent = !harness?.external && (!agent.selectedId || selectedAgent?.disabled);
  const blocked = noAgent || harness?.ready === false || harness?.needsStart || !canSubmit || busy || running;
  const policyCap = underCeiling(POLICY_ORDER, policy, selectedAgent?.policy ?? "full");
  const capReason = selectedAgent ? fill(copy.agentCapsControls, { agent: agentName(selectedAgent, copy) }) : undefined;

  // A thread's composer continues that thread (CP-F07); it never starts another task.
  const prompt = variant === "new" ? copy.composerPlaceholder : running ? copy.followUpWhileRunning : copy.followUpPlaceholder;

  return (
    <form
      className={`composer ${variant === "new" ? "is-new" : ""} ${running ? "is-running" : ""}`}
      onSubmit={blocked ? (event) => event.preventDefault() : onSubmit}
    >
      {environment}
      <div className="composer-card">
      <HarnessStatus copy={copy} />
      <textarea
        ref={setTextarea}
        value={value}
        onChange={(event) => onValueChange(event.target.value)}
        onKeyDown={onTextareaKeyDown}
        placeholder={prompt}
        aria-label={prompt}
        rows={variant === "new" ? 3 : 1}
        autoFocus={autoFocus}
        disabled={busy && running}
      />
      <ContextAttachments
        paths={contextPaths}
        labels={{ context: copy.context, remove: copy.removeContext }}
        onRemove={onRemoveContextPath}
      />
      {quotes ? <SelectionQuotes quotes={quotes} labels={copy} /> : null}
      <div className="composer-bar" onClick={(event) => event.stopPropagation()}>
        <ContextAttachTrigger
          disabled={contextDisabled || busy}
          labels={{ context: copy.context, files: copy.attachFiles, folder: copy.attachFolder, remove: copy.removeContext }}
          count={contextPaths.length}
          onPickFiles={onPickContextFiles}
          onPickFolder={onPickContextFolder}
        />
        {harness?.external ? <HarnessOptions control={harness} copy={copy} modelRef={modelPickerRef} busy={busy} /> : <>
        <span className={`composer-policy ${policyCap.effective === "full" ? "is-full" : ""}`}>
          <MenuPicker
            ariaLabel={copy.policy}
            collapsible
            value={policyCap.effective}
            placeholder={copy.workspace}
            disabled={busy || policyCap.allowed.length === 1}
            disabledReason={policyCap.allowed.length === 1 ? capReason : undefined}
            options={[
              { value: "read-only", label: copy.readOnly, description: copy.readOnlyDescription, icon: policyIcon["read-only"] },
              { value: "workspace", label: copy.workspace, description: copy.workspaceDescription, icon: policyIcon.workspace },
              { value: "full", label: copy.full, description: copy.fullDescription, icon: policyIcon.full },
            ].filter((option) => policyCap.allowed.includes(option.value as AgentPolicy))}
            onChange={(next) => onPolicyChange(next as AgentPolicy)}
          />
        </span>
        <MenuPicker
          ariaLabel={copy.agentSelector}
          collapsible
          value={agent.selectedId}
          placeholder={noAgent ? copy.agentNoneEnabled : copy.agentAgentName}
          disabled={busy || agent.locked}
          disabledReason={agent.locked ? copy.agentsChildAgentFixed : undefined}
          options={agent.agents.map((entry) => ({
            value: entry.id,
            label: agentName(entry, copy),
            description: agentDescription(entry, copy),
            icon: entry.policy === "read-only" ? "readOnly" : "agents",
          }))}
          onChange={agent.onSelect}
          footer={{ label: copy.manageAgents, onSelect: () => onOpenSettings("agents") }}
        />
        {delegationControl}
        <span className="composer-spacer" />
        <span className="composer-hint"><span className="composer-hint-text">{copy.composerHint}</span></span>
        <ModelPicker
          ref={modelPickerRef}
          ariaLabel={copy.modelSelect}
          value={modelRef}
          options={models}
          placeholder={copy.noModels}
          searchLabel={copy.modelSearch}
          emptyLabel={copy.noModelMatches}
          recentLabel={copy.recentModels}
          recentRefs={recentModelRefs}
          pendingLabel={modelPending ? copy.modelPending : undefined}
          disabled={busy}
          onChange={onModelChange}
          footer={{ label: copy.providerSettings, onSelect: () => onOpenSettings("models") }}
        />
        <MenuPicker
          ariaLabel={copy.effortLabel}
          collapsible
          placement="above-end"
          value={effort ?? ""}
          placeholder={copy.effortNotConfigurable}
          disabled={busy || !effortOptions.length}
          disabledReason={effortOptions.length ? undefined : copy.effortNotConfigurable}
          options={effortChoices}
          onChange={(next) => onEffortChange(next === "" ? undefined : (next as AgentEffort))}
        />
        </>}
        <SendButton
          running={Boolean(running)}
          disabled={running ? busy : Boolean(blocked)}
          label={running ? copy.stop : variant === "new" ? copy.start : copy.resume}
          title={running ? copy.stop : noAgent ? copy.agentNoneEnabled : harness?.ready === false ? copy.harnessUnavailable
            : harness?.needsStart ? copy.harnessStartHint : sendTitle ?? (variant === "new" ? copy.start : copy.resume)}
          onCancel={onCancel}
        />
      </div>
      </div>
    </form>
  );
}

/** Send, and Stop while a run works: one button whose glyph changes, so the pointer never loses it. */
function SendButton({ running, disabled, label, title, onCancel }: {
  running: boolean; disabled: boolean; label: string; title: string; onCancel?: () => void;
}) {
  return (
    <button
      className="send-btn"
      data-state={running ? "stop" : "send"}
      type={running ? "button" : "submit"}
      disabled={disabled}
      aria-label={label}
      title={title}
      onClick={(event) => {
        // The second click of a double click on Send must not stop what the first one started.
        if (event.detail > 1) event.preventDefault();
        else if (running) onCancel?.();
      }}
    >
      <span className="send-glyph"><Icon name="send" size={16} /></span>
      <span className="send-glyph is-stop"><Icon name="stop" size={13} /></span>
    </button>
  );
}
