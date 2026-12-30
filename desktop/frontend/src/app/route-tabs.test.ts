import { describe, expect, it } from "vitest";
import { initialState, reduce } from "../workbench/store/reducer";
import { HOME_REF, type Tab } from "../workbench/store/types";
import { knownRef, retiredPageTarget, routeTarget, tabRoute } from "./route-tabs";
import { shownThreadView, type WorkspaceRoute } from "./workspace-route";

const routes: WorkspaceRoute[] = [
  { kind: "new-task" },
  { kind: "thread", sessionId: "s1" },
  { kind: "thread", sessionId: "s1", view: "changes" },
  { kind: "thread", sessionId: "s1", view: "timeline" },
  { kind: "scm", checkout: "main" },
  { kind: "scm", checkout: "s2" },
  { kind: "context" },
  { kind: "muse" },
  { kind: "sessions", folder: "all", layout: "list" },
  { kind: "sessions", folder: "attention", layout: "board" },
  { kind: "sessions", folder: "all", layout: "map" },
  { kind: "sessions", folder: "archived", layout: "list" },
  { kind: "settings", pane: "general" },
  { kind: "settings", pane: "models" },
  { kind: "settings", pane: "agents" },
  { kind: "settings", pane: "plugins" },
];

function tabFor(route: WorkspaceRoute): Tab {
  const { ref, position } = routeTarget(route);
  const state = reduce(initialState(), { type: "open", ref, position });
  return state.agents.tabs.find((tab) => tab.ref.kind === ref.kind && tab.ref.key === ref.key) ?? state.agents.tabs[0];
}

describe("routeTarget and tabRoute", () => {
  it.each(routes.map((route) => [JSON.stringify(route), route] as const))("round-trips %s through a tab", (_, route) => {
    expect(tabRoute(tabFor(route))).toEqual(route);
  });

  it("maps an unknown settings pane in a tab back to the general pane", () => {
    const { ref } = routeTarget({ kind: "settings", pane: "models" });
    const opened = reduce(initialState(), { type: "open", ref, position: { view: "models" } });
    const state = reduce(opened, { type: "navigate", position: { view: "bogus" } });
    expect(tabRoute(state.agents.tabs.find((tab) => tab.ref.kind === "settings")!)).toEqual({ kind: "settings", pane: "general" });
  });

  it("accepts the settings ref only with an empty key", () => {
    expect(knownRef({ kind: "settings", key: "" })).toBe(true);
    expect(knownRef({ kind: "settings", key: "x" })).toBe(false);
  });

  it("maps the new-task route to the home ref", () => {
    expect(routeTarget({ kind: "new-task" })).toEqual({ ref: HOME_REF, position: {} });
  });

  it("keeps a session's view in the position, not the ref", () => {
    expect(routeTarget({ kind: "thread", sessionId: "s1", view: "changes" })).toEqual({
      ref: { kind: "session", key: "s1" },
      position: { view: "changes" },
    });
    expect(routeTarget({ kind: "thread", sessionId: "s1", view: "conversation" })).toEqual({
      ref: { kind: "session", key: "s1" },
      position: {},
    });
  });

  it("shows the conversation for a session view this build does not know", () => {
    const tab = tabFor({ kind: "thread", sessionId: "s1" });
    expect(tabRoute({ ...tab, history: [{ view: "whiteboard" }], cursor: 0 })).toEqual({ kind: "thread", sessionId: "s1" });
  });

  it("keeps a tab left on the Notebook on the Notebook; the page shows the conversation while execution is off", () => {
    const tab = tabFor({ kind: "thread", sessionId: "s1" });
    const route = tabRoute({ ...tab, history: [{ view: "notebook" }], cursor: 0 });
    expect(route).toEqual({ kind: "thread", sessionId: "s1", view: "notebook" });
    expect(shownThreadView(route, true)).toBe("notebook");
    expect(shownThreadView(route, false)).toBe("conversation");
  });

  it("maps an scm tab without a view to the main checkout", () => {
    const tab = tabFor({ kind: "scm", checkout: "main" });
    expect(tabRoute({ ...tab, history: [{}], cursor: 0 })).toEqual({ kind: "scm", checkout: "main" });
  });

  it("maps a sessions tab with an unknown folder or layout to All as a list", () => {
    const tab = tabFor({ kind: "sessions", folder: "running", layout: "board" });
    expect(tabRoute({ ...tab, history: [{ view: "grid", anchor: "bogus" }], cursor: 0 })).toEqual({ kind: "sessions", folder: "all", layout: "list" });
  });

  it("makes a new folder or layout on All Sessions a step back can undo", () => {
    const list = routeTarget({ kind: "sessions", folder: "all", layout: "list" });
    let state = reduce(initialState(), { type: "open", ...list });
    // setRoute opens the route's target; on the existing tab that is a navigation.
    state = reduce(state, { type: "open", ...routeTarget({ kind: "sessions", folder: "attention", layout: "list" }) });
    state = reduce(state, { type: "open", ...routeTarget({ kind: "sessions", folder: "attention", layout: "board" }) });
    const tab = () => state.agents.tabs.find((item) => item.ref.key === "sessions")!;
    expect(tabRoute(tab())).toEqual({ kind: "sessions", folder: "attention", layout: "board" });
    state = reduce(state, { type: "back" });
    expect(tabRoute(tab())).toEqual({ kind: "sessions", folder: "attention", layout: "list" });
    state = reduce(state, { type: "back" });
    expect(tabRoute(tab())).toEqual({ kind: "sessions", folder: "all", layout: "list" });
  });

  it("maps an unknown ref to the new-task route", () => {
    const tab: Tab = { id: "t9", ref: { kind: "panel", key: "x" }, pinned: false, history: [{}], cursor: 0 };
    expect(tabRoute(tab)).toEqual({ kind: "new-task" });
  });

  it("maps a page key this version does not know to the new-task route", () => {
    const tab: Tab = { id: "t9", ref: { kind: "page", key: "settings" }, pinned: false, history: [{}], cursor: 0 };
    expect(tabRoute(tab)).toEqual({ kind: "new-task" });
  });

  it("maps a saved Agents or Plugins page tab to the Settings tab on that pane, and nothing else", () => {
    expect(retiredPageTarget({ kind: "page", key: "agents" })).toEqual({ ref: { kind: "settings", key: "" }, position: { view: "agents" } });
    expect(retiredPageTarget({ kind: "page", key: "plugins" })).toEqual({ ref: { kind: "settings", key: "" }, position: { view: "plugins" } });
    for (const ref of [{ kind: "page", key: "scm" }, { kind: "page", key: "constructor" }, { kind: "session", key: "agents" }]) {
      expect(retiredPageTarget(ref)).toBeNull();
    }
  });
});

describe("knownRef", () => {
  it("accepts home with an empty key, sessions with a key and the two pages", () => {
    expect(knownRef({ kind: "home", key: "" })).toBe(true);
    expect(knownRef({ kind: "session", key: "s1" })).toBe(true);
    for (const key of ["sessions", "scm", "context"]) {
      expect(knownRef({ kind: "page", key })).toBe(true);
    }
  });

  it("rejects everything else", () => {
    expect(knownRef({ kind: "home", key: "x" })).toBe(false);
    expect(knownRef({ kind: "session", key: "" })).toBe(false);
    expect(knownRef({ kind: "page", key: "settings" })).toBe(false);
    expect(knownRef({ kind: "page", key: "agents" })).toBe(false);
    expect(knownRef({ kind: "file", key: "a.ts" })).toBe(false);
  });
});
