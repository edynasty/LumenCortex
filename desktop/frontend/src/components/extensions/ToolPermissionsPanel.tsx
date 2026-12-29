import { useEffect, useMemo, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { normalizeQuery } from "../../lib/search-text";
import type { MCPAgentTool, ToolPermissions } from "../../types";
import { Icon } from "../primitives/Icon";
import { DraftBar, type DraftBarLabels } from "../settings/DraftBar";
import { draftStore, useDraft, useSwitchGuard } from "../settings/draft-store";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { settingsCopy } from "../settings/settings-copy";
import { SettingRow, SettingSection, SettingSwitch } from "../settings/SettingRow";
import { toolCopy, type CoreTool } from "./tool-copy";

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
  /** Shown while Core reports the retired Desktop file changed after its import. */
  legacyChanged: string;
  draftBar: DraftBarLabels;
  /** When a saved change applies. */
  effect: string;
};

type Props = {
  locale: Locale;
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

const CORE_TOOLS: [ToolEntry["category"], CoreTool[]][] = [
  ["built-in", ["search_text", "find_files", "git_status", "git_diff", "read_file", "list_dir", "write_file", "replace_in_file", "apply_patch", "bash"]],
  ["language", ["lsp_hover", "lsp_definition", "lsp_references", "lsp_document_symbols", "lsp_workspace_symbols", "lsp_diagnostics", "lsp_rename"]],
  ["subagents", ["spawn_subagent", "list_subagents", "wait_subagent"]],
];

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
export function ToolPermissionsPanel({ locale, workspace, mcpTools, labels, onConfigChanged, onError }: Props) {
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
  const [filter, setFilter] = useState("");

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
    for (const [category, names] of CORE_TOOLS) {
      for (const name of names) map.set(name, { name, description: toolCopy[locale][name], category });
    }
    for (const tool of mcpTools) {
      map.set(tool.name, {
        name: tool.name,
        description: tool.description || tool.toolName,
        category: "mcp",
      });
    }
    for (const name of [...permissions.disabled, ...inherited]) {
      if (!map.has(name)) {
        map.set(name, { name, description: "", category: "other" });
      }
    }
    return Array.from(map.values()).sort((a, b) =>
      a.category === b.category ? a.name.localeCompare(b.name) : a.category.localeCompare(b.category)
    );
  }, [locale, mcpTools, permissions.disabled, inherited]);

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

  const own = settingsCopy[locale];
  const query = normalizeQuery(filter);
  const shown = query ? entries.filter((entry) => normalizeQuery(`${entry.name} ${entry.description}`).includes(query)) : entries;
  const isOff = (name: string) => inherited.has(name) || disabled.has(name);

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
        <label className="search-field">
          <Icon name="search" size={13} />
          <input
            type="text"
            aria-label={own.toolsSearch}
            placeholder={own.toolsSearch}
            autoComplete="off"
            spellCheck={false}
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
            onKeyDown={(event) => {
              if (event.key !== "Escape" || !filter || event.nativeEvent.isComposing) return;
              event.stopPropagation();
              setFilter("");
            }}
          />
        </label>
      </div>
      <p className="setting-note">{global ? labels.globalDescription : labels.description}</p>
      {saved.legacyChanged && <p className="setting-note" role="alert">{labels.legacyChanged}</p>}

      {shown.length === 0 && <p className="setting-note" role="status">{own.toolsNone}</p>}
      {categories.map(([category, title]) => {
        const items = shown.filter((entry) => entry.category === category);
        if (!items.length) return null;
        const off = items.filter((entry) => isOff(entry.name)).length;
        return (
          <SettingSection key={category} title={title} count={items.length} actions={off > 0 && <span className="setting-quiet">{fill(own.overrides, { count: off })}</span>}>
            {items.map((entry) => {
              const locked = inherited.has(entry.name);
              return (
                <SettingRow key={entry.name} className="is-line" title={<span className="mono">{entry.name}</span>} hint={entry.description}>
                  {locked && <span className="setting-quiet" title={labels.globalDescription}>{labels.global}</span>}
                  <SettingSwitch
                    checked={!isOff(entry.name)}
                    label={entry.name}
                    title={isOff(entry.name) ? labels.disabled : labels.enabled}
                    disabled={!ready || busy || locked}
                    onChange={() => toggle(entry.name)}
                  />
                </SettingRow>
              );
            })}
          </SettingSection>
        );
      })}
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
