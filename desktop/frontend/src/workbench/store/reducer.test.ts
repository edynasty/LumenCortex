import { describe, expect, it } from "vitest";
import { initialIde } from "./ide-reducer";
import {
  activeTab,
  canGoBack,
  canGoForward,
  checkAgentsInvariants,
  checkInvariants,
  currentPosition,
  findTab,
  initialAgents,
  initialState,
  isHome,
  reduce,
  reduceAgents,
} from "./reducer";
import { CLOSED_MAX, HISTORY_MAX, HOME_REF, type AgentsAction, type AgentsState, type ResourceRef, type WorkbenchAction, type WorkbenchMode } from "./types";

const A: ResourceRef = { kind: "thread", key: "a" };
const B: ResourceRef = { kind: "thread", key: "b" };
const C: ResourceRef = { kind: "thread", key: "c" };
const X: ResourceRef = { kind: "file", key: "x" };

function apply(state: AgentsState, ...actions: AgentsAction[]): AgentsState {
  let next = state;
  for (const action of actions) {
    next = reduceAgents(next, action);
    expect(checkAgentsInvariants(next)).toEqual([]);
  }
  return next;
}

function run(...actions: AgentsAction[]): AgentsState {
  return apply(initialAgents(), ...actions);
}

const keys = (state: AgentsState) => state.tabs.map((tab) => tab.ref.key);
const idOf = (state: AgentsState, ref: ResourceRef) => findTab(state, ref)?.id ?? "";

describe("initial state", () => {
  it("starts in the Agents workspace with only the home tab, beside an empty IDE", () => {
    const state = initialState();
    expect(state).toEqual({ version: 2, mode: "agents", agents: initialAgents(), ide: initialIde() });
    expect(checkInvariants(state)).toEqual([]);
  });

  it("has only the home tab, active and most recently used", () => {
    const state = initialAgents();
    expect(state).toEqual({
      tabs: [{ id: "t1", ref: HOME_REF, pinned: false, history: [{}], cursor: 0 }],
      activeTabId: "t1",
      mru: ["t1"],
      closed: [],
      nextId: 2,
      inspectorPin: "",
    });
    expect(checkAgentsInvariants(state)).toEqual([]);
  });
});

describe("open", () => {
  it("focuses an existing tab instead of duplicating it", () => {
    const opened = run({ type: "open", ref: A });
    const again = apply(opened, { type: "open", ref: B }, { type: "open", ref: A });
    expect(keys(again)).toEqual(["", "a", "b"]);
    expect(again.activeTabId).toBe(idOf(again, A));
  });

  it("background open leaves the active tab unchanged and puts the new tab second in mru", () => {
    const state = run({ type: "open", ref: A }, { type: "open", ref: B, background: true });
    expect(activeTab(state).ref).toEqual(A);
    expect(state.mru[1]).toBe(idOf(state, B));
  });

  it("returns the same state when reopening the active tab without a position", () => {
    const state = run({ type: "open", ref: A });
    expect(reduceAgents(state, { type: "open", ref: A })).toBe(state);
  });

  it("navigates an existing tab when a different position is given", () => {
    const state = run({ type: "open", ref: A }, { type: "open", ref: A, position: { view: "changes" } });
    expect(findTab(state, A)?.history.map((p) => p.view)).toEqual([undefined, "changes"]);
  });

  it("opening home activates it", () => {
    const state = run({ type: "open", ref: A }, { type: "open", ref: HOME_REF });
    expect(activeTab(state).ref).toEqual(HOME_REF);
  });
});

