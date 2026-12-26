import { useState, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AgentDelegation, AgentEffort, AgentEntry, AgentPolicy, AgentUse, ProviderPackage } from "../../types";
import { AGENT_LIMITS, agentName, utf8Bytes } from "../../app/agent-catalog";
import { EFFORT_ORDER, effortChoicesFor, type EffortChoice } from "../../app/model-selection";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { MenuPicker } from "../composer/MenuPicker";
import type { PickerOption } from "../composer/ComposerPickers";
import { AgentModelList, type AgentModelOption } from "./AgentModelList";
import { effortMenuOptions } from "./agent-effort";
import { EffectivePromptPanel } from "./EffectivePromptPanel";
import { ServiceTierField } from "../provider/ServiceTierField";
import { standardRoles } from "../provider/catalog-draft";
import { DesktopSelect } from "../primitives/Select";
import "./agents.css";

/** What the effective-prompt tab needs beyond the draft: the workspace, its trust and a session. */
export type AgentPromptContext = {
  workspace: string;
  sessionId: string;
  trusted: boolean;
  trusting: boolean;
  onTrust: () => void;
};

export type AgentEditorProps = {
  overridesOnly?: boolean;
  roles?: string[];
  tierPackage?: ProviderPackage;
  tierLoading: boolean;
  labels: AppCopy;
  draft: AgentEntry;
  prompt: AgentPromptContext;
  creating: boolean;
  /** Unsaved edits: the effective prompt then describes the saved agent, not the form. */
  dirty: boolean;
  saving: boolean;
  stale: boolean;
  error: string;
  deleteConfirm: boolean;
  models: AgentModelOption[];
  recentModelRefs: string[];
  effortOptions: string[];
  onOpenProviders: () => void;
  onChange: (next: AgentEntry) => void;
  onDuplicate: () => void;
  onReset: () => void;
  onDeleteRequest: () => void;
  onDeleteConfirm: () => void;
  onDeleteCancel: () => void;
  /** The save bar, ending the editor on both of its tabs. */
  bar: ReactNode;
};

/**
 * Workspace definitions are read-only. The global YAML editor never copies instructions or
 * authority from a built-in or Markdown definition into the user's overrides.
 */
