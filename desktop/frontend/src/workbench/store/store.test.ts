import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { storageKey } from "./persistence";
import { createWorkbenchStore } from "./store";
import { initialState } from "./reducer";
import type { ResourceRef } from "./types";

const A: ResourceRef = { kind: "thread", key: "a" };
const B: ResourceRef = { kind: "thread", key: "b" };

function fakeStorage(initial: Record<string, string> = {}) {
  const map = new Map<string, string>(Object.entries(initial));
  const setItem = vi.fn((key: string, value: string) => {
    map.set(key, value);
  });
  return {
    map,
    setItem,
    storage: { getItem: (key: string) => map.get(key) ?? null, setItem },
  };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("createWorkbenchStore", () => {
  it("notifies listeners once per effective dispatch and not for no-ops", () => {
    const store = createWorkbenchStore({ storage: fakeStorage().storage });
    const listener = vi.fn();
    store.subscribe(listener);

    store.dispatch({ type: "open", ref: A });
    store.dispatch({ type: "open", ref: A });
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("stops notifying after unsubscribe", () => {
    const store = createWorkbenchStore({ storage: fakeStorage().storage });
    const listener = vi.fn();
    const unsubscribe = store.subscribe(listener);
    unsubscribe();
    store.dispatch({ type: "open", ref: A });
    expect(listener).not.toHaveBeenCalled();
  });

  it("debounces the save to one write after saveDelayMs", () => {
    const fake = fakeStorage();
    const store = createWorkbenchStore({ storage: fake.storage, saveDelayMs: 300 });
    store.load("p");
    store.dispatch({ type: "open", ref: A });
    store.dispatch({ type: "open", ref: B });
    store.dispatch({ type: "navigate", position: { view: "x" } });

    vi.advanceTimersByTime(299);
    expect(fake.setItem).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(fake.setItem).toHaveBeenCalledTimes(1);
    expect(fake.setItem.mock.calls[0][0]).toBe(storageKey("p"));
  });

  it("flush writes immediately and writes nothing when there are no changes", () => {
    const fake = fakeStorage();
    const store = createWorkbenchStore({ storage: fake.storage });
    store.load("p");
    store.flush();
    expect(fake.setItem).not.toHaveBeenCalled();

    store.dispatch({ type: "open", ref: A });
    store.flush();
    expect(fake.setItem).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1000);
    expect(fake.setItem).toHaveBeenCalledTimes(1);
  });

  it("saves the old project on load and restores the other project's state", () => {
    const fake = fakeStorage();
    const store = createWorkbenchStore({ storage: fake.storage });
    store.load("p");
    store.dispatch({ type: "open", ref: A });

    store.load("q");
    expect(fake.map.has(storageKey("p"))).toBe(true);
    expect(store.getState()).toEqual(initialState());
    expect(store.project()).toBe("q");

    store.load("p");
    expect(store.getState().tabs.map((tab) => tab.ref.key)).toEqual(["", "a"]);
  });

  it("reloads a saved project through a new store", () => {
    const fake = fakeStorage();
    const first = createWorkbenchStore({ storage: fake.storage });
    first.load("p");
    first.dispatch({ type: "open", ref: A });
    first.flush();

    const second = createWorkbenchStore({ storage: fake.storage });
    second.load("p");
    expect(second.getState()).toEqual(first.getState());
  });

  it("loads the initial state when the stored text is corrupt", () => {
    const fake = fakeStorage({ [storageKey("p")]: "{not json" });
    const store = createWorkbenchStore({ storage: fake.storage });
    store.load("p");
    expect(store.getState()).toEqual(initialState());
  });

  it("does not save after load('') and does not read anything", () => {
    const fake = fakeStorage();
    const getItem = vi.fn(fake.storage.getItem);
    const store = createWorkbenchStore({ storage: { getItem, setItem: fake.setItem } });
    store.load("p");
    store.load("");
    store.dispatch({ type: "open", ref: A });
    store.flush();
    vi.advanceTimersByTime(1000);
    expect(fake.setItem).not.toHaveBeenCalled();
    expect(getItem).toHaveBeenCalledTimes(1);
    expect(store.getState()).not.toEqual(initialState());
  });

  it("loading the same project again is a no-op", () => {
    const store = createWorkbenchStore({ storage: fakeStorage().storage });
    store.load("p");
    const listener = vi.fn();
    store.subscribe(listener);
    store.load("p");
    expect(listener).not.toHaveBeenCalled();
  });

  it("keeps dispatching when the storage throws on write or read", () => {
    const throwing = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("quota");
      },
    };
    const store = createWorkbenchStore({ storage: throwing, saveDelayMs: 10 });
    expect(() => store.load("p")).not.toThrow();
    expect(store.getState()).toEqual(initialState());

    store.dispatch({ type: "open", ref: A });
    expect(store.getState().tabs).toHaveLength(2);
    expect(() => store.flush()).not.toThrow();
    expect(() => vi.advanceTimersByTime(10)).not.toThrow();
  });
});