describe("navigate, back and forward", () => {
  it("returns the same state for navigating to the current position", () => {
    const state = run({ type: "open", ref: A, position: { view: "x" } });
    expect(reduceAgents(state, { type: "navigate", position: { view: "x" } })).toBe(state);
  });

  it("truncates forward history on navigate after back", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "navigate", position: { view: "x" } },
      { type: "navigate", position: { view: "y" } },
      { type: "back" },
      { type: "navigate", position: { view: "z" } },
    );
    const tab = activeTab(state);
    expect(tab.history.map((p) => p.view)).toEqual([undefined, "x", "z"]);
    expect(tab.cursor).toBe(2);
    expect(canGoForward(tab)).toBe(false);
  });

  it("caps history at HISTORY_MAX, dropping the oldest entries", () => {
    const actions: AgentsAction[] = [{ type: "open", ref: A }];
    for (let i = 0; i < HISTORY_MAX + 10; i++) actions.push({ type: "navigate", position: { view: `v${i}` } });
    const tab = activeTab(run(...actions));
    expect(tab.history).toHaveLength(HISTORY_MAX);
    expect(tab.cursor).toBe(HISTORY_MAX - 1);
    expect(currentPosition(tab).view).toBe(`v${HISTORY_MAX + 9}`);
  });

  it("moves the cursor within bounds and is a no-op at the ends", () => {
    const state = run({ type: "open", ref: A }, { type: "navigate", position: { view: "x" } });
    const back = reduceAgents(state, { type: "back" });
    expect(canGoBack(activeTab(back))).toBe(false);
    expect(reduceAgents(back, { type: "back" })).toBe(back);
    expect(reduceAgents(back, { type: "forward" })).toEqual(state);
    expect(reduceAgents(state, { type: "forward" })).toBe(state);
  });
});

describe("activate", () => {
  it("ignores unknown tabs", () => {
    const state = run();
    expect(reduceAgents(state, { type: "activate", tabId: "t99" })).toBe(state);
  });

  it("returns the same state when already active and first in mru", () => {
    const state = run({ type: "open", ref: A });
    expect(reduceAgents(state, { type: "activate", tabId: idOf(state, A) })).toBe(state);
  });

  it("with commit false changes the active tab but not mru", () => {
    const state = run({ type: "open", ref: A }, { type: "open", ref: B });
    const cycling = apply(state, { type: "activate", tabId: "t1", commit: false });
    expect(cycling.activeTabId).toBe("t1");
    expect(cycling.mru).toEqual(state.mru);
    expect(apply(cycling, { type: "activate", tabId: "t1" }).mru[0]).toBe("t1");
  });
});

describe("close", () => {
  it("refuses to close home", () => {
    const state = run();
    expect(reduceAgents(state, { type: "close", tabId: "t1" })).toBe(state);
  });

  it("activates the most recently used remaining tab, not the neighbour", () => {
    // Order: home t1, A t2, B t3, C t4. Focus runs C, B, A, then A is closed; the neighbour is B.
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "activate", tabId: "t2" },
      { type: "close", tabId: "t2" },
    );
    expect(activeTab(state).ref).toEqual(C);
  });

  it("records the tab and its index in closed, trimmed to CLOSED_MAX", () => {
    const state = run({ type: "open", ref: A }, { type: "close", tabId: "t2" });
    expect(state.closed).toEqual([{ tab: expect.objectContaining({ id: "t2", ref: A }), index: 1 }]);
  });

  it("lets a pinned tab be closed explicitly", () => {
    const state = run({ type: "open", ref: A }, { type: "pin", tabId: "t2" }, { type: "close", tabId: "t2" });
    expect(keys(state)).toEqual([""]);
  });
});

describe("closeOthers, closeToRight and closeAll", () => {
  it("closeOthers keeps home, pinned tabs and the target, and activates the target", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "pin", tabId: "t3" },
      { type: "open", ref: C },
      { type: "closeOthers", tabId: "t4" },
    );
    expect(keys(state)).toEqual(["", "b", "c"]);
    expect(activeTab(state).ref).toEqual(C);
  });

  it("closeOthers records closed tabs in display order, so the rightmost is the most recent", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "closeOthers", tabId: "t4" },
    );
    expect(state.closed.map((entry) => entry.tab.ref.key)).toEqual(["a", "b"]);
  });

  it("closeOthers returns the same state when nothing is left to close and the target is active", () => {
    const state = run({ type: "open", ref: A });
    expect(reduceAgents(state, { type: "closeOthers", tabId: "t2" })).toBe(state);
  });

  it("closeToRight closes only unpinned tabs after the target", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "pin", tabId: "t4" },
      { type: "closeToRight", tabId: "t2" },
    );
    expect(keys(state)).toEqual(["", "c", "a"]);
  });

  it("closeAll keeps home and pinned tabs and falls back to the mru survivor", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "pin", tabId: "t3" },
      { type: "closeAll" },
    );
    expect(keys(state)).toEqual(["", "b"]);
    expect(activeTab(state).ref).toEqual(B);
  });

  it("closeAll is a no-op when only home and pinned tabs are open", () => {
    const state = run();
    expect(reduceAgents(state, { type: "closeAll" })).toBe(state);
  });
});

