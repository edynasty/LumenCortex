import { useEffect, useState } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { AgentEntry } from "../../types";
import { coreErrorKey } from "../../lib/core-errors";
import {
  agentName, copyAgentName, emptyAgent, sameAgentDraft, samePrimary, validateAgentDraft,
} from "../../app/agent-catalog";
import type { AgentCatalogController } from "../../app/hooks/useAgentCatalog";
import { useAgentPresets } from "../../app/hooks/useAgentPresets";
import { Button } from "../primitives/Button";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { DraftBar, draftBarLabels } from "../settings/DraftBar";
import { draftStore, useDraft, useSwitchGuard } from "../settings/draft-store";
import { ExpandList, useFolded } from "../settings/ExpandRow";
import { InfoTip, SettingSection } from "../settings/SettingRow";
import { settingsCopy } from "../settings/settings-copy";
import { agentTierPackage } from "./agent-tier";
import { AgentEditor, type AgentPromptContext } from "./AgentEditor";
import type { AgentModelOption } from "./AgentModelList";
import { AgentPresetPicker } from "./AgentPresetPicker";
import { AgentDeleteDialog, AgentRow } from "./AgentRow";
import { tierChoices } from "../provider/catalog-draft";
import { useAgentTierRouting } from "../provider/useProviderSettingsController";
import { presentError } from "../../lib/error-presentation";
import "./agents.css";

type Props = {
  locale: Locale;
  labels: AppCopy;
  agents: AgentCatalogController;
  models: AgentModelOption[];
  defaultModel: string;
  staleMessage: string;
  onError: (message: string) => void;
  recentModelRefs: string[];
  effortOptions: string[];
  onOpenProviders: () => void;
  // The effective-prompt tab describes a run in this workspace, so it needs one.
  prompt: AgentPromptContext;
};

/** The draft target of a new agent (a catalog id is never empty). */
const NEW = "";
/** A switch whose target is not known in advance: with any draft, the save bar asks first. */
const CHANGED = "\u0000";

/**
 * Agents page: Core's merged catalog, including disabled definitions. YAML edits are global
 * overrides, never inline definitions. Workspace definitions are read-only because this page writes the
 * global file. A row opens to its agent's editor, which is a draft over the catalog entry
 * (docs/desktop-2.0/module-1-shell/DESIGN.md §7.3): it outlives the page, and opening another agent with
 * unsaved edits asks first in the save bar.
 */
