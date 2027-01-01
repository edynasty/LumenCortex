/*
 * The projects the window lists (lib/projects.ts) and what can be done to them without opening them.
 * The open project's threads are the window's own live state; the others arrive from Desktop's readers
 * (`project:state`), which also know what every run is on and which results nobody has seen.
 */
import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { bridge, onProjectState } from "../../lib/bridge";
import { invalidateSession } from "../../lib/session-invalidation";
import { byPosition, listThreads, projectNames, settleOrder, settlePositions, type ListedProject, type ListedThread, type Position } from "../../lib/projects";
import type { ProjectState, SessionUIPatch, WorkspaceState } from "../../types";
import { workbench } from "../../workbench/store/store";
import type { WorkspaceRoute } from "../workspace-route";
import { readWorkspace } from "./useWorkspaceController";

const ORDER_KEY = "lcx-project-order";

function savedOrder(): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(ORDER_KEY) ?? "[]");
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
  } catch {
    return [];
  }
}

/** Where the window goes in a project it is opening, once the project's tabs are there. */
export type Arrival = { path: string; route: WorkspaceRoute };

type Input = {
  state: WorkspaceState;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  directory: string | null;
  switching: boolean;
  activeRunIds: ReadonlySet<string>;
  /** The projects opened before, the latest first, and those whose folder is gone. */
  recent: readonly string[];
  missing: readonly string[];
  /** The thread in front, "" for none. */
  front: string;
  setRoute: (route: WorkspaceRoute) => void;
  arrival: { current: Arrival | null };
  /** Opens a project, or the one the user picks; its path, or null when that failed. */
  openWorkspace: (path: string) => Promise<string | null>;
  pickWorkspace: (onChange?: (path: string) => void) => Promise<string | null>;
  /** Another project came to the front: what the window held for the one before it goes. */
  onLeave: () => void;
  /** The open project's own write, which also closes an archived thread's tab. */
  updateSessionUI: (sessionId: string, patch: SessionUIPatch) => Promise<void>;
  setError: Dispatch<SetStateAction<string>>;
};

/** null until Desktop has identified the separate conversation folder; empty if it is unavailable. */
export function useNoProjectDirectory(setError: Input["setError"]) {
  const [directory, setDirectory] = useState<string | null>(null);
  useEffect(() => {
    let current = true;
    void (async () => bridge.noProjectDir())().then((path) => { if (current) setDirectory(path); }, (error) => {
      if (!current) return;
      setDirectory("");
      setError(String(error));
    });
    return () => { current = false; };
  }, [setError]);
  return directory;
}

