import { describe, expect, it } from "vitest";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import { copy } from "../lib/i18n/app-copy";
import type { Session } from "../types";
import { initialState, reduce } from "../workbench/store/reducer";
import type { Tab } from "../workbench/store/types";
import { tabViews } from "./tab-views";

const labels = copy.en;

function session(id: string, goal = `goal ${id}`, metadata?: Record<string, unknown>): Session {
  return { id, createdAt: "2026-09-22T03:00:00Z", updatedAt: "2026-09-22T03:00:00Z", status: "completed", goal, metadata } as Session;
}

function tab(id: string, kind: string, key: string, pinned = false): Tab {
  return { id, ref: { kind, key }, pinned, history: [{}], cursor: 0 };
}

const entry = (s: Session, extra: Partial<SidebarGroup["sessions"][number]> = {}) => ({
  session: s,
  runtime: { kind: "local" as const, path: "/repo" },
  title: `title ${s.id}`,
  active: false,
  pinned: false,
  archived: false,
  statusLabel: "Completed",
  ...extra,
});

describe("tabViews", () => {
  it("makes the home tab the permanent new-thread tab", () => {
    const [view] = tabViews({ tabs: [tab("t1", "home", "")], groups: [], sessions: [], selectedSessionId: "", running: false, workspace: "/repo", labels });
    expect(view).toMatchObject({ id: "t1", title: labels.newTask, icon: "newThread", closable: false });
  });

  it("takes title, state and status for a thread from the sidebar groups", () => {
    const s = session("s1");
    const groups: SidebarGroup[] = [{
      key: "running",
      label: "Running",
      sessions: [entry(s, { active: true, attentionTone: "warning", statusLabel: "Running" })],
    }];
    const [view] = tabViews({ tabs: [tab("t2", "session", "s1")], groups, sessions: [s], selectedSessionId: "s1", running: true, workspace: "/repo", labels });
    expect(view).toMatchObject({ title: "title s1", icon: "discussion", closable: true, running: true, attention: "warning", status: "Running" });
  });

  it("uses the worktree icon for a worktree thread", () => {
    const s = session("s1");
    const groups: SidebarGroup[] = [{ key: "recent", label: "Recent", sessions: [entry(s, { runtime: { kind: "worktree", path: "/wt" } })] }];
    const [view] = tabViews({ tabs: [tab("t2", "session", "s1")], groups, sessions: [s], selectedSessionId: "", running: false, workspace: "/repo", labels });
    expect(view.icon).toBe("worktree");
  });

  it("falls back to the session list for a subagent thread, running only when it is the selected one", () => {
    const child = session("c1", "child goal", { ui: { title: "Child run" } });
    const views = tabViews({
      tabs: [tab("t2", "session", "c1"), tab("t3", "session", "c1x")],
      groups: [],
      sessions: [child],
      selectedSessionId: "c1",
      running: true,
      workspace: "/repo",
      labels,
    });
    expect(views[0]).toMatchObject({ title: "Child run", running: true, closable: true });
    expect(views[1]).toMatchObject({ title: labels.tabUnavailable, closable: true });
  });

  it("does not mark a fallback thread running when another thread is the selected one", () => {
    const child = session("c1");
    const [view] = tabViews({ tabs: [tab("t2", "session", "c1")], groups: [], sessions: [child], selectedSessionId: "other", running: true, workspace: "/repo", labels });
    expect(view.running).toBe(false);
  });

  it("names the page tabs and gives each its icon", () => {
    const views = tabViews({
      tabs: [tab("t2", "page", "scm"), tab("t3", "page", "context"), tab("t4", "page", "agents"), tab("t5", "page", "plugins", true)],
      groups: [],
      sessions: [],
      selectedSessionId: "",
      running: false,
      workspace: "/repo",
      labels,
    });
    expect(views.map((view) => [view.title, view.icon])).toEqual([
      [labels.sourceControl, "worktree"],
      [labels.contextPage, "context"],
      [labels.agentsPage, "agents"],
      [labels.pluginsPage, "plugin"],
    ]);
    expect(views[3].pinned).toBe(true);
  });
});

describe("the settings tab", () => {
  it("is titled Settings with the settings icon, closable and pinnable", () => {
    const state = reduce(initialState(), { type: "open", ref: { kind: "settings", key: "" }, position: { view: "models" } });
    const [, view] = tabViews({ tabs: state.agents.tabs, groups: [], sessions: [], selectedSessionId: "", running: false, workspace: "", labels: copy.en });
    expect(view).toMatchObject({ title: copy.en.settings, icon: "settings", closable: true, pinned: false });
    expect(view.unsaved).toBeUndefined();
  });

  it("is marked, and says so after its title, while Settings holds an unsaved edit", () => {
    const state = reduce(initialState(), { type: "open", ref: { kind: "settings", key: "" }, position: { view: "general" } });
    const views = tabViews({ tabs: state.agents.tabs, groups: [], sessions: [], selectedSessionId: "", running: false, workspace: "/repo", settingsUnsaved: true, labels: copy.en });
    expect(views[1]).toMatchObject({ unsaved: true, status: copy.en.draftUnsaved });
    // Only the Settings tab: the permanent new-thread tab is never marked.
    expect(views[0].unsaved).toBeUndefined();
  });
});
