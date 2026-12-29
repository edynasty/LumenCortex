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
import { ServiceTierSelect } from "../provider/ServiceTierField";
import { standardRoles } from "../provider/catalog-draft";
import { DesktopSelect } from "../primitives/Select";
import { SettingRow, SettingSwitch } from "../settings/SettingRow";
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
  models: AgentModelOption[];
  recentModelRefs: string[];
  effortOptions: string[];
  onOpenProviders: () => void;
  onChange: (next: AgentEntry) => void;
  onDuplicate: () => void;
  onReset: () => void;
  onDelete: () => void;
  /** The save bar, ending the editor on both of its tabs. */
  bar: ReactNode;
};

/**
 * Workspace definitions are read-only. The global YAML editor never copies instructions or
 * authority from a built-in or Markdown definition into the user's overrides.
 */
export function AgentEditor({
  labels, draft, prompt, creating, dirty, saving, stale, error, models, recentModelRefs, effortOptions,
  onOpenProviders, onChange, onDuplicate, onReset, onDelete, bar, overridesOnly, roles,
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

  const useHint = draft.use === "delegation" ? labels.agentsUseDelegationDescription
    : draft.use === "both" ? labels.agentsUseBothDescription : labels.agentsUseConversationDescription;

  return (
    <section className="agents-editor" aria-label={title}>
      <div className="agents-editor-head">
        {creating ? <strong className="agents-editor-title">{title}</strong> : (
          <SegmentedControl
            size="sm"
            ariaLabel={title}
            value={tab}
            options={[
              { value: "settings", label: labels.agentsTabSettings },
              { value: "prompt", label: labels.agentsTabPrompt },
            ]}
            onChange={setTab}
          />
        )}
        {!creating && (
          <div className="agents-editor-actions">
            {!overridesOnly && (
              <Button size="sm" variant="ghost" icon={<Icon name="copy" size={13} />} disabled={readOnly || stale} onClick={onDuplicate}>{labels.agentsDuplicate}</Button>
            )}
            {builtin || overridesOnly ? (
              <Button size="sm" variant="ghost" icon={<Icon name="refresh" size={13} />} disabled={readOnly || stale} title={labels.agentsResetHint} onClick={onReset}>{labels.agentsReset}</Button>
            ) : (
              <Button size="sm" variant="ghost" className="is-danger" icon={<Icon name="delete" size={13} />} disabled={readOnly || stale} onClick={onDelete}>{labels.agentsDelete}</Button>
            )}
          </div>
        )}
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
          {!draft.editable
            ? <p className="setting-callout"><Icon name="lock" size={13} /><span>{labels.agentsWorkspaceLocked}</span></p>
            : overridesOnly && <p className="agents-note">{labels.agentOverrideHint}</p>}

          <div className="form-grid">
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
                title={locked ? draft.description : undefined}
                disabled={locked}
                placeholder={labels.agentsDescriptionPlaceholder}
                onChange={(event) => onChange({ ...draft, description: event.target.value })}
              />
            </label>
          </div>

          <div className="setting-rows">
            {!creating && (
              <SettingRow title={labels.agentEnabled}>
                <SettingSwitch checked={enabled} label={labels.agentEnabled} disabled={readOnly} onChange={(next) => onChange({ ...draft, enabled: next })} />
              </SettingRow>
            )}
            <SettingRow title={labels.agentsUse} hint={useHint}>
              <SegmentedControl
                size="sm"
                ariaLabel={labels.agentsUse}
                value={draft.use}
                options={[
                  { value: "conversation", label: labels.agentsUseConversation, disabled: locked },
                  { value: "delegation", label: labels.agentsUseDelegation, disabled: locked },
                  { value: "both", label: labels.agentsUseBoth, disabled: locked },
                ]}
                onChange={(use: AgentUse) => onChange({
                  ...draft,
                  use,
                  delegation: use === "conversation" ? draft.delegation : "none",
                  // A delegated agent caps its policy at read-only or workspace; full is not offered.
                  policy: use !== "conversation" && draft.policy === "full" ? "workspace" : draft.policy,
                })}
              />
            </SettingRow>
            <SettingRow title={labels.agentsPolicy}>
              <MenuPicker
                ariaLabel={labels.agentsPolicy}
                value={draft.policy}
                placeholder={labels.full}
                placement="above-end"
                disabled={locked}
                options={policyChoices}
                onChange={(policy) => onChange({ ...draft, policy: policy as AgentPolicy })}
              />
            </SettingRow>
            <SettingRow title={labels.agentsDelegation} hint={delegationFixed ? labels.agentsDelegationFixed : undefined}>
              <MenuPicker
                ariaLabel={labels.agentsDelegation}
                value={delegationFixed ? "none" : draft.delegation}
                placeholder={labels.delegationIsolated}
                placement="above-end"
                disabled={locked || delegationFixed}
                options={delegationChoices}
                onChange={(delegation) => onChange({ ...draft, delegation: delegation as AgentDelegation })}
              />
            </SettingRow>
            <SettingRow title={labels.agentsDefaultEffort}>
              <MenuPicker
                ariaLabel={labels.agentsDefaultEffort}
                value={draft.effort ?? ""}
                placeholder={labels.effortDefault}
                placement="above-end"
                disabled={readOnly}
                options={effortChoices}
                onChange={(effort) => onChange({ ...draft, effort: (effort || undefined) as AgentEffort | undefined })}
              />
            </SettingRow>
            <SettingRow title={labels.serviceTier}>
              <ServiceTierSelect labels={labels} pkg={tierPackage} value={draft.serviceTier} disabled={readOnly || tierLoading}
                onChange={(serviceTier) => onChange({ ...draft, serviceTier })} />
            </SettingRow>
            <SettingRow title={labels.modelRole}>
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
            </SettingRow>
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

          {error && <p className="agents-error" role="alert"><Icon name="failed" size={13} /><span>{error}</span></p>}
        </>
      )}
      {bar}
    </section>
  );
}
