import { useState } from "react";
import { flushSync } from "react-dom";
import { act, render, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { Session } from "../../types";
import { activeTab, initialState, reduce } from "../../workbench/store/reducer";
import { serialize, storageKey } from "../../workbench/store/persistence";
import { workbench } from "../../workbench/store/store";
import type { WorkspaceRoute } from "../workspace-route";
import { closeSessionTabs, useWorkbenchRoute } from "./useWorkbenchRoute";

function session(id: string): Session {
  return { id, createdAt: "2026-09-22T03:00:00Z", updatedAt: "2026-09-22T03:00:00Z", status: "completed", goal: id } as Session;
}

type Props = { workspace: string; sessions: Session[] };

function setup(initial: Props) {
  return renderHook(({ workspace, sessions }: Props) => useWorkbenchRoute({ workspace, sessions }), { initialProps: initial });
}

beforeEach(() => {
  workbench.load("");
  localStorage.clear();
});

afterEach(() => {
  workbench.load("");
  localStorage.clear();
});

describe("useWorkbenchRoute", () => {
  it("opens a thread in a tab and the route follows the active tab", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1")] });
    expect(result.current.route).toEqual({ kind: "new-task" });

    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));

    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1" });
    expect(result.current.workbenchState.agents.tabs).toHaveLength(2);
  });

  it("keeps the Muse objective for one visit only, never in the workbench or a restored tab", () => {
    const { result, rerender } = setup({ workspace: "/a", sessions: [session("s1")] });
    const handoff = { kind: "muse", initialObjective: "private draft" } as const;
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));
    const thread = result.current.workbenchState.agents.activeTabId;
    act(() => result.current.setRoute(handoff));
    expect(result.current.route).toEqual({ ...handoff, onObjectiveConsumed: expect.any(Function) });
    const muse = result.current.workbenchState.agents.activeTabId;
    workbench.flush();
    expect(JSON.stringify(result.current.workbenchState)).not.toContain(handoff.initialObjective);
    expect(localStorage.getItem(storageKey("/a"))).not.toContain(handoff.initialObjective);
    act(() => workbench.dispatch({ type: "activate", tabId: thread }));
    act(() => workbench.dispatch({ type: "activate", tabId: muse }));
    expect(result.current.route).toEqual({ kind: "muse" });
    act(() => result.current.setRoute(handoff));
    rerender({ workspace: "/b", sessions: [] });
    rerender({ workspace: "/a", sessions: [session("s1")] });
    expect(result.current.route).toEqual({ kind: "muse" });
  });

  it("erases the consumed Muse handoff without leaving its tab or clearing a newer handoff", () => {
    const { result } = setup({ workspace: "/a", sessions: [] });
    const handoff = { kind: "muse", initialObjective: "private draft" } as const;
    act(() => result.current.setRoute(handoff));
    const tab = result.current.workbenchState.agents.activeTabId;
    const route = result.current.route;
    if (route.kind !== "muse" || !route.onObjectiveConsumed) throw new Error("expected a Muse handoff");
    act(route.onObjectiveConsumed);
    expect(result.current.route).toEqual({ kind: "muse" });
    expect(result.current.workbenchState.agents.activeTabId).toBe(tab);
    act(() => result.current.setRoute(handoff));
    act(route.onObjectiveConsumed);
    expect(result.current.route).toMatchObject(handoff);
  });

  it("pushes history when the active thread switches between its views", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "changes" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "timeline" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "conversation" }));
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1" });

    act(() => workbench.dispatch({ type: "back" }));
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1", view: "timeline" });
    act(() => workbench.dispatch({ type: "back" }));
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1", view: "changes" });
  });

  it("focuses a thread that is not active as it was left, still on Changes", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1"), session("s2")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "changes" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s2" }));
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s2" });

    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));

    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1", view: "changes" });
    expect(result.current.workbenchState.agents.tabs.filter((tab) => tab.ref.key === "s1")).toHaveLength(1);
  });

  it("shows the view a route names on a thread that is not active", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1"), session("s2")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "changes" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s2" }));

    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1", view: "timeline" }));

    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1", view: "timeline" });
    expect(result.current.workbenchState.agents.tabs.filter((tab) => tab.ref.key === "s1")).toHaveLength(1);
  });

  it("resolves a state updater against the current route", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));
    act(() => result.current.setRoute((current: WorkspaceRoute) =>
      current.kind === "thread" ? { kind: "thread", sessionId: current.sessionId, view: "changes" } : current,
    ));
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1", view: "changes" });
  });

  it("saves each project's tabs and restores them when the project comes back", () => {
    const { result, rerender } = setup({ workspace: "/a", sessions: [session("s1")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));

    rerender({ workspace: "/b", sessions: [] });
    expect(result.current.route).toEqual({ kind: "new-task" });

    rerender({ workspace: "/a", sessions: [session("s1")] });
    expect(result.current.route).toEqual({ kind: "thread", sessionId: "s1" });
  });

  it("drops a restored tab whose session is not in the session list, in the Agents tabs and in the Agent panel", () => {
    const { result, rerender } = setup({ workspace: "/a", sessions: [session("s1"), session("s2")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s2" }));
    act(() => workbench.dispatch({ type: "chatOpen", sessionId: "s1" }));
    act(() => workbench.dispatch({ type: "chatOpen", sessionId: "s2" }));
    rerender({ workspace: "/b", sessions: [] });

    rerender({ workspace: "/a", sessions: [session("s1")] });

    expect(result.current.workbenchState.agents.tabs.map((tab) => tab.ref.key)).toEqual(["", "s1"]);
    expect(result.current.workbenchState.ide.chat.sessions).toEqual(["s1"]);
  });

  // resources.ts knownIdeRef: a saved editor of a kind the IDE cannot show is dropped on load, as an
  // unknown saved tab is (it would otherwise open as a file editor named after its key).
  it("drops a restored IDE editor of a kind the IDE cannot show and keeps the others", () => {
    let saved = reduce(initialState(), { type: "ideOpen", ref: { kind: "file", key: "src/a.ts" } });
    saved = reduce(saved, { type: "ideOpen", ref: { kind: "session", key: "s1" } });
    localStorage.setItem(storageKey("/a"), serialize(saved));

    const { result } = setup({ workspace: "/a", sessions: [session("s1")] });

    const editors = result.current.workbenchState.ide.groups.flatMap((group) => group.editors);
    expect(editors.map((editor) => `${editor.ref.kind}:${editor.ref.key}`)).toEqual(["file:src/a.ts"]);
  });

  it("keeps the tab of a session created after the project loaded", () => {
    const { result, rerender } = setup({ workspace: "/a", sessions: [session("s1")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "created-now" }));

    rerender({ workspace: "/a", sessions: [session("s1")] });

    expect(result.current.route).toEqual({ kind: "thread", sessionId: "created-now" });
  });

  it("closes an archived thread's tab and drops a deleted thread's tab without recording it; the Agent panel lets both go", () => {
    const { result } = setup({ workspace: "/a", sessions: [session("s1"), session("s2")] });
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s1" }));
    act(() => result.current.setRoute({ kind: "thread", sessionId: "s2" }));
    act(() => workbench.dispatch({ type: "chatOpen", sessionId: "s1" }));
    act(() => workbench.dispatch({ type: "chatOpen", sessionId: "s2" }));

    act(() => closeSessionTabs(["s1"], "archived"));
    expect(workbench.getState().agents.closed.map((entry) => entry.tab.ref.key)).toEqual(["s1"]);
    expect(workbench.getState().ide.chat.sessions).toEqual(["s2"]);

    act(() => closeSessionTabs(["s2"], "deleted"));
    expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual([""]);
    expect(workbench.getState().agents.closed.map((entry) => entry.tab.ref.key)).toEqual(["s1"]);
    expect(workbench.getState().ide.chat.sessions).toEqual([]);
  });
});

describe("a new thread's tab opens only once the session list contains it", () => {
  it("never renders an active session tab whose session is absent from the sessions passed in", async () => {
    const seen: { active: string; kind: string; sessionIds: string[] }[] = [];
    const api: { setSessions?: (next: Session[]) => void; setRoute?: (route: WorkspaceRoute) => void } = {};

    function Harness() {
      const [sessions, setSessions] = useState<Session[]>([session("s1")]);
      const { workbenchState, setRoute } = useWorkbenchRoute({ workspace: "/a", sessions });
      const active = activeTab(workbenchState.agents);
      seen.push({ active: active.ref.key, kind: active.ref.kind, sessionIds: sessions.map((item) => item.id) });
      api.setSessions = setSessions;
      api.setRoute = setRoute;
      return null;
    }

    render(<Harness />);
    // The same order as the agent's new-session path: the list commits first, then the route.
    await act(async () => {
      await Promise.resolve();
      flushSync(() => api.setSessions!([session("created"), session("s1")]));
      api.setRoute!({ kind: "thread", sessionId: "created" });
    });

    const violations = seen.filter((render) => render.kind === "session" && !render.sessionIds.includes(render.active));
    expect(violations).toEqual([]);
    expect(seen.at(-1)).toMatchObject({ active: "created", kind: "session" });
  });
});
