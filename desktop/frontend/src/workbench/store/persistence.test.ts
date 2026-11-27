import { describe, expect, it } from "vitest";
import { initialIde } from "./ide-reducer";
import { PERSISTED_HISTORY, STORAGE_MAX_CHARS, deserialize, legacyStorageKey, serialize, storageKey } from "./persistence";
import { activeTab, checkInvariants, currentPosition, findTab, initialState, reduce } from "./reducer";
import { HOME_REF, type ResourceRef, type WorkbenchAction, type WorkbenchState } from "./types";

const A: ResourceRef = { kind: "thread", key: "a" };
const B: ResourceRef = { kind: "thread", key: "b" };
const F: ResourceRef = { kind: "file", key: "src/main.ts" };

function apply(state: WorkbenchState, ...actions: WorkbenchAction[]): WorkbenchState {
  return actions.reduce((current, action) => reduce(current, action), state);
}

function sample(): WorkbenchState {
  return apply(
    initialState(),
    { type: "open", ref: A },
    { type: "open", ref: B, position: { view: "changes", anchor: "L10" } },
    { type: "pin", tabId: "t3" },
    { type: "ideOpen", ref: F, preview: true, position: { anchor: "L3" } },
    { type: "ideView", view: "scm" },
    { type: "setMode", mode: "ide" },
  );
}

const keys = (state: WorkbenchState | null) => state?.agents.tabs.map((tab) => tab.ref.key);
const big = (char: string, size: number) => char.repeat(size);

describe("storage keys", () => {
  it("prefix the project name with the schema version", () => {
    expect(storageKey("demo")).toBe("lcx-workbench:v2:demo");
    expect(legacyStorageKey("demo")).toBe("lcx-workbench:v1:demo");
  });
});

describe("round trip", () => {
  it("serializes and deserializes an equal state, mode and IDE included", () => {
    const state = sample();
    expect(deserialize(serialize(state))).toEqual(state);
  });

  it("keeps the IDE's closed editors, and reads a state saved before they were kept as having none", () => {
    const state = apply(sample(), { type: "ideOpen", ref: B }, { type: "ideClose", editorId: "e3" });
    expect(state.ide.closed).toEqual([{ ref: B, position: {} }]);
    expect(deserialize(serialize(state))).toEqual(state);
    const older = JSON.parse(serialize(state)) as { ide: Record<string, unknown> };
    delete older.ide.closed;
    expect(deserialize(JSON.stringify(older))?.ide.closed).toEqual([]);
    older.ide.closed = [{ ref: B }];
    expect(deserialize(JSON.stringify(older))).toBeNull();
  });

  it("keeps the Agent panel's conversations and open state, reads a state saved before the panel as an open new conversation, and rejects a broken one", () => {
    const state = apply(sample(), { type: "chatOpen", sessionId: "s1" }, { type: "chatOpen", sessionId: "s2" }, { type: "chatOpen", sessionId: "s1" }, { type: "chatPanel", open: false });
    expect(deserialize(serialize(state))?.ide.chat).toEqual({ sessions: ["s1", "s2"], active: "s1", open: false });
    const older = JSON.parse(serialize(state)) as { ide: Record<string, unknown> };
    delete older.ide.chat;
    expect(deserialize(JSON.stringify(older))?.ide.chat).toEqual({ sessions: [], active: "", open: true });
    older.ide.chat = { sessions: ["s1"], active: "s9", open: true };
    expect(deserialize(JSON.stringify(older))).toBeNull();
    older.ide.chat = { sessions: [1], active: "", open: true };
    expect(deserialize(JSON.stringify(older))).toBeNull();
    older.ide.chat = { sessions: ["s1"], active: "s1" };
    expect(deserialize(JSON.stringify(older))).toBeNull();
  });

  it("keeps the tether, the checkout in front and the stashed checkouts, reads a state saved before them as following the project checkout, and rejects a broken one", () => {
    const state = apply(
      sample(),
      { type: "ideTether", pinned: "s1" },
      { type: "ideCheckout", checkout: { key: "/wt/s1", session: "s1", branch: "lc/s1" } },
      { type: "ideOpen", ref: { kind: "file", key: "wt.go" } },
    );
    expect(state.ide.stash.map((entry) => entry.key)).toEqual([""]);
    expect(deserialize(serialize(state))).toEqual(state);
    const older = JSON.parse(serialize(state)) as { ide: Record<string, unknown> };
    delete older.ide.tether;
    delete older.ide.checkout;
    delete older.ide.stash;
    const read = deserialize(JSON.stringify(older))?.ide;
    expect([read?.tether, read?.checkout, read?.stash]).toEqual([{ followed: "", pinned: null }, { key: "", session: "", branch: "" }, []]);
    for (const broken of [{ tether: { followed: "", pinned: 3 } }, { checkout: { key: "/wt/x", session: "", branch: "" } }, { stash: [{ key: "/wt/y", layout: { groups: [], activeGroupId: "g1", closed: [] } }] }]) {
      expect(deserialize(JSON.stringify({ ...older, ide: { ...older.ide, ...broken } })), JSON.stringify(broken)).toBeNull();
    }
  });

  it("keeps the inspector pin, reads a state saved before it as following the tab in front, and drops a malformed one alone", () => {
    const state = apply(sample(), { type: "inspectorPin", sessionId: "s1" });
    expect(deserialize(serialize(state))?.agents.inspectorPin).toBe("s1");
    const older = JSON.parse(serialize(state)) as { agents: Record<string, unknown> };
    delete older.agents.inspectorPin;
    expect(deserialize(JSON.stringify(older))?.agents.inspectorPin).toBe("");
    // A malformed pin is only a pin that cannot be understood: it reads as following the tab in front,
    // and the user's tabs, mode and IDE editors are not thrown away with it.
    older.agents.inspectorPin = 7;
    const restored = deserialize(JSON.stringify(older));
    expect(restored?.agents.inspectorPin).toBe("");
    // B was pinned as a tab in the sample, so it sits before A: home, pinned, unpinned.
    expect(keys(restored)).toEqual(["", "b", "a"]);
    expect(restored?.mode).toBe("ide");
    older.agents.inspectorPin = null;
    expect(deserialize(JSON.stringify(older))?.agents.inspectorPin).toBe("");
  });

  it("keeps the cursor on the same position when history is windowed", () => {
    const actions: WorkbenchAction[] = [{ type: "open", ref: A }];
    for (let i = 0; i < 30; i++) actions.push({ type: "navigate", position: { view: `v${i}` } });
    actions.push(...Array.from({ length: 10 }, () => ({ type: "back" as const })));
    const state = apply(initialState(), ...actions);
    const restored = deserialize(serialize(state));
    expect(restored).not.toBeNull();
    const tab = activeTab(restored!.agents);
    expect(tab.history).toHaveLength(PERSISTED_HISTORY);
    expect(currentPosition(tab).view).toBe("v19");
  });
});

