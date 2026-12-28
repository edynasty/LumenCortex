import { useEffect, useMemo, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { MCPAgentTool, ToolPermissions } from "../../types";
import { Icon } from "../primitives/Icon";
import { DraftBar, type DraftBarLabels } from "../settings/DraftBar";
import { draftStore, useDraft, useSwitchGuard } from "../settings/draft-store";
import { SegmentedControl } from "../primitives/SegmentedControl";

type Labels = {
  title: string;
  description: string;
  globalDescription: string;
  global: string;
  project: string;
  builtIn: string;
  language: string;
  subagents: string;
  mcp: string;
  other: string;
  enabled: string;
  disabled: string;
  empty: string;
  /** Shown while Core reports the retired Desktop file changed after its import. */
  legacyChanged: string;
  draftBar: DraftBarLabels;
  /** When a saved change applies. */
  effect: string;
};

type Props = {
  workspace: string;
  mcpTools: MCPAgentTool[];
  onConfigChanged?: () => void;
  labels: Labels;
  onError: (message: string) => void;
};

type ToolEntry = {
  name: string;
  description: string;
  category: "built-in" | "language" | "subagents" | "mcp" | "other";
};

const builtIns: ToolEntry[] = [
  ["search_text", "Search repository text", "built-in"],
  ["find_files", "Find repository files", "built-in"],
  ["git_status", "Read Git status", "built-in"],
  ["git_diff", "Read Git diff", "built-in"],
  ["read_file", "Read workspace files", "built-in"],
  ["list_dir", "List workspace directories", "built-in"],
  ["write_file", "Create or replace files", "built-in"],
  ["replace_in_file", "Replace exact text in files", "built-in"],
  ["apply_patch", "Apply atomic file patches", "built-in"],
  // The command tool's model-visible name since ADR-0019; Core stores a policy naming "shell" as "bash".
  ["bash", "Run shell commands", "built-in"],
].map(([name, description, category]) => ({ name, description, category: category as ToolEntry["category"] }));

const languageTools: ToolEntry[] = [
  ["lsp_hover", "Language hover/type information"],
  ["lsp_definition", "Find definitions"],
  ["lsp_references", "Find references"],
  ["lsp_document_symbols", "Document symbols"],
  ["lsp_workspace_symbols", "Workspace symbols"],
  ["lsp_diagnostics", "Language diagnostics"],
  ["lsp_rename", "Preview symbol rename edits"],
].map(([name, description]) => ({ name, description, category: "language" as const }));

const subagentTools: ToolEntry[] = [
  ["spawn_subagent", "Spawn a bounded read-only child agent"],
  ["list_subagents", "List child agents"],
  ["wait_subagent", "Wait for a child agent result"],
].map(([name, description]) => ({ name, description, category: "subagents" as const }));

const NO_PERMISSIONS: ToolPermissions = { disabled: [], revision: 0 };

/**
 * The draft keeps its policy's CAS token (globalDigest or revision) and original disabled list.
 */
type PermissionsDraft = ToolPermissions & { base?: string[] };

const samePermissions = (a: ToolPermissions, b: ToolPermissions) =>
  [...a.disabled].sort().join("\n") === [...b.disabled].sort().join("\n");

/**
 * The draft replayed over a newer policy: the person's own changes (what they disabled or enabled
 * relative to the policy they edited) applied to Core's current list, carrying its revision. Whatever
 * another edit changed in between stays as Core has it.
 */
export function rebasePermissions(draft: PermissionsDraft, current: ToolPermissions): PermissionsDraft {
  const base = new Set(draft.base ?? []);
  const mine = new Set(draft.disabled);
  const next = new Set(current.disabled);
  for (const name of mine) if (!base.has(name)) next.add(name);
  for (const name of base) if (!mine.has(name)) next.delete(name);
  return { ...current, disabled: Array.from(next).sort(), base: [...current.disabled] };
}

/**
 * Show inherited denials in the project without copying them into its policy. A project can add
 * restrictions, never lift global ones. Changing scope is guarded just like changing an MCP target.
 */
export function ToolPermissionsPanel({ workspace, mcpTools, labels, onConfigChanged, onError }: Props) {
  const [policy, setPolicy] = useState<ToolPermissions>(NO_PERMISSIONS);
  const [loaded, setLoaded] = useState<string | null>(null);
  const [scope, setScope] = useState<"global" | "project">(() =>
    !workspace || draftStore.get(workspace, "permissions")?.target === "global" ? "global" : "project");
  const global = scope === "global";
  const ready = loaded === workspace && (global ? policy.globalDigest !== undefined : policy.scope !== "global");
  const saved = useMemo<ToolPermissions>(() => !global ? policy : {
    scope: "global", revision: 0, disabled: policy.globalDisabled ?? policy.disabled, globalDigest: policy.globalDigest,
  }, [global, policy]);
  const inherited = useMemo(() => new Set(global ? [] : policy.globalDisabled), [global, policy]);
  const draft = useDraft<PermissionsDraft>({ project: workspace, editor: "permissions", target: scope, baseline: saved, equals: samePermissions, ready });
  const guard = useSwitchGuard(draft);
  const permissions = draft.value;
  const [busy, setBusy] = useState(false);
  const [reloads, setReloads] = useState(0);

  // A kept draft edited over an older policy is replayed over the one just read, so the next save sends
  // the person's changes with the current token instead of the old list with it.
  const { set: setDraft } = draft;
  const draftRevision = draft.dirty && draft.target === scope ? (global ? permissions.globalDigest : permissions.revision) : undefined;
  useEffect(() => {
    if (!ready || draftRevision === undefined) return;
    if (global ? draftRevision === saved.globalDigest : draftRevision === saved.revision && permissions.attachmentId === saved.attachmentId) return;
    setDraft((current) => rebasePermissions(current, saved));
  }, [ready, draftRevision, permissions.attachmentId, global, saved, setDraft]);

  useEffect(() => {
    setLoaded(null);
    let cancelled = false;
    bridge.toolPermissions()
      .then((value) => {
        if (cancelled) return;
        setPolicy(value);
        setLoaded(workspace);
      })
      .catch((err) => {
        if (!cancelled) onError(String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [onError, workspace, reloads]);

  const entries = useMemo(() => {
    const map = new Map<string, ToolEntry>();
    for (const entry of [...builtIns, ...languageTools, ...subagentTools]) map.set(entry.name, entry);
    for (const tool of mcpTools) {
      map.set(tool.name, {
        name: tool.name,
        description: tool.description || tool.toolName,
        category: "mcp",
      });
    }
    for (const name of [...permissions.disabled, ...inherited]) {
      if (!map.has(name)) {
        map.set(name, { name, description: name, category: "other" });
      }
    }
    return Array.from(map.values()).sort((a, b) =>
      a.category === b.category ? a.name.localeCompare(b.name) : a.category.localeCompare(b.category)
    );
  }, [mcpTools, permissions.disabled, inherited]);

  const disabled = useMemo(() => new Set(permissions.disabled), [permissions.disabled]);

  function toggle(name: string) {
    if (!ready) return;
    draft.set((current) => {
      const next = new Set(current.disabled);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return { ...current, disabled: Array.from(next).sort(), base: current.base ?? [...current.disabled] };
    });
  }

  async function save() {
    if (!ready || busy || !draft.dirty || draft.target !== scope) return false;
    setBusy(true);
    try {
      // The draft's own token: Core refuses it when the policy moved on since the draft was edited.
      // The new baseline equals the draft, which then clears itself.
      setPolicy(await bridge.saveToolPermissions({
        disabled: permissions.disabled, revision: permissions.revision,
        ...(global ? { scope: "global", globalDigest: permissions.globalDigest }
          : { scope: permissions.scope, attachmentId: permissions.attachmentId }),
      }));
      if (global) onConfigChanged?.();
      return true;
    } catch (err) {
      onError(String(err));
      // A refused or unknown save leaves the draft; reading the policy again replays the person's
      // changes over Core's current one, which they then see and save deliberately.
      setReloads((count) => count + 1);
      return false;
    } finally {
      setBusy(false);
    }
  }

  const categories: Array<[ToolEntry["category"], string]> = [
    ["built-in", labels.builtIn],
    ["language", labels.language],
    ["subagents", labels.subagents],
    ["mcp", labels.mcp],
    ["other", labels.other],
  ];

  return (
    <>
      <div className="pane-toolbar">
        <SegmentedControl
          ariaLabel={labels.title}
          value={scope}
          onChange={(target: "global" | "project") => guard.request(target, () => setScope(target))}
          options={[
            { value: "global", label: labels.global, disabled: busy || policy.globalDigest === undefined },
            { value: "project", label: labels.project, disabled: busy || !workspace || policy.scope === "global" },
          ]}
        />
        <p className="pane-hint">{global ? labels.globalDescription : labels.description}</p>
      </div>
      {saved.legacyChanged && <p className="pane-intro" role="alert">{labels.legacyChanged}</p>}

      {!entries.length ? (
        <div className="empty-state">
          <Icon name="permission" size={22} />
          <h3>{labels.empty}</h3>
        </div>
      ) : (
        categories.map(([category, title]) => {
          const items = entries.filter((entry) => entry.category === category);
          if (!items.length) return null;
          return (
            <section className="pane-section" key={category}>
              <h4>{title} <span className="muted">· {items.length}</span></h4>
              <ul className="setting-list">
                {items.map((entry) => {
                  const locked = inherited.has(entry.name);
                  const isDisabled = locked || disabled.has(entry.name);
                  return (
                    <li key={entry.name} className="setting-list-row">
                      <span className="mono extensions-tool-name">{entry.name}</span>
                      <span className="extensions-tool-desc">{entry.description}</span>
                      <span className="toolbar-spacer" />
                      {locked && <span className="muted" title={labels.globalDescription}>{labels.global}</span>}
                      <button
                        disabled={!ready || busy || locked}
                        type="button"
                        className="switch"
                        role="switch"
                        aria-checked={!isDisabled}
                        aria-label={entry.name}
                        title={isDisabled ? labels.disabled : labels.enabled}
                        onClick={() => toggle(entry.name)}
                      >
                        <span />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          );
        })
      )}
      <DraftBar
        labels={labels.draftBar}
        dirty={draft.dirty}
        saving={busy}
        effect={labels.effect}
        onSave={save}
        onDiscard={draft.discard}
        pending={guard.pending}
      />
    </>
  );
}
