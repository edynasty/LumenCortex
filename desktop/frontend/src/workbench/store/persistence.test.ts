import { describe, expect, it } from "vitest";
import { PERSISTED_HISTORY, STORAGE_MAX_CHARS, deserialize, serialize, storageKey } from "./persistence";
import { activeTab, checkInvariants, currentPosition, findTab, initialState, reduce } from "./reducer";
import { HOME_REF, type ResourceRef, type WorkbenchAction, type WorkbenchState } from "./types";

const A: ResourceRef = { kind: "thread", key: "a" };
const B: ResourceRef = { kind: "thread", key: "b" };

function apply(state: WorkbenchState, ...actions: WorkbenchAction[]): WorkbenchState {
  return actions.reduce((current, action) => reduce(current, action), state);
}

function sample(): WorkbenchState {
  return apply(
    initialState(),
    { type: "open", ref: A },
    { type: "open", ref: B, position: { view: "changes", anchor: "L10" } },
    { type: "pin", tabId: "t3" },
  );
}

const keys = (state: WorkbenchState | null) => state?.tabs.map((tab) => tab.ref.key);
const big = (char: string, size: number) => char.repeat(size);

describe("storageKey", () => {
  it("prefixes the project name", () => {
    expect(storageKey("demo")).toBe("lcx-workbench:v1:demo");
  });
});

describe("round trip", () => {
  it("serializes and deserializes an equal state", () => {
    const state = sample();
    expect(deserialize(serialize(state))).toEqual(state);
  });

  it("keeps the cursor on the same position when history is windowed", () => {
    const actions: WorkbenchAction[] = [{ type: "open", ref: A }];
    for (let i = 0; i < 30; i++) actions.push({ type: "navigate", position: { view: `v${i}` } });
    actions.push(...Array.from({ length: 10 }, () => ({ type: "back" as const })));
    const state = apply(initialState(), ...actions);
    const restored = deserialize(serialize(state));
    expect(restored).not.toBeNull();
    const tab = activeTab(restored!);
    expect(tab.history).toHaveLength(PERSISTED_HISTORY);
    expect(currentPosition(tab).view).toBe("v19");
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
    expect(restored?.closed).toEqual([]);
    expect(keys(restored)).toEqual([""]);
  });

  it("collapses every tab's history to its current position", () => {
    const actions: WorkbenchAction[] = [{ type: "open", ref: A }];
    for (let i = 0; i < 19; i++) actions.push({ type: "navigate", position: { anchor: `a${i}` + big("z", 14_000) } });
    const restored = deserialize(serialize(apply(initialState(), ...actions)));
    expect(restored).not.toBeNull();
    const tab = findTab(restored!, A)!;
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
      state = apply(state, { type: "pin", tabId: activeTab(state).id });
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
    expect(findTab(restored!, A)?.history).toEqual([{}]);
  });
});

describe("deserialize", () => {
  function fromJson(mutate: (value: Record<string, unknown>) => void): string {
    const value = JSON.parse(serialize(sample())) as Record<string, unknown>;
    mutate(value);
    return JSON.stringify(value);
  }

  it("returns null for null, non-JSON and a wrong version", () => {
    expect(deserialize(null)).toBeNull();
    expect(deserialize("{not json")).toBeNull();
    expect(deserialize(fromJson((v) => (v.version = 2)))).toBeNull();
  });

  it("returns null for wrong field types", () => {
    expect(deserialize(fromJson((v) => (v.tabs = "nope")))).toBeNull();
    expect(deserialize(fromJson((v) => (v.mru = [1, 2])))).toBeNull();
    expect(deserialize(fromJson((v) => (v.nextId = "9")))).toBeNull();
    expect(deserialize(fromJson((v) => (v.tabs = [{ ...(v.tabs as object[])[0], pinned: "yes" }])))).toBeNull();
  });

  it("returns null for an extra home tab", () => {
    expect(
      deserialize(
        fromJson((v) => {
          const tabs = v.tabs as Record<string, unknown>[];
          v.tabs = [...tabs, { id: "t9", ref: HOME_REF, pinned: false, history: [{}], cursor: 0 }];
          v.mru = [...(v.mru as string[]), "t9"];
          v.nextId = 10;
        }),
      ),
    ).toBeNull();
  });

  it("returns null for a bad cursor", () => {
    expect(
      deserialize(
        fromJson((v) => {
          const tabs = v.tabs as Record<string, unknown>[];
          v.tabs = tabs.map((tab) => ({ ...tab, cursor: 5 }));
        }),
      ),
    ).toBeNull();
  });

  it("returns null when mru is not a permutation of the tab ids", () => {
    expect(deserialize(fromJson((v) => (v.mru = ["t1", "t1", "t3"])))).toBeNull();
  });

  it("drops unknown extra properties and returns a valid state", () => {
    const state = sample();
    const restored = deserialize(
      fromJson((v) => {
        v.extra = "x";
        (v.tabs as Record<string, unknown>[]).forEach((tab) => (tab.note = 1));
      }),
    );
    expect(restored).toEqual(state);
    expect(checkInvariants(restored!)).toEqual([]);
    expect(restored).not.toHaveProperty("extra");
  });
});