describe("version 1", () => {
  it("becomes the Agents workspace, in front, beside an empty IDE", () => {
    const agents = apply(initialState(), { type: "open", ref: A }, { type: "open", ref: B }).agents;
    const legacy = JSON.stringify({ version: 1, ...agents });
    expect(deserialize(legacy)).toEqual({ version: 2, mode: "agents", agents, ide: initialIde() });
  });

  it("is rejected when its tabs are invalid", () => {
    const agents = apply(initialState(), { type: "open", ref: A }).agents;
    expect(deserialize(JSON.stringify({ version: 1, ...agents, activeTabId: "t9" }))).toBeNull();
  });
});

describe("size degradation", () => {
  it("drops the closed list first when the state is too large", () => {
    const state = apply(
      initialState(),
      { type: "open", ref: A, position: { anchor: big("x", 150_000) } },
      { type: "open", ref: B, position: { anchor: big("y", 150_000) } },
      { type: "closeAll" },
    );
    const json = serialize(state);
    expect(json.length).toBeLessThanOrEqual(STORAGE_MAX_CHARS);
    const restored = deserialize(json);
    expect(restored?.agents.closed).toEqual([]);
    expect(keys(restored)).toEqual([""]);
  });

  it("forgets editor positions before touching any tab", () => {
    const state = apply(initialState(), { type: "open", ref: A }, { type: "ideOpen", ref: F, position: { anchor: big("p", 300_000) } });
    const restored = deserialize(serialize(state));
    expect(keys(restored)).toEqual(["", "a"]);
    expect(restored?.ide.groups[0].editors.map((editor) => [editor.ref.key, editor.position])).toEqual([[F.key, {}]]);
  });

  it("forgets other checkouts' editors before the positions of the editors in front", () => {
    const state = apply(
      initialState(),
      { type: "ideOpen", ref: F, position: { anchor: big("s", 200_000) } },
      { type: "ideCheckout", checkout: { key: "/wt/s1", session: "s1", branch: "lc/s1" } },
      { type: "ideOpen", ref: F, position: { anchor: big("f", 100_000) } },
    );
    const restored = deserialize(serialize(state));
    expect(restored?.ide.stash).toEqual([]);
    expect(restored?.ide.checkout.key).toBe("/wt/s1");
    expect(restored?.ide.groups[0].editors[0].position.anchor?.length).toBe(100_000);
  });

  it("collapses every tab's history to its current position", () => {
    const actions: WorkbenchAction[] = [{ type: "open", ref: A }];
    for (let i = 0; i < 19; i++) actions.push({ type: "navigate", position: { anchor: `a${i}` + big("z", 14_000) } });
    const restored = deserialize(serialize(apply(initialState(), ...actions)));
    expect(restored).not.toBeNull();
    const tab = findTab(restored!.agents, A)!;
    expect(tab.history).toHaveLength(1);
    expect(currentPosition(tab).anchor?.startsWith("a18")).toBe(true);
  });

  it("drops unpinned tabs from the end, keeping pinned, active and earlier tabs", () => {
    let state = apply(initialState(), { type: "open", ref: { kind: "thread", key: "p" } });
    state = apply(state, { type: "pin", tabId: "t2" });
    for (let i = 1; i <= 20; i++) {
      state = apply(state, { type: "open", ref: { kind: "thread", key: `u${i}` }, position: { anchor: big("u", 20_000) } });
    }
    const json = serialize(state);
    expect(json.length).toBeLessThanOrEqual(STORAGE_MAX_CHARS);
    const restored = keys(deserialize(json));
    expect(restored).toContain("p");
    expect(restored).toContain("u1");
    expect(restored).toContain("u20");
    expect(restored).not.toContain("u19");
  });

  it("drops non-active pinned tabs only as a last resort", () => {
    let state = initialState();
    for (const key of ["p1", "p2", "p3"]) {
      state = apply(state, { type: "open", ref: { kind: "thread", key }, position: { anchor: big("p", 100_000) } });
      state = apply(state, { type: "pin", tabId: activeTab(state.agents).id });
    }
    const json = serialize(state);
    expect(json.length).toBeLessThanOrEqual(STORAGE_MAX_CHARS);
    const restored = keys(deserialize(json));
    expect(restored).toEqual(["", "p1", "p3"]);
  });

  it("collapses an oversized active tab's position as the final stage", () => {
    const state = apply(initialState(), { type: "open", ref: A, position: { anchor: big("x", 300_000) } });
    const json = serialize(state);
    expect(json.length).toBeLessThanOrEqual(STORAGE_MAX_CHARS);
    const restored = deserialize(json);
    expect(keys(restored)).toEqual(["", "a"]);
    expect(findTab(restored!.agents, A)?.history).toEqual([{}]);
  });
});