export function AgentEditor({
  labels, draft, prompt, creating, dirty, saving, stale, error, deleteConfirm, models, recentModelRefs, effortOptions,
  onOpenProviders, onChange, onDuplicate, onReset, onDeleteRequest, onDeleteConfirm, onDeleteCancel, bar, overridesOnly, roles,
  tierPackage, tierLoading,
}: AgentEditorProps) {
  // The editor's two views: the settings form, and the prompt Core would send for this agent.
  const [tab, setTab] = useState<"settings" | "prompt">("settings");
  const builtin = Boolean(draft.builtin);
  const readOnly = !draft.editable || saving;
  const routeLocked = readOnly || (tierLoading && Boolean(draft.serviceTier));
  const locked = builtin || overridesOnly || readOnly;
  const enabled = draft.enabled ?? !draft.disabled;
  const counter = utf8Bytes(draft.instructions);
  const candidates = draft.models ?? [];
  // Each effort menu follows the models that may actually run, not the composer's current pick: a
  // candidate row lists the levels its own model declares, and the agent's default effort lists
  // their union, naming the candidates that would clamp a level their model does not accept
  // (Core's ClampEffort). Without candidates the agent inherits the run's model, so the composer's
  // levels are the best available signal.
  const candidateEfforts = candidates.map(
    (candidate) => models.find((option) => option.value === candidate.model)?.efforts,
  );
  const defaultChoices: EffortChoice[] = overridesOnly
    ? effortChoicesFor([...candidateEfforts, EFFORT_ORDER], draft.effort)
    : candidates.length
      ? effortChoicesFor(candidateEfforts, draft.effort)
      : effortOptions.map((level) => ({ level: level as AgentEffort, clampedFor: [] }));
  if (overridesOnly || draft.effort === "auto") defaultChoices.unshift({ level: "auto", clampedFor: [] });

  const effortChoices = effortMenuOptions(defaultChoices, candidateEfforts, labels);
  const policyChoices: PickerOption[] = [
    { value: "read-only", label: labels.readOnly, description: labels.readOnlyDescription },
    { value: "workspace", label: labels.workspace, description: labels.workspaceDescription },
    { value: "full", label: labels.full, description: labels.fullDescription },
  ].filter((choice) => draft.use === "conversation" || choice.value !== "full");
  const delegationChoices: PickerOption[] = [
    { value: "none", label: labels.delegationNone, description: labels.delegationNoneDescription },
    { value: "propose", label: labels.delegationPropose, description: labels.delegationProposeDescription },
    { value: "isolated", label: labels.delegationIsolated, description: labels.delegationIsolatedDescription },
  ];
  const title = creating ? labels.agentsNew : agentName(draft, labels);
  // Core clears the delegation of every non-conversation agent: it never delegates further.
  const delegationFixed = draft.use !== "conversation";

  const roleChoices = [...new Set([...standardRoles, ...(roles ?? []).slice().sort(), ...(draft.role ? [draft.role.slice(1)] : [])])];

  return (
    <section className="agents-editor" aria-label={title}>
      <div className="agents-editor-head">
        <div className="agents-editor-title">
          <strong>{title}</strong>
        </div>
        <div className="agents-editor-actions">
          {!overridesOnly && <Button size="sm" variant="ghost" disabled={readOnly || stale || creating} onClick={onDuplicate}>
            <Icon name="copy" size={13} />{labels.agentsDuplicate}
          </Button>}
          {builtin || overridesOnly ? (
            <Button size="sm" variant="ghost" disabled={readOnly || stale} title={labels.agentsResetHint} onClick={onReset}>
              <Icon name="refresh" size={13} />{labels.agentsReset}
            </Button>
          ) : (
            <Button
              size="sm"
              variant="ghost"
              className="is-danger"
              disabled={readOnly || stale || creating}
              onClick={onDeleteRequest}
            >
              <Icon name="delete" size={13} />{labels.agentsDelete}
            </Button>
          )}
        </div>
      </div>

      <div className="agents-tabs" role="tablist" aria-label={title}>
        <button
          type="button"
          role="tab"
          className={`agents-tab${tab === "settings" ? " is-selected" : ""}`}
          aria-selected={tab === "settings"}
          onClick={() => setTab("settings")}
        >
          {labels.agentsTabSettings}
        </button>
        <button
          type="button"
          role="tab"
          className={`agents-tab${tab === "prompt" ? " is-selected" : ""}`}
          aria-selected={tab === "prompt"}
          onClick={() => setTab("prompt")}
        >
          {labels.agentsTabPrompt}
        </button>
      </div>

      {tab === "prompt" ? draft.disabled ? (
        <p className="agents-note">{labels.agentPromptDisabled}</p>
      ) : (
        <EffectivePromptPanel
          labels={labels}
          workspace={prompt.workspace}
          sessionId={prompt.sessionId}
          agent={draft}
          creating={creating}
          dirty={dirty}
          trusted={prompt.trusted}
          trusting={prompt.trusting}
          onTrust={prompt.onTrust}
        />
      ) : (
        <>
          {!draft.editable && <p className="agents-note agents-locked">{labels.agentsWorkspaceLocked}</p>}
          {!creating && (
            <div className="setting-row">
              <span>{labels.agentEnabled}</span>
              <button
                type="button"
                className="switch"
                role="switch"
                aria-label={labels.agentEnabled}
                aria-checked={enabled}
                disabled={readOnly}
                onClick={() => onChange({ ...draft, enabled: !enabled })}
              >
                <span />
              </button>
            </div>
          )}

          {deleteConfirm && (
            <div className="agents-inline-confirm" role="alert">
              <span>{labels.agentsDeleteBody}</span>
              <Button size="sm" variant="danger" disabled={readOnly || stale} onClick={onDeleteConfirm}>{labels.agentsDeleteConfirm}</Button>
              <Button size="sm" variant="ghost" onClick={onDeleteCancel}>{labels.agentsDeleteCancel}</Button>
            </div>
          )}

          <label className="field">
            <span className="field-label">{labels.agentsName}</span>
            <input
              className="input"
              value={builtin ? agentName(draft, labels) : draft.name}
              disabled={locked}
              placeholder={labels.agentsNamePlaceholder}
              onChange={(event) => onChange({ ...draft, name: event.target.value })}
            />
          </label>

          <label className="field">
            <span className="field-label">{labels.agentsDescription}</span>
            <input
              className="input"
              value={draft.description ?? ""}
              disabled={locked}
              placeholder={labels.agentsDescriptionPlaceholder}
              onChange={(event) => onChange({ ...draft, description: event.target.value })}
            />
          </label>

          <div className="field">
            <span className="field-label">{labels.agentsUse}</span>
            <SegmentedControl
              ariaLabel={labels.agentsUse}
              value={draft.use}
              options={[
                { value: "conversation", label: labels.agentsUseConversation, title: labels.agentsUseConversationDescription, disabled: locked },
                { value: "delegation", label: labels.agentsUseDelegation, title: labels.agentsUseDelegationDescription, disabled: locked },
                { value: "both", label: labels.agentsUseBoth, title: labels.agentsUseBothDescription, disabled: locked },
              ]}
              onChange={(use) => onChange({
                ...draft,
                use: use as AgentUse,
                delegation: use === "conversation" ? draft.delegation : "none",
                // A delegated agent caps its policy at read-only or workspace; full is not offered.
                policy: use !== "conversation" && draft.policy === "full" ? "workspace" : draft.policy,
              })}
            />
            <small className="agents-note">
              {builtin ? labels.agentsUseFixed : labels.agentsUseConversationDescription}
            </small>
          </div>

          <div className="agents-ceilings">
            <div className="field">
              <span className="field-label">{labels.agentsPolicy}</span>
              <MenuPicker
                ariaLabel={labels.agentsPolicy}
                value={draft.policy}
                placeholder={labels.full}
                disabled={locked}
                options={policyChoices}
                onChange={(policy) => onChange({ ...draft, policy: policy as AgentPolicy })}
              />
            </div>
            <div className="field">
              <span className="field-label">{labels.agentsDelegation}</span>
              <MenuPicker
                ariaLabel={labels.agentsDelegation}
                value={delegationFixed ? "none" : draft.delegation}
                placeholder={labels.delegationIsolated}
                disabled={locked || delegationFixed}
                disabledReason={delegationFixed ? labels.agentsDelegationFixed : undefined}
                options={delegationChoices}
                onChange={(delegation) => onChange({ ...draft, delegation: delegation as AgentDelegation })}
              />
            </div>
            <div className="field">
              <span className="field-label">{labels.agentsDefaultEffort}</span>
              <MenuPicker
                ariaLabel={labels.agentsDefaultEffort}
                value={draft.effort ?? ""}
                placeholder={labels.effortDefault}
                disabled={readOnly}
                options={effortChoices}
                onChange={(effort) => onChange({ ...draft, effort: (effort || undefined) as AgentEffort | undefined })}
              />
            </div>
          </div>

          <label className="field">
            <span className="field-label">
              {labels.agentsInstructions}
              <span className={`agents-counter ${counter > AGENT_LIMITS.instructions ? "is-over" : ""}`}>
                {counter}/{AGENT_LIMITS.instructions}
              </span>
            </span>
            <textarea
              className="input agents-instructions"
              value={draft.instructions}
              disabled={readOnly || overridesOnly}
              placeholder={labels.agentsInstructionsPlaceholder}
              onChange={(event) => onChange({ ...draft, instructions: event.target.value })}
            />
            <small className="agents-note">{labels.agentsInstructionsNote}</small>
          </label>

          <div className="form-grid">
            <ServiceTierField labels={labels} pkg={tierPackage} value={draft.serviceTier} disabled={readOnly || tierLoading}
              onChange={(serviceTier) => onChange({ ...draft, serviceTier })} />
            <div className="field">
              <span className="field-label">{labels.modelRole}</span>
              <DesktopSelect
                ariaLabel={labels.modelRole}
                placeholder={labels.roleCandidates}
                disabled={routeLocked}
                value={draft.role ?? ""}
                options={[
                  { value: "", label: labels.roleCandidates },
                  ...roleChoices.map((name) => ({ value: `@${name}`, label: `@${name}` })),
                ]}
                onChange={(role) => onChange({ ...draft, role: role || undefined, models: role ? null : draft.models })}
              />
            </div>
          </div>

          {!draft.role && <AgentModelList
            labels={labels}
            models={models}
            recentModelRefs={recentModelRefs}
            candidates={candidates}
            roleChain={overridesOnly}
            efforts={candidateEfforts}
            readOnly={routeLocked}
            onChange={(next) => onChange({ ...draft, models: next.length ? next : null })}
            onOpenProviders={onOpenProviders}
          />}

          {error && <p className="agents-error" role="alert"><Icon name="failed" size={13} /><span>{error}</span></p>}
        </>
      )}
      {bar}
    </section>
  );
}