describe("reopen", () => {
  it("restores the closed tabs in their original order with new ids", () => {
    const closed = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "close", tabId: "t2" },
      { type: "close", tabId: "t3" },
      { type: "close", tabId: "t4" },
    );
    const reopened = apply(closed, { type: "reopen" }, { type: "reopen" }, { type: "reopen" });
    expect(keys(reopened)).toEqual(["", "a", "b", "c"]);
    expect(closed.closed).toHaveLength(3);
    expect(reopened.closed).toEqual([]);
    expect(idOf(reopened, A)).not.toBe("t2");
    expect(activeTab(reopened).ref).toEqual(A);
  });

  it("discards entries whose ref is open again and returns no-op when nothing else is left", () => {
    const before = run({ type: "open", ref: A }, { type: "close", tabId: "t2" }, { type: "open", ref: A });
    const after = reduceAgents(before, { type: "reopen" });
    expect(after.closed).toEqual([]);
    expect(after.tabs).toBe(before.tabs);
    expect(reduceAgents(after, { type: "reopen" })).toBe(after);
  });

  it("discards entries that the valid predicate rejects, even when nothing is reopened", () => {
    const before = run({ type: "open", ref: A }, { type: "open", ref: B }, { type: "close", tabId: "t2" }, { type: "close", tabId: "t3" });
    const after = reduceAgents(before, { type: "reopen", valid: () => false });
    expect(checkAgentsInvariants(after)).toEqual([]);
    expect(after.closed.map((entry) => entry.tab.ref.key)).toEqual([]);
    expect(keys(after)).toEqual([""]);
    expect(reduceAgents(after, { type: "reopen", valid: () => false })).toBe(after);
  });

  it("reopens the most recent entry that the valid predicate accepts", () => {
    const before = run({ type: "open", ref: A }, { type: "open", ref: B }, { type: "close", tabId: "t2" }, { type: "close", tabId: "t3" });
    const after = apply(before, { type: "reopen", valid: (ref) => ref.key !== "b" });
    expect(keys(after)).toEqual(["", "a"]);
    expect(after.closed).toEqual([]);
  });

  it("clamps the restored position behind pinned tabs", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "close", tabId: "t2" },
      { type: "pin", tabId: "t3" },
      { type: "open", ref: C },
      { type: "reopen" },
    );
    expect(keys(state)).toEqual(["", "b", "a", "c"]);
    expect(state.tabs[1].pinned).toBe(true);
  });
});

describe("pin and unpin", () => {
  it("keeps pinned tabs in the pinned block, appended in pin order", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "pin", tabId: "t4" },
      { type: "pin", tabId: "t3" },
    );
    expect(keys(state)).toEqual(["", "c", "b", "a"]);
  });

  it("unpin moves the tab to the start of the unpinned block", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "pin", tabId: "t4" },
      { type: "pin", tabId: "t3" },
      { type: "unpin", tabId: "t4" },
    );
    expect(keys(state)).toEqual(["", "b", "c", "a"]);
  });

  it("ignores home, unknown ids and no-op changes", () => {
    const state = run({ type: "open", ref: A }, { type: "pin", tabId: "t2" });
    expect(reduceAgents(state, { type: "pin", tabId: "t1" })).toBe(state);
    expect(reduceAgents(state, { type: "pin", tabId: "t99" })).toBe(state);
    expect(reduceAgents(state, { type: "unpin", tabId: "t2" })).not.toBe(state);
    expect(reduceAgents(state, { type: "pin", tabId: "t2" })).toBe(state);
  });
});

