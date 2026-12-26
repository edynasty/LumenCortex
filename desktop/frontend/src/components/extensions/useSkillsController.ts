import { useCallback, useEffect, useMemo, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { Skill, SkillScope } from "../../types";
import { draftStore, sameDraft, useDraft, useSwitchGuard } from "../settings/draft-store";

const template =
  "---\n" +
  "name: New Skill\n" +
  "description: Describe when this skill should be used.\n" +
  "---\n\n" +
  "# Instructions\n\n" +
  "Add project-specific development instructions here.\n";

type Options = {
  workspace: string;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  onError: (message: string) => void;
};

/** What the skill editor edits: the id (a new skill only) and the body. */
export type SkillForm = { id: string; content: string };

/** A row's identity: the id alone is not unique, a shadowed duplicate shares it with the winner. */
export function skillKey(skill: Pick<Skill, "scope" | "source" | "id">) {
  return `${skill.scope}:${skill.source}:${skill.id}`;
}

/** A row Core lists for its conflict only: a shadowed duplicate or a broken link has no body. */
export function skillBlocked(skill: Skill | null) {
  return Boolean(skill && (skill.shadowedBy || skill.error));
}

/** The draft target of a new skill: the scope it is saved into. A row key never starts with "new:". */
const newTarget = (view: SkillScope) => `new:${view}`;
const CHANGED = "\u0000";

/**
 * The Skills pane's state. A scope lists every skill Core discovered there, including the ones a
 * higher root or the project scope shadows; "effective" lists only the winners a run may use
 * (ADR-0015). Every mutation goes to Core through the typed bridge. The body is a draft over the
 * loaded one (docs/desktop-2.0/module-1-shell/DESIGN.md §7.3).
 */
export function useSkillsController({ workspace, trusted, onError }: Options) {
  // Reopened with unsaved edits: the pane opens where they were made.
  const [restored] = useState(() => draftStore.get(workspace, "skill")?.target);
  const restoredNew = restored?.startsWith("new:") ? (restored.slice(4) as SkillScope) : undefined;
  const [effective, setEffective] = useState<Skill[]>([]);
  const [globalSkills, setGlobalSkills] = useState<Skill[]>([]);
  const [projectSkills, setProjectSkills] = useState<Skill[]>([]);
  const [listed, setListed] = useState(false);
  const [view, setViewState] = useState<SkillScope>(
    restoredNew ?? (restored?.startsWith("global:") ? "global" : "project"),
  );
  const [selectedKey, setSelectedKey] = useState(restored && !restoredNew ? restored : "");
  const [creating, setCreating] = useState(restoredNew !== undefined);
  /** The body Core returned for a row, keyed by the row. */
  const [loaded, setLoaded] = useState<{ key: string; content: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [copyOpen, setCopyOpen] = useState(false);

  const refresh = useCallback(async () => {
    if (!workspace) {
      setEffective([]);
      setGlobalSkills([]);
      setProjectSkills([]);
      return;
    }
    try {
      const [nextEffective, nextGlobal, nextProject] = await Promise.all([
        bridge.skills("effective"),
        bridge.skills("global"),
        bridge.skills("project"),
      ]);
      setEffective(nextEffective);
      setGlobalSkills(nextGlobal);
      setProjectSkills(nextProject);
      setListed(true);
    } catch (err) {
      onError(String(err));
    }
  }, [onError, workspace]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const listFor = useCallback(
    (scope: SkillScope) => (scope === "effective" ? effective : scope === "global" ? globalSkills : projectSkills),
    [effective, globalSkills, projectSkills],
  );
  const skills = listFor(view);
  const selected = useMemo(() => skills.find((skill) => skillKey(skill) === selectedKey) ?? null, [skills, selectedKey]);
  const blocked = skillBlocked(selected);
  /** A skill Core writes: LumenCortex's own root, not a link. Everything else is read-only. */
  const editable = Boolean(selected && !selected.readOnly && !blocked);
  const canToggle = Boolean(selected && !blocked);
  /** How many skills a run of this workspace actually receives (trusted project roots only). */
  const reachable = useMemo(() => {
    if (trusted) return effective.filter((skill) => skill.enabled && !skillBlocked(skill)).length;
    // An untrusted project may opt out, but cannot enable or replace a global winner.
    const enabled = new Set(effective.filter((skill) => skill.enabled).map((skill) => skill.id));
    return globalSkills.filter((skill) => skill.enabled && !skillBlocked(skill) && enabled.has(skill.id)).length;
  }, [effective, globalSkills, trusted]);

  const target = creating ? newTarget(view) : selectedKey;
  const loading = Boolean(selected && !blocked && loaded?.key !== selectedKey);
  const baseline = useMemo<SkillForm>(
    () => (creating ? { id: "", content: template } : { id: selected?.id ?? "", content: loaded?.key === selectedKey ? loaded.content : "" }),
    [creating, loaded, selected?.id, selectedKey],
  );
  const draft = useDraft({ project: workspace, editor: "skill", target, baseline, equals: sameDraft, ready: !loading });
  const guard = useSwitchGuard(draft);
  const form = draft.value;

  // A view switch or a mutation can leave the selection pointing at a row that is gone. A blocked
  // row opens for its details when the user picks it, but is never picked on the user's behalf.
  useEffect(() => {
    if (!listed || creating) return;
    if (selectedKey && skills.some((skill) => skillKey(skill) === selectedKey)) return;
    // The skill went away while its body held unsaved edits: they become a new skill of that scope,
    // so saving recreates it instead of the edits vanishing.
    const orphan = draftStore.get<SkillForm>(workspace, "skill");
    if (selectedKey && orphan?.target === selectedKey && view !== "effective") {
      draftStore.set(workspace, "skill", { target: newTarget(view), value: orphan.value });
      setSelectedKey("");
      setCreating(true);
      return;
    }
    const first = skills.find((skill) => !skillBlocked(skill));
    const next = first ? skillKey(first) : "";
    if (next !== selectedKey) setSelectedKey(next);
  }, [creating, listed, selectedKey, skills, view, workspace]);

  // Core has no body for a blocked row (for a shadowed id it would answer with the winner's). The body
  // is loaded once per row; a refresh of the lists (toggle, another save) does not reload it.
  const skillScope = selected?.scope;
  const source = selected?.source;
  const id = selected?.id;
  const basis = selected?.basis;
  useEffect(() => {
    if (!loading || !skillScope || !source || !id || !basis) return;
    const key = selectedKey;
    let cancelled = false;
    bridge.skillContent({ catalogScope: view, skillScope, source, id, basis })
      .then((next) => {
        if (!cancelled) setLoaded({ key, content: next });
      })
      .catch((err) => {
        if (!cancelled) onError(String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [basis, id, loading, onError, selectedKey, skillScope, source, view]);

  function select(key: string) {
    guard.request(key, () => {
      setSelectedKey(key);
      setCreating(false);
    });
  }

  function beginNew() {
    guard.request(newTarget(view), () => {
      setSelectedKey("");
      setCreating(true);
    });
  }

  function setView(next: SkillScope) {
    // The selection survives a view that lists the same row; a new skill moves to the new scope.
    const keeps = !creating && selectedKey !== "" && listFor(next).some((skill) => skillKey(skill) === selectedKey);
    const nextTarget = keeps ? selectedKey : creating && next !== "effective" ? newTarget(next) : CHANGED;
    guard.request(nextTarget, () => {
      setViewState(next);
      if (creating && next === "effective") setCreating(false);
    });
  }

  async function save() {
    const scope = selected ? selected.scope : view;
    const id = (selected?.id ?? form.id).trim();
    if (scope === "effective" || !id || !form.content.trim() || busy || (selected && !editable)) return false;
    const content = form.content;
    setBusy(true);
    try {
      await bridge.saveSkill(scope, id, content);
      await refresh();
      const key = skillKey({ scope, source: "lumencortex", id });
      // The saved body is the new baseline; the draft is cleared in the same render.
      setLoaded({ key, content });
      draft.discard();
      setSelectedKey(key);
      setCreating(false);
      return true;
    } catch (err) {
      onError(String(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  /** Copy a foreign skill into the scope's LumenCortex root; the copy then shadows the original. */
  async function saveAsCopy() {
    if (!selected || blocked || busy) return;
    setBusy(true);
    try {
      await bridge.saveSkill(selected.scope, selected.id, baseline.content);
      setCopyOpen(false);
      await refresh();
      setSelectedKey(skillKey({ scope: selected.scope, source: "lumencortex", id: selected.id }));
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!selected || !editable || busy) return;
    setBusy(true);
    try {
      await bridge.deleteSkill(selected.scope, selected.id);
      setDeleteOpen(false);
      draft.discard();
      setSelectedKey("");
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function toggleEnabled() {
    if (!selected || !canToggle || busy) return;
    setBusy(true);
    try {
      await bridge.setSkillEnabled(selected.scope, selected.id, !selected.enabled);
      await refresh();
    } catch (err) {
      onError(String(err));
    } finally {
      setBusy(false);
    }
  }

  return {
    effective,
    skills,
    view,
    setView,
    selectedKey,
    select,
    selected,
    creating,
    blocked,
    form,
    setForm: draft.set,
    dirty: draft.dirty && draft.target === target,
    discard: draft.discard,
    pending: guard.pending,
    loading,
    busy,
    deleteOpen,
    setDeleteOpen,
    copyOpen,
    setCopyOpen,
    editable,
    canToggle,
    reachable,
    beginNew,
    save,
    saveAsCopy,
    remove,
    toggleEnabled,
  };
}
