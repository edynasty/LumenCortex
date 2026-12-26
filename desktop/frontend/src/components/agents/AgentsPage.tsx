import { useEffect, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AgentEntry } from "../../types";
import { coreErrorKey } from "../../lib/core-errors";
import {
  agentName, copyAgentName, emptyAgent, sameAgentDraft, validateAgentDraft,
} from "../../app/agent-catalog";
import type { AgentCatalogController } from "../../app/hooks/useAgentCatalog";
import { useAgentPresets } from "../../app/hooks/useAgentPresets";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { DraftBar, draftBarLabels } from "../settings/DraftBar";
import { draftStore, useDraft, useSwitchGuard } from "../settings/draft-store";
import { AgentEditor, type AgentPromptContext } from "./AgentEditor";
import type { AgentModelOption } from "./AgentModelList";
import { AgentPresetPicker } from "./AgentPresetPicker";
import { tierChoices } from "../provider/catalog-draft";
import { useAgentTierRouting } from "../provider/useProviderSettingsController";
import "./agents.css";

type Props = {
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

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/** The draft target of a new agent (a catalog id is never empty). */
const NEW = "";
/** A switch whose target is not known in advance: with any draft, the save bar asks first. */
const CHANGED = "\u0000";

// Mirrors config.defaultAgentRole for a draft that drops its explicit route. A missing
// role falls through to the effective default, including any active source selection.
function inheritedRole(id: string): string {
  switch (id) {
    case "ask": return "@plan";
    case "explore": case "sonic": case "thread-historian": return "@smol";
    case "worker": return "@task";
    case "reviewer": case "security-reviewer": return "@slow";
    default: return "@default";
  }
}

// Changes to effort or fallback candidates don't change which provider governs the tier.
function samePrimary(a: AgentEntry, b: AgentEntry) {
  return a.role === b.role && a.models?.[0]?.model === b.models?.[0]?.model;
}

/**
 * Agents page: Core's merged catalog, including disabled definitions. YAML edits are global
 * overrides, never inline definitions. Workspace definitions are read-only because this page writes the
 * global file. The editor is a draft over the catalog entry (docs/desktop-2.0/module-1-shell/DESIGN.md
 * §7.3): it outlives the page, and a selection change with unsaved edits asks first in the save bar.
 */
export function AgentsPage({ labels, agents, models, defaultModel, staleMessage, recentModelRefs, effortOptions, onOpenProviders, prompt, onError }: Props) {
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
  const full = agents.agents.filter((agent) => !agent.builtin).length >= agents.limits.maxCustom;
  const overrides = overridesOnly || value.markdown;
  function tierPackageFor(agent: AgentEntry) {
    if (!routing) return undefined;
    // A cleared active-source route has no firstModel. Never fall back to the
    // global override in that case: the running agent inherits the default.
    if (samePrimary(agent, baseline)) {
      return routing.packages.get((baseline.firstModel || defaultModel).split("/", 1)[0]);
    }
    const role = agent.role || inheritedRole(agent.id);
    const provider = agent.models?.[0]?.model.split("/", 1)[0]
      ?? (role === "@default" ? undefined : routing.roleProviders.get(role)) ?? defaultModel.split("/", 1)[0];
    return routing.packages.get(provider);
  }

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
    const message = errorText(failure);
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

  return (
    <div className="agents-page">
      <header className="agents-head">
        <p>{overrides ? labels.agentOverrideHint : labels.agentsLede}</p>
        {agents.globalPath && <p className="agents-prompt-path mono" title={agents.globalPath}>{agents.globalPath}</p>}
        {agents.loadError && (
          <p className="agents-warning" role="alert">
            <Icon name="failed" size={13} />
            <span>{labels.agentsWarning}{agents.loadError}</span>
          </p>
        )}
      </header>

      {presets.open && (
        <AgentPresetPicker
          labels={labels}
          presets={presets.presets}
          loading={presets.loading}
          error={presets.error}
          onPick={presets.pick}
          onClose={presets.close}
        />
      )}

      <div className="agents-layout">
        <ul className="agents-list" aria-label={labels.agentsSelectHint}>
          {agents.agents.map((agent) => (
            <li key={agent.id}>
              <button
                type="button"
                className={`agents-row ${!creating && agent.id === selectedId ? "is-selected" : ""}`}
                aria-current={!creating && agent.id === selectedId ? "true" : undefined}
                title={agentName(agent, labels)}
                onClick={() => requestOpen(agent.id)}
              >
                <span className="agents-row-name">
                  <Icon name={agent.policy === "read-only" ? "discussion" : "agents"} size={14} />
                  <span>{agentName(agent, labels)}</span>
                </span>
                {agent.disabled
                  ? <span className="agents-badge">{labels.disabled}</span>
                  : agent.builtin
                    ? <span className="agents-badge">{labels.agentsBuiltin}</span>
                    : agent.source === "workspace" && <span className="agents-badge">{labels.agentsSourceWorkspace}</span>}
              </button>
            </li>
          ))}
          {!overridesOnly && <li>
            <button
              type="button"
              className={`agents-row is-add ${creating ? "is-selected" : ""}`}
              disabled={full}
              title={full ? labels.agentLimitReached : labels.agentsNew}
              onClick={() => requestOpen(null)}
            >
              <Icon name="plus" size={14} />
              <span>{labels.agentsNew}</span>
            </button>
          </li>}
          {!overridesOnly && <li>
            <button
              type="button"
              className={`agents-row is-add ${presets.open ? "is-selected" : ""}`}
              disabled={full}
              title={full ? labels.agentLimitReached : labels.agentsPresetsOpen}
              aria-expanded={presets.open}
              onClick={() => void presets.toggle()}
            >
              <Icon name="preset" size={14} />
              <span>{labels.agentsPresetsOpen}</span>
            </button>
          </li>}
        </ul>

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
          deleteConfirm={deleteRevision === revision}
          models={models}
          recentModelRefs={recentModelRefs}
          effortOptions={effortOptions}
          onOpenProviders={onOpenProviders}
          onChange={change}
          onDuplicate={() => void duplicate()}
          onReset={() => void reset()}
          onDeleteRequest={() => setDeleteRevision(revision)}
          onDeleteConfirm={() => void remove()}
          onDeleteCancel={() => setDeleteRevision(null)}
          bar={value.editable && (
            <DraftBar
              labels={draftBarLabels(labels)}
              dirty={dirty}
              saving={saving}
              invalid={problem || undefined}
              effect={labels.effectNextRun}
              onSave={save}
              onDiscard={() => {
                draft.discard();
                setError("");
              }}
              pending={guard.pending}
            />
          )}
        />
      </div>
    </div>
  );
}