describe("move", () => {
  it("clamps to the tab's own block and never moves home", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "open", ref: C },
      { type: "pin", tabId: "t3" },
    );
    expect(reduceAgents(state, { type: "move", tabId: "t3", toIndex: 5 })).toBe(state);
    const moved = apply(state, { type: "move", tabId: "t4", toIndex: 0 });
    expect(keys(moved)).toEqual(["", "b", "c", "a"]);
    expect(reduceAgents(moved, { type: "move", tabId: "t1", toIndex: 3 })).toBe(moved);
  });

  it("moves a pinned tab within the pinned block only", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "pin", tabId: "t2" },
      { type: "pin", tabId: "t3" },
      { type: "move", tabId: "t3", toIndex: 0 },
    );
    expect(keys(state)).toEqual(["", "b", "a"]);
  });
});

describe("drop", () => {
  it("removes matching tabs without recording them and purges closed entries", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: B },
      { type: "close", tabId: "t2" },
      { type: "drop", match: (ref) => ref.key === "a" },
    );
    expect(keys(state)).toEqual(["", "b"]);
    expect(state.closed).toEqual([]);
  });

  it("moves the active tab to the mru survivor and never removes home", () => {
    const state = run({ type: "open", ref: A }, { type: "drop", match: () => true });
    expect(keys(state)).toEqual([""]);
    expect(isHome(activeTab(state))).toBe(true);
  });

  it("returns the same state when nothing matches", () => {
    const state = run({ type: "open", ref: A });
    expect(reduceAgents(state, { type: "drop", match: (ref) => ref.key === "zzz" })).toBe(state);
  });
});

describe("inspector pin", () => {
  const P: ResourceRef = { kind: "session", key: "p" };

  it("pins the inspector to a session and unpins it, without touching the tabs", () => {
    const opened = run({ type: "open", ref: P });
    const pinned = reduceAgents(opened, { type: "inspectorPin", sessionId: "p" });
    expect(pinned.inspectorPin).toBe("p");
    expect(pinned.tabs).toBe(opened.tabs);
    expect(reduceAgents(pinned, { type: "inspectorPin", sessionId: "p" })).toBe(pinned);
    expect(reduceAgents(pinned, { type: "inspectorPin", sessionId: "" }).inspectorPin).toBe("");
  });

  it("outlives its session's tab: closing the tab, or all of them, keeps the pin", () => {
    const state = run({ type: "open", ref: P }, { type: "inspectorPin", sessionId: "p" }, { type: "close", tabId: "t2" }, { type: "open", ref: A }, { type: "closeAll" });
    expect(state.inspectorPin).toBe("p");
  });

  it("unpins when its session is dropped (deleted, or unknown on load), with or without a tab", () => {
    const withTab = run({ type: "open", ref: P }, { type: "inspectorPin", sessionId: "p" }, { type: "drop", match: (ref) => ref.kind === "session" && ref.key === "p" });
    expect(withTab.inspectorPin).toBe("");
    expect(keys(withTab)).toEqual([""]);
    const pinnedOnly = run({ type: "inspectorPin", sessionId: "p" });
    const dropped = reduceAgents(pinnedOnly, { type: "drop", match: (ref) => ref.kind === "session" && ref.key === "p" });
    expect(dropped).not.toBe(pinnedOnly);
    expect(dropped.inspectorPin).toBe("");
  });

  it("keeps the pin when another session is dropped, or a page of the same key", () => {
    const state = run({ type: "open", ref: P }, { type: "inspectorPin", sessionId: "p" });
    expect(reduceAgents(state, { type: "drop", match: (ref) => ref.kind === "session" && ref.key === "q" })).toBe(state);
    expect(reduceAgents(state, { type: "drop", match: (ref) => ref.kind === "thread" && ref.key === "p" }).inspectorPin).toBe("p");
  });
});

