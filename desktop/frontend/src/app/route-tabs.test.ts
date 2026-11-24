import { describe, expect, it } from "vitest";
import { initialState, reduce } from "../workbench/store/reducer";
import { HOME_REF, type Tab } from "../workbench/store/types";
import { knownRef, routeTarget, tabRoute } from "./route-tabs";
import type { WorkspaceRoute } from "./workspace-route";

const routes: WorkspaceRoute[] = [
  { kind: "new-task" },
  { kind: "thread", sessionId: "s1" },
  { kind: "review", sessionId: "s1" },
  { kind: "scm", checkout: "main" },
  { kind: "scm", checkout: "s2" },
  { kind: "context" },
  { kind: "agents" },
  { kind: "plugins" },
];

function tabFor(route: WorkspaceRoute): Tab {
  const { ref, position } = routeTarget(route);
  const state = reduce(initialState(), { type: "open", ref, position });
  return state.tabs.find((tab) => tab.ref.kind === ref.kind && tab.ref.key === ref.key) ?? state.tabs[0];
}

describe("routeTarget and tabRoute", () => {
  it.each(routes.map((route) => [JSON.stringify(route), route] as const))("round-trips %s through a tab", (_, route) => {
    expect(tabRoute(tabFor(route))).toEqual(route);
  });

  it("maps the new-task route to the home ref", () => {
    expect(routeTarget({ kind: "new-task" })).toEqual({ ref: HOME_REF, position: {} });
  });

  it("keeps the Changes view in the position, not the ref", () => {
    expect(routeTarget({ kind: "review", sessionId: "s1" })).toEqual({
      ref: { kind: "session", key: "s1" },
      position: { view: "changes" },
    });
  });

  it("maps an scm tab without a view to the main checkout", () => {
    const tab = tabFor({ kind: "scm", checkout: "main" });
    expect(tabRoute({ ...tab, history: [{}], cursor: 0 })).toEqual({ kind: "scm", checkout: "main" });
  });

  it("maps an unknown ref to the new-task route", () => {
    const tab: Tab = { id: "t9", ref: { kind: "panel", key: "x" }, pinned: false, history: [{}], cursor: 0 };
    expect(tabRoute(tab)).toEqual({ kind: "new-task" });
  });

  it("maps a page key this version does not know to the new-task route", () => {
    const tab: Tab = { id: "t9", ref: { kind: "page", key: "settings" }, pinned: false, history: [{}], cursor: 0 };
    expect(tabRoute(tab)).toEqual({ kind: "new-task" });
  });
});

describe("knownRef", () => {
  it("accepts home with an empty key, sessions with a key and the four pages", () => {
    expect(knownRef({ kind: "home", key: "" })).toBe(true);
    expect(knownRef({ kind: "session", key: "s1" })).toBe(true);
    for (const key of ["scm", "context", "agents", "plugins"]) {
      expect(knownRef({ kind: "page", key })).toBe(true);
    }
  });

  it("rejects everything else", () => {
    expect(knownRef({ kind: "home", key: "x" })).toBe(false);
    expect(knownRef({ kind: "session", key: "" })).toBe(false);
    expect(knownRef({ kind: "page", key: "settings" })).toBe(false);
    expect(knownRef({ kind: "file", key: "a.ts" })).toBe(false);
  });
});
