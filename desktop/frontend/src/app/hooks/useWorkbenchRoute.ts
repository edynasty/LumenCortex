import { useCallback, useLayoutEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { activeTab, currentPosition, findTab } from "../../workbench/store/reducer";
import { useWorkbenchState, workbench } from "../../workbench/store/store";
import type { ResourceRef, WorkbenchState } from "../../workbench/store/types";
import type { Session } from "../../types";
import { knownRef, retiredPageTarget, routeTarget, tabRoute } from "../route-tabs";
import { knownIdeRef } from "../../workbench/ide/resources";
import { routeSessionId, type WorkspaceRoute } from "../workspace-route";
import type { Arrival } from "./useProjects";

type Input = {
  workspace: string;
  sessions: Session[];
  /** Where the user asked to go in a project that was not open yet; taken once the project's tabs are there. */
  arrival?: { current: Arrival | null };
};

/**
 * The main pane's route, derived from the active tab of the workbench. Setting a route opens or
 * focuses the tab that shows it; the tabs of each project are saved and restored with it.
 */
export function useWorkbenchRoute({ workspace, sessions, arrival }: Input): {
  route: WorkspaceRoute;
  setRoute: Dispatch<SetStateAction<WorkspaceRoute>>;
  selectedSessionId: string;
  workbenchState: WorkbenchState;
} {
  const workbenchState = useWorkbenchState();
  const active = activeTab(workbenchState.agents);
  const { kind, key } = active.ref;
  const { view, anchor } = currentPosition(active);
  // Only the Muse page goes into history. Drop the handoff on consumption or any earlier
  // departure, including keyboard tab switches that don't call setRoute.
  const [handoff, setHandoff] = useState<{ workspace: string; objective: string }>();
  const route = useMemo(() => {
    const page = tabRoute(active);
    if (page.kind !== "muse" || handoff?.workspace !== workspace) return page;
    return { ...page, initialObjective: handoff.objective,
      onObjectiveConsumed: () => setHandoff(current => current === handoff ? undefined : current) };
  }, [kind, key, view, anchor, handoff, workspace]);
  useLayoutEffect(() => {
    if (handoff && (route.kind !== "muse" || handoff.workspace !== workspace)) setHandoff(undefined);
  }, [handoff, route.kind, workspace]);

  const setRoute = useCallback<Dispatch<SetStateAction<WorkspaceRoute>>>((next) => {
    const state = workbench.getState().agents;
    const resolved = typeof next === "function" ? next(tabRoute(activeTab(state))) : next;
    const { ref, position } = routeTarget(resolved);
    setHandoff(resolved.kind === "muse" && resolved.initialObjective !== undefined
      ? { workspace: workbench.project(), objective: resolved.initialObjective } : undefined);
    // A thread that already has a tab is focused as it was left (Changes stays Changes), unless the
    // route names the view to show.
    const existing = findTab(state, ref);
    if (resolved.kind === "thread" && !resolved.view && existing && existing.id !== state.activeTabId) {
      workbench.dispatch({ type: "activate", tabId: existing.id });
    } else {
      workbench.dispatch({ type: "open", ref, position });
    }
  }, []);

  // A restored tab whose thread is not in the session list is dropped, in the Agents tabs and in the
  // IDE's Agent panel. The list is Core's most recent page, so a thread older than it is dropped too (a
  // known limit). The drop runs once per project load, never on later session-list changes: a session
  // created just now is routed to before the list contains it.
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  useLayoutEffect(() => {
    workbench.load(workspace);
    // A saved tab of a page that moved into Settings comes back as the Settings tab on its pane.
    workbench.dispatch({ type: "retarget", map: retiredPageTarget });
    const sessionIds = new Set(sessionsRef.current.map((session) => session.id));
    workbench.dispatch({
      type: "drop",
      match: (ref) => !knownRef(ref) || (ref.kind === "session" && !sessionIds.has(ref.key)),
    });
    workbench.dispatch({ type: "chatDrop", match: (sessionId) => !sessionIds.has(sessionId) });
    // The IDE's editors by the same rule: a saved editor the IDE cannot show is dropped.
    workbench.dispatch({ type: "ideDrop", match: (ref) => !knownIdeRef(ref) });
    if (arrival?.current?.path === workspace) {
      const { route: asked } = arrival.current;
      arrival.current = null;
      workbench.dispatch({ type: "setMode", mode: "agents" });
      setRoute(asked);
    }
  }, [workspace]);

  return { route, setRoute, selectedSessionId: routeSessionId(route), workbenchState };
}

/**
 * Which closed tabs may come back: a thread deleted since it was closed does not. The tab strip and the
 * reopen shortcut both use this rule.
 */
export function reopenValid(sessionIds: ReadonlySet<string>): (ref: ResourceRef) => boolean {
  return (ref) => ref.kind !== "session" || sessionIds.has(ref.key);
}

/**
 * Removed threads: a deleted thread leaves no tab behind; an archived one is closed, so it can be reopened.
 * The Agent panel keeps no closed conversations, so both leave it.
 */
export function closeSessionTabs(sessionIds: string[], mode: "deleted" | "archived") {
  workbench.dispatch({ type: "chatDrop", match: (sessionId) => sessionIds.includes(sessionId) });
  if (mode === "deleted") {
    workbench.dispatch({ type: "drop", match: (ref) => ref.kind === "session" && sessionIds.includes(ref.key) });
    return;
  }
  for (const sessionId of sessionIds) {
    const tab = findTab(workbench.getState().agents, { kind: "session", key: sessionId });
    if (tab) workbench.dispatch({ type: "close", tabId: tab.id });
  }
}