describe("retarget", () => {
  const PAGE: ResourceRef = { kind: "page", key: "agents" };
  const SETTINGS: ResourceRef = { kind: "settings", key: "" };
  const toSettings = (ref: ResourceRef) => (ref.kind === "page" && ref.key === "agents" ? { ref: SETTINGS, position: { view: "agents" } } : null);

  it("moves a tab in place: same id, pin and place, a fresh history at the position", () => {
    const state = run(
      { type: "open", ref: A },
      { type: "open", ref: PAGE, position: { view: "x" } },
      { type: "navigate", position: { view: "y" } },
      { type: "pin", tabId: "t3" },
      { type: "activate", tabId: "t2" },
      { type: "retarget", map: toSettings },
    );
    expect(state.tabs[1]).toEqual({ id: "t3", ref: SETTINGS, pinned: true, history: [{ view: "agents" }], cursor: 0 });
    expect(state.activeTabId).toBe("t2");
  });

  it("gives way to the tab that already shows the resource, which comes forward at the position", () => {
    const state = run(
      { type: "open", ref: SETTINGS, position: { view: "general" } },
      { type: "open", ref: PAGE },
      { type: "retarget", map: toSettings },
    );
    expect(state.tabs.map((tab) => tab.ref.kind)).toEqual(["home", "settings"]);
    expect(activeTab(state).id).toBe("t2");
    expect(currentPosition(activeTab(state))).toEqual({ view: "agents" });
    expect(canGoBack(activeTab(state))).toBe(true);
  });

  it("leaves the tab in front where it is when the one giving way was behind it", () => {
    const state = run(
      { type: "open", ref: PAGE },
      { type: "open", ref: SETTINGS, position: { view: "general" } },
      { type: "retarget", map: toSettings },
    );
    expect(state.tabs.map((tab) => tab.ref.kind)).toEqual(["home", "settings"]);
    expect(currentPosition(activeTab(state))).toEqual({ view: "general" });
    expect(state.closed).toEqual([]);
  });

  it("moves closed tabs, so reopening one brings back the new resource", () => {
    const state = run(
      { type: "open", ref: PAGE },
      { type: "close", tabId: "t2" },
      { type: "retarget", map: toSettings },
      { type: "reopen" },
    );
    expect(activeTab(state).ref).toEqual(SETTINGS);
    expect(currentPosition(activeTab(state))).toEqual({ view: "agents" });
  });

  it("returns the same state when nothing matches", () => {
    const state = run({ type: "open", ref: A }, { type: "close", tabId: "t2" });
    expect(reduceAgents(state, { type: "retarget", map: toSettings })).toBe(state);
  });
});

describe("hydrate", () => {
  it("replaces the state with a valid one", () => {
    const other = reduce(initialState(), { type: "open", ref: X });
    expect(reduce(initialState(), { type: "hydrate", state: other })).toBe(other);
  });

  it("rejects an invalid state", () => {
    const state = reduce(initialState(), { type: "open", ref: A });
    const invalid = { ...initialState(), agents: { ...initialAgents(), activeTabId: "nope" } };
    expect(reduce(state, { type: "hydrate", state: invalid })).toBe(state);
  });
});

describe("invariants and caps", () => {
  it("caps closed at CLOSED_MAX", () => {
    const actions: AgentsAction[] = [];
    for (let i = 0; i < CLOSED_MAX + 5; i++) {
      actions.push({ type: "open", ref: { kind: "thread", key: `n${i}` } });
    }
    actions.push({ type: "closeAll" });
    const state = run(...actions);
    expect(state.closed).toHaveLength(CLOSED_MAX);
    expect(state.closed[CLOSED_MAX - 1].tab.ref.key).toBe(`n${CLOSED_MAX + 4}`);
  });

  it("reports each violated invariant", () => {
    const broken: AgentsState = {
      ...initialAgents(),
      activeTabId: "t9",
      mru: ["t1", "t1"],
      nextId: 1,
    };
    const errors = checkAgentsInvariants(broken);
    expect(errors.some((e) => e.startsWith("INV-4"))).toBe(true);
    expect(errors.some((e) => e.startsWith("INV-5"))).toBe(true);
    expect(errors.some((e) => e.startsWith("INV-8"))).toBe(true);
  });
});

