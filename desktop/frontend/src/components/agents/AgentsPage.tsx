import { useEffect, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { coreErrorKey } from "../../lib/core-errors";
import {
  AGENT_LIMITS, agentName, copyAgentName, emptyAgent, pendingAgentImportNotice, sameAgentDraft, validateAgentDraft,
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
import "./agents.css";

type Props = {
  labels: AppCopy;
  agents: AgentCatalogController;
  models: AgentModelOption[];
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

/**
 * Agents page: Core's merged catalog (the four built-ins first) and the editor for the selected
 * agent. Built-ins keep their name, description, use and ceilings; their instructions, effort and
 * models are editable. A workspace definition is shown read-only, because this page writes the
 * global file. The editor is a draft over the catalog entry (docs/desktop-2.0/module-1-shell/DESIGN.md
 * §7.3): it outlives the page, and a selection change with unsaved edits asks first in the save bar.
 * The result of the one-time agents.json import is reported here rather than dropped.
 */
export function AgentsPage({ labels, agents, models, recentModelRefs, effortOptions, onOpenProviders, prompt }: Props) {
  const workspace = prompt.workspace;
  // Reopened with unsaved edits: the editor opens on the agent they were made to.
  const [restored] = useState(() => draftStore.get(workspace, "agent")?.target);
  const [selectedId, setSelectedId] = useState<string | null>(() =>
    restored === undefined ? agents.agents[0]?.id ?? null : restored === NEW ? null : restored);
  const [creating, setCreating] = useState(restored === NEW);
  const [deleteConfirm, setDeleteConfirm] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const target = creating ? NEW : selectedId ?? NEW;
  const baseline = (!creating && agents.agents.find((agent) => agent.id === selectedId)) || emptyAgent();
  const draft = useDraft({ project: workspace, editor: "agent", target, baseline, equals: sameAgentDraft });
  const guard = useSwitchGuard(draft);
  const value = draft.value;
  const dirty = draft.dirty && draft.target === target;
  const custom = agents.agents.filter((agent) => !agent.builtin).length;
  // One-time notice: only when the import changed something and the user has not dismissed it.
  const importNotice = pendingAgentImportNotice(agents.importResult);
  const [dismissing, setDismissing] = useState(false);

  async function dismissImport() {
    setDismissing(true);
    try {
      await agents.dismissImport();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setDismissing(false);
    }
  }

  // A preset becomes an unsaved new agent: the user still reviews and saves it.
  const presets = useAgentPresets({
    loadPresets: agents.presets,
    agents: agents.agents,
    onDraft: (next) => guard.request(CHANGED, () => {
      draftStore.set(workspace, "agent", { target: NEW, value: next });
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
    setDeleteConfirm(false);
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
    const problem = validateAgentDraft(value, agents.agents, labels);
    if (problem) {
      setError(problem);
      return false;
    }
    setSaving(true);
    setError("");
    try {
      const next = await agents.save({
        ...value,
        name: value.name.trim(),
        description: value.description?.trim(),
        instructions: value.instructions,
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
    if (!value.id) return;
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
    if (!value.id) return;
    setSaving(true);
    try {
      // A built-in's override is removed by saving it empty; Core then has nothing to override.
      await agents.save({
        ...value, instructions: "", effort: undefined, models: null,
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
    setSaving(true);
    setError("");
    try {
      const name = copyAgentName(value, agents.agents, labels);
      const next = await agents.save({
        ...value, id: "", name, builtin: false, source: "global",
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
        <h2>{labels.agentsTitle}</h2>
        <p>{labels.agentsLede}</p>
        {agents.warning && (
          <p className="agents-warning" role="status">
            <Icon name="failed" size={13} />
            <span>{labels.agentsWarning}{agents.warning}</span>
          </p>
        )}
        {agents.loadError && (
          <p className="agents-warning" role="alert">
            <Icon name="failed" size={13} />
            <span>{labels.agentsWarning}{agents.loadError}</span>
          </p>
        )}
        {importNotice && (
          <section className="agents-import" aria-label={labels.agentsImportTitle}>
            <strong>{labels.agentsImportTitle}</strong>
            <p>
              {importNotice.imported
                ? labels.agentsImportBody.replace("{file}", importNotice.renamedTo ?? "agents.json.imported")
                : importNotice.alreadyImported
                  ? labels.agentsImportAlready.replace("{file}", importNotice.renamedTo ?? "agents.json.imported")
                  : labels.agentsImportNotImported}
            </p>
            {importNotice.skipped > 0 && (
              <p>{labels.agentsImportSkipped.replace("{count}", String(importNotice.skipped))}</p>
            )}
            {importNotice.warnings?.length ? (
              <>
                <p>{labels.agentsImportWarnings}</p>
                <ul>
                  {importNotice.warnings.map((line, index) => <li key={index}>{line}</li>)}
                </ul>
              </>
            ) : null}
            <Button size="sm" variant="ghost" disabled={dismissing} onClick={() => void dismissImport()}>
              {labels.agentsImportDismiss}
            </Button>
          </section>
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
                {agent.builtin
                  ? <span className="agents-badge">{labels.agentsBuiltin}</span>
                  : agent.source === "workspace" && <span className="agents-badge">{labels.agentsSourceWorkspace}</span>}
              </button>
            </li>
          ))}
          <li>
            <button
              type="button"
              className={`agents-row is-add ${creating ? "is-selected" : ""}`}
              disabled={custom >= AGENT_LIMITS.maxCustom}
              title={custom >= AGENT_LIMITS.maxCustom ? labels.agentLimitReached : labels.agentsNew}
              onClick={() => requestOpen(null)}
            >
              <Icon name="plus" size={14} />
              <span>{labels.agentsNew}</span>
            </button>
          </li>
          <li>
            <button
              type="button"
              className={`agents-row is-add ${presets.open ? "is-selected" : ""}`}
              disabled={custom >= AGENT_LIMITS.maxCustom}
              title={custom >= AGENT_LIMITS.maxCustom ? labels.agentLimitReached : labels.agentsPresetsOpen}
              aria-expanded={presets.open}
              onClick={() => void presets.toggle()}
            >
              <Icon name="preset" size={14} />
              <span>{labels.agentsPresetsOpen}</span>
            </button>
          </li>
        </ul>

        <AgentEditor
          labels={labels}
          draft={value}
          prompt={prompt}
          creating={creating}
          dirty={dirty}
          saving={saving}
          error={error}
          deleteConfirm={deleteConfirm}
          models={models}
          recentModelRefs={recentModelRefs}
          effortOptions={effortOptions}
          onOpenProviders={onOpenProviders}
          onChange={(next) => draft.set(next)}
          onDuplicate={() => void duplicate()}
          onReset={() => void reset()}
          onDeleteRequest={() => setDeleteConfirm(true)}
          onDeleteConfirm={() => void remove()}
          onDeleteCancel={() => setDeleteConfirm(false)}
          bar={value.editable && (
            <DraftBar
              labels={draftBarLabels(labels)}
              dirty={dirty}
              saving={saving}
              invalid={dirty ? validateAgentDraft(value, agents.agents, labels) || undefined : undefined}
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