export function useProjects(input: Input) {
  const { state, activeRunIds, recent, missing, front, directory, switching } = input;
  const { workspace } = state;
  const latest = useRef(input);
  latest.current = input;
  const loosePath = directory ?? "";
  const [kept, setKept] = useState(savedOrder);
  const order = useMemo(() => settleOrder(kept, recent.filter((path) => path !== loosePath)), [kept, recent, loosePath]);
  const setOrder = useCallback((next: string[]) => {
    localStorage.setItem(ORDER_KEY, JSON.stringify(next));
    setKept(next);
  }, []);
  // A project keeps the place it got when it was new, also after a restart.
  useEffect(() => {
    if (loosePath && order.join("\0") !== kept.join("\0")) setOrder(order);
  }, [loosePath, order, kept, setOrder]);

  const [states, setStates] = useState<Record<string, ProjectState>>({});
  useEffect(() => onProjectState((next) => {
    setStates((all) => ({ ...all, [next.path]: next }));
    // The project reader also sees runs that ended while another thread was watched.
    // Its snapshot is a wake-up signal, never a replacement for the window's projection.
    const current = latest.current;
    if (next.error || current.switching || !next.state.workspace || next.state.workspace !== current.state.workspace ||
        next.state.activeRunsTruncated || current.state.activeRunsTruncated) return;
    const runs = next.state.activeRuns;
    const changed = runs.length !== current.activeRunIds.size || runs.some(run => !current.activeRunIds.has(run.sessionId));
    // Session rows and active runs are separate reads. The run can disappear in between.
    const stale = current.state.sessions.some(row => row.status === "running" &&
      next.state.sessions.some(other => other.id === row.id && other.status !== "running"));
    if (!changed && !stale) return;
    let stopped: string[] = [];
    void readWorkspace(current.setWorkspaceState, fresh => {
      stopped = current.state.sessions.filter(row => (row.status === "running" || current.activeRunIds.has(row.id)) &&
        !fresh.activeRuns.some(run => run.sessionId === row.id) &&
        fresh.sessions.some(other => other.id === row.id && other.status !== "running")).map(row => row.id);
      return fresh;
    }).then(accepted => { if (accepted) stopped.forEach(invalidateSession); }).catch(() => undefined);
  }), []);

  // Read again when a run of the open project starts or ends, so its step and its result show at once.
  const read = useMemo(() => [...order.filter((path) => !missing.includes(path)), ...(recent.includes(loosePath) ? [loosePath] : [])], [order, missing, recent, loosePath]);
  const readKey = read.join("\0");
  const runsKey = useMemo(() => [...activeRunIds].sort().join(), [activeRunIds]);
  const reload = useCallback(() => {
    void (async () => bridge.listProjects(readKey ? readKey.split("\0") : []))().catch(() => undefined);
  }, [readKey]);
  useEffect(() => {
    if (directory !== null) reload();
  }, [directory, reload, runsKey]);

  useShownThread(front);

  const positions = useRef<ReadonlyMap<string, Position>>(new Map());
  const [projects, loose] = useMemo(() => {
    const names = projectNames(order);
    const nodes = [...order, loosePath].filter(Boolean).map((path): ListedProject => {
      const known = states[path];
      const open = path === workspace;
      const { sessions, activeRuns } = open ? state : known?.state ?? { sessions: [], activeRuns: [] };
      const threads = listThreads(path, {
        sessions, doing: known?.doing, unseen: known?.unseen,
        activeRunIds: open ? activeRunIds : new Set(activeRuns.map((run) => run.sessionId)),
      });
      return {
        path, name: names.get(path)?.name ?? "", within: names.get(path)?.within, loose: path === loosePath, open,
        missing: missing.includes(path), loaded: open || known !== undefined, error: open ? "" : known?.error ?? "",
        threads: threads.filter((thread) => !thread.pinned), pinned: threads.filter((thread) => thread.pinned),
      };
    });
    const settled = settlePositions(positions.current, nodes.flatMap((node) => [...node.threads, ...node.pinned]));
    positions.current = settled;
    const compare = byPosition(settled);
    for (const node of nodes) {
      node.threads.sort(compare);
      node.pinned.sort(compare);
    }
    return [nodes.filter((node) => !node.loose), nodes.find((node) => node.loose)] as const;
  }, [order, loosePath, states, workspace, state, activeRunIds, missing]);

  // The runs of the project that is left go on in the daemon, and the sidebar keeps showing them, so
  // nothing is asked (DT-08 LIFE-01). The open project under another spelling is not a change (HB-D01).
  const change = useCallback(async (open: () => Promise<string | null>) => {
    const before = latest.current.state.workspace;
    const opened = await open();
    if (opened !== null && opened !== before) latest.current.onLeave();
    return opened;
  }, []);
  const open = useCallback((path: string) => change(() => latest.current.openWorkspace(path)), [change]);
  const pick = useCallback((route?: WorkspaceRoute) => change(() => latest.current.pickWorkspace((path) => {
    latest.current.arrival.current = route ? { path, route } : null;
  })), [change]);

  // An OpenWorkspace already sent to Desktop cannot be cancelled. Keep only the newest destination,
  // and compare it to the installed workspace after the pending switch (or file dialog) has settled.
  const [opening, setOpening] = useState<Arrival | null>(null);
  const pending = useRef<{ target: Arrival; resolve: (ok: boolean) => void }>();
  const go = useCallback((path: string, route: WorkspaceRoute) => {
    pending.current?.resolve(false);
    const { promise, resolve } = Promise.withResolvers<boolean>();
    const target = { path, route };
    pending.current = { target, resolve };
    setOpening(target);
    return promise;
  }, []);
  useEffect(() => {
    const choice = pending.current;
    if (switching || !choice || choice.target !== opening) return;
    const { arrival, setRoute } = latest.current;
    const { target, resolve } = choice;
    const finish = (ok: boolean) => {
      if (pending.current !== choice) return;
      pending.current = undefined;
      setOpening(null);
      resolve(ok);
    };
    if (target.path === workspace) {
      arrival.current = null;
      workbench.dispatch({ type: "setMode", mode: "agents" });
      setRoute(target.route);
      finish(true);
    } else {
      arrival.current = target;
      void open(target.path).then((opened) => {
        if (opened === null && arrival.current === target) arrival.current = null;
        finish(opened !== null);
      });
    }
  }, [opening, switching, workspace, open]);

  /** Runs a write on a listed project; what it changed arrives with the project's next state. */
  const write = useCallback(async (run: () => Promise<unknown>) => {
    const { setError } = latest.current;
    setError("");
    try {
      await run();
    } catch (error) {
      setError(String(error));
    }
  }, []);
  const patch = useCallback((thread: ListedThread, change: SessionUIPatch) => {
    if (thread.path === latest.current.state.workspace) void latest.current.updateSessionUI(thread.session.id, change);
    else void write(() => bridge.updateListedSession(thread.path, thread.session.id, change));
  }, [write]);
  const stop = useCallback((thread: ListedThread) => void write(() => bridge.stopListedSession(thread.path, thread.session.id)), [write]);

  return { projects, loose, loosePath, order, setOrder, opening, open, pick, go, patch, stop, reload };
}

export type Projects = ReturnType<typeof useProjects>;

/** Tells Desktop which thread the user looks at: a run that ends anywhere else leaves a new result behind. */
function useShownThread(front: string) {
  const [active, setActive] = useState(() => document.hasFocus());
  useEffect(() => {
    const update = () => setActive(document.hasFocus() && document.visibilityState !== "hidden");
    window.addEventListener("focus", update);
    window.addEventListener("blur", update);
    document.addEventListener("visibilitychange", update);
    return () => {
      window.removeEventListener("focus", update);
      window.removeEventListener("blur", update);
      document.removeEventListener("visibilitychange", update);
    };
  }, []);
  const shown = active ? front : "";
  useEffect(() => {
    void (async () => bridge.showThread(shown))().catch(() => undefined);
  }, [shown]);
}