describe("randomized actions", () => {
  // mulberry32: a tiny seeded PRNG so a failing sequence can be replayed.
  function mulberry32(seed: number) {
    let a = seed >>> 0;
    return () => {
      a = (a + 0x6d2b79f5) >>> 0;
      let t = a;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  it("keeps every invariant across 2000 random actions", () => {
    const rnd = mulberry32(20261124);
    const pick = <T>(items: readonly T[]): T => items[Math.floor(rnd() * items.length)];
    const refs: ResourceRef[] = [A, B, X, HOME_REF, ...["p", "q", "r", "s"].map((key) => ({ kind: "session", key }))];
    const types = [
      "open", "navigate", "back", "forward", "activate", "close", "closeOthers", "closeToRight",
      "closeAll", "reopen", "pin", "unpin", "move", "drop", "retarget", "inspectorPin",
    ] as const;

    let state = initialAgents();
    for (let step = 0; step < 2000; step++) {
      // Mostly a tab that is open right now (ids only grow, so a fixed pool would soon miss them all).
      const tabId = rnd() < 0.9 ? pick(state.tabs).id : "t0";
      const position = pick([{}, { view: "a" }, { view: "b", anchor: "x" }]);
      const dropKey = pick(["a", "x", ""]);
      const retargetTo = pick(refs);
      const action: AgentsAction = (() => {
        switch (pick(types)) {
          case "open":
            return { type: "open", ref: pick(refs), position, background: rnd() < 0.3 };
          case "navigate":
            return { type: "navigate", position, tabId: rnd() < 0.5 ? tabId : undefined };
          case "back":
            return { type: "back", tabId: rnd() < 0.5 ? tabId : undefined };
          case "forward":
            return { type: "forward", tabId: rnd() < 0.5 ? tabId : undefined };
          case "activate":
            return { type: "activate", tabId, commit: rnd() < 0.7 };
          case "close":
            return { type: "close", tabId };
          case "closeOthers":
            return { type: "closeOthers", tabId };
          case "closeToRight":
            return { type: "closeToRight", tabId };
          case "closeAll":
            return { type: "closeAll" };
          case "reopen":
            return { type: "reopen" };
          case "pin":
            return { type: "pin", tabId };
          case "unpin":
            return { type: "unpin", tabId };
          case "move":
            return { type: "move", tabId, toIndex: rnd() < 0.05 ? Number.NaN : Math.floor(rnd() * 12) - 2 };
          case "drop":
            return { type: "drop", match: (ref: ResourceRef) => ref.key === dropKey };
          case "retarget":
            return { type: "retarget", map: (ref: ResourceRef) => (ref.key === dropKey ? { ref: retargetTo, position } : null) };
          case "inspectorPin":
            return { type: "inspectorPin", sessionId: pick(["", "p", "a"]) };
        }
      })();
      state = reduceAgents(state, action);
      expect(checkAgentsInvariants(state), `after step ${step}: ${JSON.stringify(action)}`).toEqual([]);
    }
  });

  it("keeps every invariant across 2000 random actions over both workspaces, changing one workspace at most", () => {
    const rnd = mulberry32(20261125);
    const pick = <T>(items: readonly T[]): T => items[Math.floor(rnd() * items.length)];
    const refs: ResourceRef[] = [A, B, X, ...["p", "q"].map((key) => ({ kind: "session", key }))];
    const files: ResourceRef[] = ["a.ts", "b.ts", "c.ts", "d.ts"].map((key) => ({ kind: "file", key }));
    const checkouts = [{ key: "", session: "", branch: "" }, { key: "/wt/p", session: "p", branch: "p" }, { key: "/wt/q", session: "q", branch: "q" }, { key: "/wt/q", session: "q", branch: "q2" }];
    const types = [
      "open", "close", "activate", "drop", "setMode", "hydrate", "ideView", "ideOpen", "ideActivate", "ideKeep", "ideClose", "ideDrop",
      "chatOpen", "ideTether", "ideCheckout",
    ] as const;

    let state = initialState();
    for (let step = 0; step < 2000; step++) {
      const tabId = pick(state.agents.tabs).id;
      const editors = state.ide.groups.flatMap((group) => group.editors);
      const editorId = editors.length > 0 && rnd() < 0.9 ? pick(editors).id : "e0";
      const dropKey = pick(["a", "a.ts", "x"]);
      const action: WorkbenchAction = (() => {
        switch (pick(types)) {
          case "open": return { type: "open", ref: pick(refs) };
          case "close": return { type: "close", tabId };
          case "activate": return { type: "activate", tabId };
          case "drop": return { type: "drop", match: (ref: ResourceRef) => ref.key === dropKey };
          case "setMode": return { type: "setMode", mode: pick(["agents", "ide"] as const) };
          case "hydrate": return { type: "hydrate", state: pick([initialState(), { ...initialState(), mode: "nope" as WorkbenchMode }]) };
          case "ideView": return { type: "ideView", view: pick(["explorer", "search", "scm", "debug"] as const) };
          case "ideOpen": return { type: "ideOpen", ref: pick(files), preview: rnd() < 0.5, position: pick([undefined, { anchor: "L1" }]) };
          case "ideActivate": return { type: "ideActivate", editorId };
          case "ideKeep": return { type: "ideKeep", editorId };
          case "ideClose": return { type: "ideClose", editorId };
          case "ideDrop": return { type: "ideDrop", match: (ref: ResourceRef) => ref.key === dropKey };
          case "chatOpen": return { type: "chatOpen", sessionId: pick(["", "p", "q"]) };
          case "ideTether": return { type: "ideTether", pinned: pick([null, "", "p"]) };
          case "ideCheckout": return { type: "ideCheckout", checkout: pick(checkouts) };
        }
      })();
      const before = state;
      state = reduce(state, action);
      const where = `after step ${step}: ${JSON.stringify(action)}`;
      expect(checkInvariants(state), where).toEqual([]);
      if (action.type !== "hydrate") {
        // The one link between the workspaces: a session brought to the front is the one the IDE follows.
        const followOnly = state.ide !== before.ide && JSON.stringify({ ...state.ide, tether: before.ide.tether }) === JSON.stringify(before.ide);
        const changed = [state.mode !== before.mode, state.agents !== before.agents, state.ide !== before.ide && !followOnly].filter(Boolean);
        expect(changed.length, where).toBeLessThanOrEqual(1);
      }
    }
  });
});

describe("modes", () => {
  it("switching mode changes only the mode, keeping both workspaces as they are", () => {
    const state = reduce(reduce(initialState(), { type: "open", ref: A }), { type: "ideOpen", ref: X });
    const ide = reduce(state, { type: "setMode", mode: "ide" });
    expect(ide.mode).toBe("ide");
    expect(ide.agents).toBe(state.agents);
    expect(ide.ide).toBe(state.ide);
    expect(reduce(ide, { type: "setMode", mode: "ide" })).toBe(ide);
    expect(reduce(ide, { type: "setMode", mode: "nope" as WorkbenchMode })).toBe(ide);
    expect(reduce(ide, { type: "setMode", mode: "agents" })).toEqual(state);
  });

  it("routes each action to its own workspace, whichever mode is in front", () => {
    const ide = reduce(initialState(), { type: "setMode", mode: "ide" });
    const opened = reduce(ide, { type: "open", ref: A });
    expect(opened.ide).toBe(ide.ide);
    expect(activeTab(opened.agents).ref).toEqual(A);
    const edited = reduce(opened, { type: "ideOpen", ref: X });
    expect(edited.agents).toBe(opened.agents);
    expect(edited.mode).toBe("ide");
  });

  it("follows the session brought to the front in either workspace, and nothing a restore brings", () => {
    const P: ResourceRef = { kind: "session", key: "p" };
    const Q: ResourceRef = { kind: "session", key: "q" };
    let state = reduce(initialState(), { type: "open", ref: P });
    expect(state.ide.tether.followed).toBe("p");
    // Home or a thread in front keeps the last session followed.
    state = reduce(state, { type: "open", ref: A });
    expect(state.ide.tether.followed).toBe("p");
    state = reduce(reduce(state, { type: "setMode", mode: "ide" }), { type: "chatOpen", sessionId: "q" });
    expect(state.ide.tether.followed).toBe("q");
    // Bringing P's tab forward again follows P, even though it was followed before.
    state = reduce(state, { type: "activate", tabId: findTab(state.agents, P)!.id });
    expect(state.ide.tether.followed).toBe("p");
    // A new conversation in the panel follows nothing new.
    expect(reduce(state, { type: "chatOpen", sessionId: "" }).ide.tether.followed).toBe("p");
    // A pin does not stop the follow from being recorded; it only wins over it.
    state = reduce(reduce(state, { type: "ideTether", pinned: "" }), { type: "open", ref: Q });
    expect(state.ide.tether).toEqual({ followed: "q", pinned: "" });
    const restored = reduce(initialState(), { type: "hydrate", state: { ...state, ide: { ...state.ide, tether: { followed: "x", pinned: null } } } });
    expect(restored.ide.tether.followed).toBe("x");
  });
});
