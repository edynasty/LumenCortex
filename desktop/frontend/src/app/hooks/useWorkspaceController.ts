import { useCallback, useContext, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { UpdateRecoveryContext } from "../../lib/desktop-update";
import { flushSync } from "react-dom";
import { bridge } from "../../lib/bridge";
import type { WorkspaceRoute } from "../workspace-route";
import type { ConfigState, WorkspaceState } from "../../types";

/** The sidebar lists them all; app_sessions.go lists no more (maxListedProjects). */
const MAX_RECENT_PROJECTS = 12;

function initialRecentProjects(): string[] {
  try {
    const value = JSON.parse(localStorage.getItem("lcx-recent-projects") || "[]");
    return Array.isArray(value)
      ? value.filter((item): item is string => typeof item === "string").slice(0, MAX_RECENT_PROJECTS)
      : [];
  } catch {
    return [];
  }
}

const emptyConfig: ConfigState = {
  workspace: "",
  trusted: false,
  model: "",
  failover: [],
  models: [],
  warnings: [],
  globalPath: "",
  globalDigest: "",
  // Zero limits mark the placeholder before Core's first answer; Core's bounds start at 1.
  concurrency: {
    current: { maxAgents: 0, maxChildrenPerParent: 0 },
    default: { maxAgents: 0, maxChildrenPerParent: 0 },
    max: { maxAgents: 0, maxChildrenPerParent: 0 },
  },
};

type Options = {
  setError: Dispatch<SetStateAction<string>>;
  activationWarning?: string;
};

type Update = SetStateAction<WorkspaceState>;
type Setter = Dispatch<Update>;
const boundaries = new WeakMap<Setter, () => (update: Update) => boolean>();
const ownerGenerations = new WeakMap<Setter, () => number | undefined>();

/** The controller's owner switches before React re-renders its event listeners. */
export function currentWorkspaceGeneration(set: Setter): number | undefined {
  return ownerGenerations.get(set)?.();
}

/** Capture the window projection boundary before an asynchronous read or mutation. */
export function beginWorkspaceUpdate(set: Setter): (update: Update) => boolean {
  return boundaries.get(set)?.() ?? ((update) => { set(update); return true; });
}

export function readWorkspace(set: Setter, project: (state: WorkspaceState) => WorkspaceState = (state) => state) {
  const commit = beginWorkspaceUpdate(set);
  return bridge.state().then((state) => commit(project(state)));
}

function sameOwner(a: WorkspaceState, b: WorkspaceState): boolean {
  return a.workspace === b.workspace && (a.workspaceGeneration ?? 0) === (b.workspaceGeneration ?? 0);
}

/** A local patch committed after a snapshot read was issued, which that snapshot may not reflect. */
type RetainedPatch = { stamp: number; apply: (state: WorkspaceState) => WorkspaceState };
const MAX_RETAINED_PATCHES = 64;

/** Go time.Time JSON: compare whole UTC seconds and a separate, exact nanosecond fraction. */
function sessionTimeParts(value: string | undefined): [seconds: number, nanos: number] | undefined {
  const match = value && /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(?:Z|([+-])([01]\d|2[0-3]):([0-5]\d))$/.exec(value);
  if (!match) return undefined;
  const [, local, fraction = "", sign, hours, minutes] = match;
  const localMs = Date.parse(`${local}Z`);
  // Date.parse may normalize invalid calendar dates or 24:00:00 instead of rejecting them.
  if (!Number.isFinite(localMs) || !new Date(localMs).toISOString().startsWith(local)) return undefined;
  const offsetSeconds = sign ? (sign === "+" ? 1 : -1) * (Number(hours) * 60 + Number(minutes)) * 60 : 0;
  return [localMs / 1000 - offsetSeconds, Number(fraction.padEnd(9, "0"))];
}

/** Undefined means unknown, not equal. updatedAt is a wall-clock time, not a transaction version. */
function compareSessionTimes(a: string | undefined, b: string | undefined): number | undefined {
  const left = sessionTimeParts(a);
  const right = sessionTimeParts(b);
  if (!left || !right) return undefined;
  return left[0] - right[0] || left[1] - right[1];
}

/**
 * Keep the base row only when its updatedAt is strictly later than the patch row's. Equal or
 * unknown timestamps keep the patch, as before (OPUS-R5-A01).
 */
function keepNewerRows(base: WorkspaceState, next: WorkspaceState): WorkspaceState {
  if (next.sessions === base.sessions) return next;
  const known = new Map(base.sessions.map((row) => [row.id, row]));
  let kept = false;
  const sessions = next.sessions.map((row) => {
    const was = known.get(row.id);
    if (!was || was === row) return row;
    const order = compareSessionTimes(was.updatedAt, row.updatedAt);
    if (order === undefined || order <= 0) return row;
    kept = true;
    return was;
  });
  return kept ? { ...next, sessions } : next;
}

export function useWorkspaceController({ setError, activationWarning }: Options) {
  const [state, publish] = useState<WorkspaceState>({ workspace: "", sessions: [], activeRuns: [] });
  useEffect(() => {
    if (state.schedulerActivationUnknown && activationWarning) setError(activationWarning);
  }, [state.schedulerActivationUnknown, state.workspaceGeneration, activationWarning, setError]);
  const current = useRef(state);
  const [config, setConfig] = useState<ConfigState>(emptyConfig);
  const [configError, setConfigError] = useState("");
  const configRequest = useRef(0);
  const clock = useRef(0);
  // Full snapshots and local patches keep separate commit boundaries (OPUS-R5-A01). A snapshot is
  // superseded only by a newer snapshot; a patch only by any later commit. A snapshot that arrives
  // after a newer patch is installed with every patch it may not reflect applied again on top, so a
  // one-row patch neither discards the snapshot's other domains (activeRuns) nor is lost to it, and
  // a confirmed deletion stays applied.
  const accepted = useRef(0);
  const snapshotSeq = useRef(0);
  const snapshotFloor = useRef(0);
  const patches = useRef<RetainedPatch[]>([]);
  const install = useCallback((snapshot: WorkspaceState, seq: number, open: boolean, owner = current.current) => {
    const before = current.current;
    let next = snapshot;
    if (open) {
      if ((next.workspaceGeneration ?? 0) < (before.workspaceGeneration ?? 0)) return false;
      if ((next.workspaceGeneration ?? 0) === (before.workspaceGeneration ?? 0) && seq < accepted.current) return false;
      if (!sameOwner(next, before)) {
        patches.current = [];
        // Never offer the previous project's trust action while the new configuration is in flight.
        configRequest.current++;
        setConfig(emptyConfig);
        setConfigError("");
      }
    } else if (seq < snapshotSeq.current || seq < snapshotFloor.current || !sameOwner(owner, before) || !sameOwner(next, before)) {
      return false;
    } else {
      for (const patch of patches.current) {
        if (patch.stamp >= seq) next = keepNewerRows(next, patch.apply(next));
      }
    }
    snapshotSeq.current = Math.max(snapshotSeq.current, seq);
    patches.current = patches.current.filter((patch) => patch.stamp >= snapshotSeq.current);
    accepted.current = Math.max(accepted.current, seq);
    current.current = next;
    publish(next);
    return true;
  }, []);
  const patch = useCallback((apply: RetainedPatch["apply"], seq: number, owner: WorkspaceState) => {
    const before = current.current;
    if (seq < accepted.current || !sameOwner(owner, before)) return false;
    const next = keepNewerRows(before, apply(before));
    if (!sameOwner(next, before)) return false;
    patches.current.push({ stamp: clock.current, apply });
    if (patches.current.length > MAX_RETAINED_PATCHES) {
      // A snapshot issued before the forgotten patch committed can no longer be reconciled with it.
      snapshotFloor.current = Math.max(snapshotFloor.current, patches.current.shift()!.stamp + 1);
    }
    accepted.current = Math.max(accepted.current, seq);
    current.current = next;
    publish(next);
    return true;
  }, []);
  const capture = useCallback(() => {
    const owner = current.current;
    const seq = ++clock.current;
    return (update: Update) => typeof update === "function"
      ? patch(update, seq, owner)
      : install(update, seq, false, owner);
  }, [install, patch]);
  const setState = useCallback<Setter>((update) => { capture()(update); }, [capture]);
  boundaries.set(setState, capture);
  ownerGenerations.set(setState, () => current.current.workspaceGeneration);
  const [recentProjects, setRecentProjects] = useState<string[]>(initialRecentProjects);
  // A clean restart already reattached the project in Go. Adopt its new generation without
  // issuing a second OpenWorkspace (ordinary reads deliberately reject a changed generation).
  const refreshAfterRestart = useCallback(async () => {
    const owner = current.current;
    const seq = ++clock.current;
    const next = await bridge.state();
    if (sameOwner(owner, current.current) && (next.workspace === owner.workspace || !next.workspace) &&
        (next.workspaceGeneration ?? 0) > (owner.workspaceGeneration ?? 0)) install(next, seq, true);
  }, [install]);
  const updateRecovery = useContext(UpdateRecoveryContext);
  const reconciled = useRef(0);
  useEffect(() => {
    if (updateRecovery <= reconciled.current) return;
    reconciled.current = updateRecovery;
    void refreshAfterRestart().catch((error) => setError(String(error)));
  }, [updateRecovery, refreshAfterRestart, setError]);
  const [opening, setOpening] = useState(false);
  const [trusting, setTrusting] = useState(false);

  // Reopening the app returns to the project the user last worked in. A project that can no
  // longer be opened (moved, deleted) leaves the welcome screen instead of showing an error.
  useEffect(() => {
    let cancelled = false;
    (async () => {
      const seq = ++clock.current;
      const current = await bridge.state();
      if (cancelled || !install(current, seq, true)) return;
      const last = initialRecentProjects()[0];
      if (current.workspace || !last) return;
      setOpening(true);
      try {
        const seq = ++clock.current;
        const opened = await bridge.openWorkspace(last);
        if (!cancelled) install(opened, seq, true);
      } catch (cause) {
        // A missing recent directory is routine. A refused database upgrade needs action.
        if (!cancelled && /SCHEMA_TOO_NEW|database schema is newer/.test(String(cause))) setError(String(cause));
      } finally {
        if (!cancelled) setOpening(false);
      }
    })().catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [install]);
  useEffect(() => {
    if (!state.workspace) return;
    setRecentProjects((current) => {
      const next = [
        state.workspace,
        ...current.filter((path) => path !== state.workspace),
      ].slice(0, MAX_RECENT_PROJECTS);
      localStorage.setItem("lcx-recent-projects", JSON.stringify(next));
      return next;
    });
  }, [state.workspace]);

  // Only the newest read is applied: a slow read of the previous project, or one started before a
  // save, must not replace what a later read returned.
  const refreshConfig = useCallback(async (): Promise<void> => {
    const request = ++configRequest.current;
    try {
      const next = await bridge.configState();
      if (request !== configRequest.current) return;
      setConfig(next);
      setConfigError("");
    } catch (err) {
      if (request !== configRequest.current) return;
      // Do not present a previous project's model or trust as the current configuration.
      setConfig(emptyConfig);
      setConfigError(String(err));
    }
  }, []);

  useEffect(() => {
    void refreshConfig();
  }, [refreshConfig, state.workspace, state.workspaceGeneration]);

  // lumencortex.json may change in an editor or the CLI while the app is in the background. The
  // listener needs one stable function so it can be removed.
  useEffect(() => {
    const reload = () => void refreshConfig();
    window.addEventListener("focus", reload);
    return () => window.removeEventListener("focus", reload);
  }, [refreshConfig]);

  // Recent projects whose directory is gone (moved, deleted, unmounted volume) are greyed in the
  // menus and offered for removal. Checked whenever the list changes and when the app regains
  // focus, since a folder can disappear while the app is in the background.
  const [missingProjects, setMissingProjects] = useState<string[]>([]);
  useEffect(() => {
    let cancelled = false;
    const check = () => {
      if (recentProjects.length === 0) {
        setMissingProjects([]);
        return;
      }
      bridge.missingDirectories(recentProjects)
        .then((missing) => { if (!cancelled) setMissingProjects(missing ?? []); })
        .catch(() => undefined);
    };
    check();
    window.addEventListener("focus", check);
    return () => {
      cancelled = true;
      window.removeEventListener("focus", check);
    };
  }, [recentProjects]);

  // Removing a recent entry only edits Desktop's list; the directory itself is never touched.
  const removeRecentProject = useCallback((path: string) => {
    setRecentProjects((current) => {
      const next = current.filter((item) => item !== path);
      localStorage.setItem("lcx-recent-projects", JSON.stringify(next));
      return next;
    });
  }, []);

  // An open may fail after schema recovery has already reattached the original project.
  // Refresh the generation, but report the refusal and never retry a workspace mutation.
  const open = useCallback(async (request: () => Promise<WorkspaceState>, onChange?: (path: string) => void): Promise<string | null> => {
    const seq = ++clock.current;
    const owner = current.current;
    setError("");
    setOpening(true);
    try {
      const opened = await request();
      if (!install(opened, seq, true)) return null;
      // PickWorkspace also returns the current state on cancel. Only arrange a new tab for a real switch.
      if (opened.workspace !== owner.workspace) onChange?.(opened.workspace);
      return opened.workspace;
    } catch (err) {
      if (owner.workspace && sameOwner(owner, current.current)) {
        // If the read is unavailable, keep the original error and projection.
        await refreshAfterRestart().catch(() => undefined);
      }
      setError(String(err));
      return null;
    } finally {
      setOpening(false);
    }
  }, [install, refreshAfterRestart, setError]);
  const pickWorkspace = useCallback((onChange?: (path: string) => void) => open(() => bridge.pickWorkspace(), onChange), [open]);
  const openWorkspace = useCallback((path: string) => open(() => bridge.openWorkspace(path)), [open]);

  // Answers "" once the project is trusted, else why it is not, for the caller to show. The usual refusal is a global file changed
  // since it was read, so a failure reads it again: the next try must carry the current digest.
  const trustWorkspace = useCallback(async (): Promise<string> => {
    if (opening || !state.workspace || config.workspace !== state.workspace || !sameOwner(state, current.current)) {
      return "WORKSPACE_CHANGED";
    }
    setTrusting(true);
    setError("");
    const request = ++configRequest.current;
    try {
      const next = await bridge.trustWorkspace(config.globalDigest, state.workspaceGeneration ?? 0);
      if (!sameOwner(state, current.current) || next.workspace !== state.workspace) return "WORKSPACE_CHANGED";
      if (request === configRequest.current) setConfig(next);
      return "";
    } catch (err) {
      const message = String(err);
      await refreshConfig();
      return message;
    } finally {
      setTrusting(false);
    }
  }, [config.globalDigest, config.workspace, opening, state, refreshConfig, setError]);

  return {
    state,
    liveRevision: accepted.current,
    setState,
    recentProjects,
    missingProjects,
    removeRecentProject,
    config,
    configError,
    refreshConfig,
    refreshAfterRestart,
    trustWorkspace,
    trusting,
    opening,
    pickWorkspace,
    openWorkspace,
  };
}

type OmpImportSheetOptions = {
  workspace: string;
  setWorkspaceState: Setter;
  setError: (message: string) => void;
  resetSessionRuntime: () => void;
  setRoute: (route: WorkspaceRoute) => void;
};

// The sheet's contract: whether it is open, which plugin's source it opens on, how it is opened or
// closed, and the session to open after an import.
export type OmpImportSheet = {
  open: boolean;
  /** The source the opening entry named; the dialog preselects it when Core runs that source. */
  sourceId: string;
  setOpen: (open: boolean) => void;
  /** Opens on one plugin's import source (empty when Core reports none). */
  openFor: (sourceId: string, path?: string) => void;
  openSession: (sessionId: string) => Promise<void>;
};

// The OMP import sheet (ADR-0011): whether it is open, and what happens after an import. An import
// writes sessions this app did not create itself, so the workspace is read again before the
// imported root is selected; the native thread view then shows it. A project switch closes the
// sheet, because its list belongs to the previous workspace.
export function useOmpImportSheet({ workspace, setWorkspaceState, setError, resetSessionRuntime, setRoute }: OmpImportSheetOptions): OmpImportSheet {
  const [sheet, setSheet] = useState<{ path: string; source: string }>();
  const open = sheet?.path === workspace;
  const sourceId = sheet?.source ?? "";
  // A cross-project action can arrive in the same render as the new owner.
  // Never render source handles in a different workspace, even for one frame.
  useEffect(() => {
    setSheet((current) => current?.path === workspace ? current : undefined);
  }, [workspace]);
  const openFor = useCallback((source: string, path = workspace) => setSheet({ path, source }), [workspace]);
  const setOpen = useCallback((visible: boolean) => {
    if (visible) openFor("");
    else setSheet(undefined);
  }, [openFor]);

  const openSession = useCallback(async (sessionId: string) => {
    setOpen(false);
    resetSessionRuntime();
    try {
      // The session list commits before the route: a tab for a thread must never render without it.
      let accepted = false;
      const commit = beginWorkspaceUpdate(setWorkspaceState);
      const next = await bridge.state();
      flushSync(() => { accepted = commit(next); });
      if (!accepted) return;
    } catch (err) {
      setError(String(err));
    }
    setRoute({ kind: "thread", sessionId });
  }, [resetSessionRuntime, setError, setRoute, setWorkspaceState]);

  return { open, sourceId, setOpen, openFor, openSession };
}