describe("deserialize", () => {
  function fromJson(mutate: (value: { version: unknown; mode: unknown; agents: Record<string, unknown>; ide: Record<string, unknown> } & Record<string, unknown>) => void): string {
    const value = JSON.parse(serialize(sample()));
    mutate(value);
    return JSON.stringify(value);
  }

  it("returns null for null, non-JSON and an unknown version", () => {
    expect(deserialize(null)).toBeNull();
    expect(deserialize("{not json")).toBeNull();
    expect(deserialize(fromJson((v) => (v.version = 3)))).toBeNull();
  });

  it("returns null for an unknown mode or a missing workspace", () => {
    expect(deserialize(fromJson((v) => (v.mode = "editor")))).toBeNull();
    expect(deserialize(fromJson((v) => delete (v as Record<string, unknown>).ide))).toBeNull();
    expect(deserialize(fromJson((v) => (v.agents = [] as unknown as Record<string, unknown>)))).toBeNull();
  });

  it("returns null for wrong field types", () => {
    expect(deserialize(fromJson((v) => (v.agents.tabs = "nope")))).toBeNull();
    expect(deserialize(fromJson((v) => (v.agents.mru = [1, 2])))).toBeNull();
    expect(deserialize(fromJson((v) => (v.agents.nextId = "9")))).toBeNull();
    expect(deserialize(fromJson((v) => (v.agents.tabs = [{ ...(v.agents.tabs as object[])[0], pinned: "yes" }])))).toBeNull();
    expect(deserialize(fromJson((v) => (v.ide.view = "outline")))).toBeNull();
    expect(deserialize(fromJson((v) => (v.ide.groups = [{ id: "g1", editors: [{ id: "e2", ref: F, preview: "no", position: {} }], activeEditorId: "e2", mru: ["e2"] }])))).toBeNull();
  });

  it("returns null for an extra home tab", () => {
    expect(
      deserialize(
        fromJson((v) => {
          const tabs = v.agents.tabs as Record<string, unknown>[];
          v.agents.tabs = [...tabs, { id: "t9", ref: HOME_REF, pinned: false, history: [{}], cursor: 0 }];
          v.agents.mru = [...(v.agents.mru as string[]), "t9"];
          v.agents.nextId = 10;
        }),
      ),
    ).toBeNull();
  });

  it("returns null for a bad cursor", () => {
    expect(
      deserialize(
        fromJson((v) => {
          const tabs = v.agents.tabs as Record<string, unknown>[];
          v.agents.tabs = tabs.map((tab) => ({ ...tab, cursor: 5 }));
        }),
      ),
    ).toBeNull();
  });

  it("returns null when an mru is not a permutation of its ids", () => {
    expect(deserialize(fromJson((v) => (v.agents.mru = ["t1", "t1", "t3"])))).toBeNull();
    expect(deserialize(fromJson((v) => ((v.ide.groups as Record<string, unknown>[])[0].mru = [])))).toBeNull();
  });

  it("drops unknown extra properties and returns a valid state", () => {
    const state = sample();
    const restored = deserialize(
      fromJson((v) => {
        v.extra = "x";
        (v.agents.tabs as Record<string, unknown>[]).forEach((tab) => (tab.note = 1));
        (v.ide.groups as Record<string, unknown>[]).forEach((group) => (group.note = 1));
      }),
    );
    expect(restored).toEqual(state);
    expect(checkInvariants(restored!)).toEqual([]);
    expect(restored).not.toHaveProperty("extra");
  });
});
