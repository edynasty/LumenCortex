import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetExecutionCapability, useExecutionEnabled } from "./execution-capability";

const mocks = vi.hoisted(() => ({ evalConfig: vi.fn() }));

vi.mock("./bridge", () => ({ bridge: mocks }));

/** Rejections the runtime could not deliver to any handler, collected while one read settles. */
function watchUnhandled() {
  const seen: unknown[] = [];
  const listener = (reason: unknown) => seen.push(reason);
  process.on("unhandledRejection", listener);
  return { seen, stop: () => process.off("unhandledRejection", listener) };
}

beforeEach(() => {
  resetExecutionCapability();
  mocks.evalConfig.mockReset();
});

afterEach(() => {
  resetExecutionCapability();
});

describe("execution capability", () => {
  it("is on when Core reports its execution runtimes on", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: true });
    const { result } = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(result.current).toBe(true));
  });

  it("is off when Core reports them off", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: false });
    const watch = watchUnhandled();
    const { result } = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(mocks.evalConfig).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 10));
    watch.stop();
    expect(result.current).toBe(false);
    expect(watch.seen).toEqual([]);
  });

  it("is off when the binding throws before it returns a promise", async () => {
    mocks.evalConfig.mockImplementation(() => { throw new Error("Wails bridge is not available"); });
    const watch = watchUnhandled();
    const { result } = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(mocks.evalConfig).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 10));
    watch.stop();
    expect(result.current).toBe(false);
    expect(watch.seen).toEqual([]);
  });

  it("is off when the read rejects", async () => {
    mocks.evalConfig.mockRejectedValue(new Error("execution is not configured"));
    const watch = watchUnhandled();
    const { result } = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(mocks.evalConfig).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 10));
    watch.stop();
    expect(result.current).toBe(false);
    expect(watch.seen).toEqual([]);
  });

  // A host that answers nothing (no configuration object) has said nothing it can run on: "off", like
  // any other failed read (DESIGN §15.1). Reading a field of the missing answer threw out of the chain,
  // which the app's own suite reported as an unhandled rejection.
  it("is off when the host answers nothing", async () => {
    mocks.evalConfig.mockResolvedValue(null);
    const watch = watchUnhandled();
    const { result } = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(mocks.evalConfig).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 10));
    watch.stop();
    expect(result.current).toBe(false);
    expect(watch.seen).toEqual([]);
  });

  it("reads Core once per workspace generation, however many ask and whenever", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: true });
    const first = renderHook(() => useExecutionEnabled(3));
    const second = renderHook(() => useExecutionEnabled(3));
    await waitFor(() => expect(first.result.current).toBe(true));
    await waitFor(() => expect(second.result.current).toBe(true));
    const later = renderHook(() => useExecutionEnabled(3));
    expect(later.result.current).toBe(true);
    expect(mocks.evalConfig).toHaveBeenCalledTimes(1);
  });

  // Opening another project starts a new generation, whose environment can switch execution the other way.
  it("reads Core again for a new workspace generation", async () => {
    mocks.evalConfig.mockResolvedValueOnce({ enabled: true }).mockResolvedValueOnce({ enabled: false });
    const { result, rerender } = renderHook(({ generation }) => useExecutionEnabled(generation), { initialProps: { generation: 1 } });
    await waitFor(() => expect(result.current).toBe(true));
    rerender({ generation: 2 });
    await waitFor(() => expect(mocks.evalConfig).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(result.current).toBe(false));
  });

  it("does not show the last generation's answer while the new one is read, nor take its late answer", async () => {
    const answers: ((value: { enabled: boolean }) => void)[] = [];
    mocks.evalConfig.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<{ enabled: boolean }>();
      answers.push(resolve);
      return promise;
    });
    const { result, rerender } = renderHook(({ generation }) => useExecutionEnabled(generation), { initialProps: { generation: 1 } });
    await waitFor(() => expect(answers).toHaveLength(1));
    rerender({ generation: 2 });
    await waitFor(() => expect(answers).toHaveLength(2));
    await act(async () => answers[0]({ enabled: true }));
    expect(result.current).toBe(false);
    await act(async () => answers[1]({ enabled: true }));
    expect(result.current).toBe(true);
    rerender({ generation: 3 });
    // Generation 3 is unread: generation 2's "on" says nothing about it.
    expect(result.current).toBe(false);
  });

  it("keeps eight generations and reads an evicted one again", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: true });
    for (let generation = 1; generation <= 9; generation += 1) {
      const { result } = renderHook(() => useExecutionEnabled(generation));
      await waitFor(() => expect(result.current).toBe(true));
    }
    expect(mocks.evalConfig).toHaveBeenCalledTimes(9);
    const kept = renderHook(() => useExecutionEnabled(2));
    expect(kept.result.current).toBe(true);
    expect(mocks.evalConfig).toHaveBeenCalledTimes(9);
    const evicted = renderHook(() => useExecutionEnabled(1));
    await waitFor(() => expect(evicted.result.current).toBe(true));
    expect(mocks.evalConfig).toHaveBeenCalledTimes(10);
  });

  it("is generation 0 when no generation is given", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: true });
    const bare = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(bare.result.current).toBe(true));
    const zero = renderHook(() => useExecutionEnabled(0));
    expect(zero.result.current).toBe(true);
    expect(mocks.evalConfig).toHaveBeenCalledTimes(1);
  });
});
