import { renderHook, waitFor } from "@testing-library/react";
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

  it("reads Core once per process", async () => {
    mocks.evalConfig.mockResolvedValue({ enabled: true });
    const first = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(first.result.current).toBe(true));
    const second = renderHook(() => useExecutionEnabled());
    await waitFor(() => expect(second.result.current).toBe(true));
    expect(mocks.evalConfig).toHaveBeenCalledTimes(1);
  });
});