export function AgentsPage({ locale, labels, agents, models, defaultModel, staleMessage, recentModelRefs, effortOptions, onOpenProviders, prompt, onError }: Props) {
  const workspace = prompt.workspace;
  const routing = useAgentTierRouting(workspace, prompt.trusted, agents.agents, onError);
  const overridesOnly = /\.ya?ml$/i.test(agents.globalPath ?? "");
  // Reopened with unsaved edits: the editor opens on the agent they were made to.
  const [restored] = useState(() => draftStore.get(workspace, "agent")?.target);
  const [selectedId, setSelectedId] = useState<string | null>(() =>
    restored === undefined ? agents.agents[0]?.id ?? null : restored === NEW ? null : restored);
  const [creating, setCreating] = useState(restored === NEW);
  const [deleteRevision, setDeleteRevision] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const target = creating ? NEW : selectedId ?? NEW;
  const baseline = (!creating && agents.agents.find((agent) => agent.id === selectedId)) || emptyAgent();
  const ready = !agents.loading && !agents.loadError;
  const fileRevision = JSON.stringify([agents.globalPath, agents.globalDigest]);
  const revision = target === NEW ? fileRevision : JSON.stringify([fileRevision, baseline.digest, baseline.editable]);
  const draft = useDraft({ project: workspace, editor: "agent", target, baseline, equals: sameAgentDraft, ready, revision });
  const guard = useSwitchGuard(draft);
  const value = draft.value;
  const dirty = draft.dirty && draft.target === target;
  const [folded, setFolded] = useFolded({ count: agents.agents.length, held: dirty, asking: guard.pending !== null });
  const full = agents.agents.filter((agent) => !agent.builtin).length >= agents.limits.maxCustom;
  const overrides = overridesOnly || value.markdown;
  const tierPackageFor = (agent: AgentEntry) => agentTierPackage(agent, baseline, routing, defaultModel);

  function change(next: AgentEntry) {
    if (next.serviceTier && !samePrimary(next, value) && !tierChoices(tierPackageFor(next)).includes(next.serviceTier)) {
      draft.set({ ...next, serviceTier: undefined });
    } else {
      draft.set(next);
    }
  }
  const blocked = !ready || draft.stale;
  const problem = !ready ? agents.loadError || labels.loading : draft.stale ? staleMessage
    : dirty ? validateAgentDraft(value, agents.agents, labels, agents.limits) : "";

  // A preset becomes an unsaved new agent: the user still reviews and saves it.
  const presets = useAgentPresets({
    loadPresets: agents.presets,
    agents: agents.agents,
    onDraft: (next) => guard.request(CHANGED, () => {
      draftStore.set(workspace, "agent", { target: NEW, value: next, revision: fileRevision });
      open(null);
    }),
  });

  // The catalog loaded after the page, or the selected agent went away (deleted elsewhere): select the
  // first. An agent whose unsaved edits are in the draft stays shown, so the edits do not vanish.
  useEffect(() => {
    if (creating) return;
    if (selectedId !== null && agents.agents.some((agent) => agent.id === selectedId)) return;
    if (selectedId !== null && draftStore.get(workspace, "agent")?.target === selectedId) return;
    const first = agents.agents[0]?.id ?? null;
    if (first !== selectedId) setSelectedId(first);
  }, [agents.agents, creating, selectedId, workspace]);

  function open(id: string | null) {
    setSelectedId(id);
    setCreating(id === null);
    setDeleteRevision(null);
    setError("");
  }

  function requestOpen(id: string | null) {
    guard.request(id ?? NEW, () => open(id));
  }

  // A conflict means the hook reloaded the catalog: the copy says so instead of the raw sentinel.
  function failureText(failure: unknown): string {
    const message = failure instanceof Error ? failure.message : String(failure);
    return coreErrorKey(message) === "conflict" ? labels.errConflict : message;
  }

  async function save() {
    if (problem) {
      setError(problem);
      return false;
    }
    setSaving(true);
    setError("");
    try {
      const next = await agents.save({
        ...value,
        enabled: value.enabled === (baseline.enabled ?? !baseline.disabled) ? baseline.enabled : value.enabled,
        name: value.name.trim(),
        description: value.description?.trim(),
        instructions: overrides ? "" : value.instructions,
        effort: value.effort || undefined,
        models: value.models?.length ? value.models : null,
      });
      const saved = value.id
        ? next.agents.find((agent) => agent.id === value.id)
        : next.agents.find((agent) => !agent.builtin && agent.name === value.name.trim());
      // Core may store a normalised entry (trimmed text), so the draft is cleared rather than caught up.
      draft.discard();
      if (saved) open(saved.id);
      return true;
    } catch (failure) {
      setError(failureText(failure));
      return false;
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    if (!value.id || blocked || deleteRevision !== revision) return;
    setSaving(true);
    try {
      const next = await agents.remove(value.id);
      draft.discard();
      const fallback = next.agents.find((agent) => agent.id === "agent") ?? next.agents[0];
      if (fallback) open(fallback.id);
    } catch (failure) {
      setError(failureText(failure));
    } finally {
      setSaving(false);
    }
  }

  async function reset() {
    if (!value.id || blocked) return;
    setSaving(true);
    try {
      // Removing the override restores the definition, which can itself be disabled.
      await agents.save({
        ...value, enabled: undefined, instructions: "", effort: undefined, models: null, role: undefined, serviceTier: undefined,
      });
      draft.discard();
      setError("");
    } catch (failure) {
      setError(failureText(failure));
    } finally {
      setSaving(false);
    }
  }

  // The copy takes the form as shown, unsaved edits included; they then live in the copy.
  async function duplicate() {
    if (blocked) return;
    setSaving(true);
    setError("");
    try {
      const name = copyAgentName(value, agents.agents, labels);
      const next = await agents.save({
        ...value, id: "", name, builtin: false, source: "global", disabled: false, enabled: undefined,
        instructions: value.instructions, models: value.models,
      });
      const copy = next.agents.find((agent) => !agent.builtin && agent.name === name);
      draft.discard();
      if (copy) open(copy.id);
    } catch (failure) {
      setError(failureText(failure));
    } finally {
      setSaving(false);
    }
  }

  const editor = (
    <AgentEditor
      labels={labels}
      overridesOnly={overrides}
      roles={agents.roles}
      tierPackage={tierPackageFor(value)}
      tierLoading={!routing}
      draft={value}
      prompt={prompt}
      creating={creating}
      dirty={dirty}
      saving={saving || !ready}
      stale={draft.stale}
      error={error}
      models={models}
      recentModelRefs={recentModelRefs}
      effortOptions={effortOptions}
      onOpenProviders={onOpenProviders}
      onChange={change}
      onDuplicate={() => void duplicate()}
      onReset={() => void reset()}
      onDelete={() => setDeleteRevision(revision)}
      bar={value.editable && (
        <DraftBar
          labels={draftBarLabels(labels)}
          dirty={dirty}
          saving={saving}
          invalid={problem || undefined}
          effect={labels.effectNextRun}
          closes={creating}
          onSave={save}
          onDiscard={() => {
            draft.discard();
            setError("");
            // The new agent is given up: the list stands as it was, closed.
            if (creating) {
              open(agents.agents[0]?.id ?? "");
              setFolded(true);
            }
          }}
          pending={guard.pending}
        />
      )}
    />
  );

  const row = (agent: AgentEntry) => {
    const current = !creating && agent.id === selectedId;
    const isOpen = current && !folded;
    return (
      <AgentRow
        key={agent.id}
        labels={labels}
        agent={agent}
        open={isOpen}
        unsaved={current && dirty}
        onToggle={() => {
          setFolded(isOpen);
          if (!isOpen) requestOpen(agent.id);
        }}
      >
        {editor}
      </AgentRow>
    );
  };
  const builtins = agents.agents.filter((agent) => agent.builtin);
  const custom = agents.agents.filter((agent) => !agent.builtin);

  return (
    <div className="pane agents-page">
      {agents.loadError && (
        <div className="config-notice" role="alert">
          <Icon name="failed" size={15} />
          <div>{labels.agentsWarning}{presentError(labels, agents.loadError)}</div>
        </div>
      )}

      {builtins.length > 0 && (
        <SettingSection
          title={labels.agentsBuiltin}
          count={builtins.length}
          info={
            <InfoTip label={fill(settingsCopy[locale].moreAbout, { title: labels.settingsAgents })}>
              {labels.agentsLede}
              {agents.globalPath && <code className="mono agents-path">{agents.globalPath}</code>}
            </InfoTip>
          }
        >
          <ExpandList label={labels.agentsBuiltin}>{builtins.map(row)}</ExpandList>
        </SettingSection>
      )}

      {(!overridesOnly || custom.length > 0) && (
        <SettingSection
          title={labels.agentsCustom}
          count={custom.length}
          actions={!overridesOnly && (
            <>
              <Button size="sm" variant="ghost" icon={<Icon name="preset" size={13} />} disabled={full} title={full ? labels.agentLimitReached : undefined}
                aria-expanded={presets.open} onClick={() => void presets.toggle()}>{labels.agentsPresetsOpen}</Button>
              <Button size="sm" variant="ghost" icon={<Icon name="plus" size={13} />} disabled={full || creating} title={full ? labels.agentLimitReached : undefined}
                onClick={() => requestOpen(null)}>{labels.agentsNew}</Button>
            </>
          )}
        >
          <Fold open={presets.open}>
            <AgentPresetPicker
              labels={labels}
              presets={presets.presets}
              loading={presets.loading}
              error={presets.error}
              onPick={presets.pick}
              onClose={presets.close}
            />
          </Fold>
          {creating && <div className="agents-new">{editor}</div>}
          {custom.length > 0
            ? <ExpandList label={labels.agentsCustom}>{custom.map(row)}</ExpandList>
            : !creating && <p className="setting-empty">{labels.agentsEmpty}</p>}
        </SettingSection>
      )}

      <AgentDeleteDialog
        open={deleteRevision !== null && deleteRevision === revision}
        locale={locale}
        labels={labels}
        name={value.name}
        disabled={saving || blocked}
        onConfirm={() => void remove()}
        onClose={() => setDeleteRevision(null)}
      />
    </div>
  );
}
