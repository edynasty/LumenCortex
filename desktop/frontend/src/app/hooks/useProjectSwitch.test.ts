import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useProjectSwitch } from "./useProjectSwitch";

function setup(activeRuns: number, result = true) {
  const pick = vi.fn().mockResolvedValue(result);
  const open = vi.fn().mockResolvedValue(result);
  const onSwitched = vi.fn();
  const hook = renderHook(
    ({ runs }: { runs: number }) => useProjectSwitch({ activeRuns: runs, pick, open, onSwitched }),
    { initialProps: { runs: activeRuns } },
  );
  return { ...hook, pick, open, onSwitched };
}

describe("useProjectSwitch", () => {
  it("switches at once when no thread is running", async () => {
    const { result, pick, onSwitched } = setup(0);
    await act(async () => result.current.pickWorkspace());
    expect(pick).toHaveBeenCalledTimes(1);
    expect(onSwitched).toHaveBeenCalledTimes(1);
    expect(result.current.confirm.open).toBe(false);
  });

  it("asks first when runs are active, and does nothing until proceed", async () => {
    const { result, pick, onSwitched } = setup(2);
    await act(async () => result.current.pickWorkspace());
    expect(pick).not.toHaveBeenCalled();
    expect(result.current.confirm).toMatchObject({ open: true, runs: 2 });

    await act(async () => result.current.confirm.proceed());
    expect(pick).toHaveBeenCalledTimes(1);
    expect(onSwitched).toHaveBeenCalledTimes(1);
    expect(result.current.confirm.open).toBe(false);
  });

  it("opens the stored path on proceed, and cancel drops the request", async () => {
    const { result, open, pick } = setup(1);
    await act(async () => result.current.openWorkspace("/repo/b"));
    await act(async () => result.current.confirm.cancel());
    await act(async () => result.current.confirm.proceed());
    expect(open).not.toHaveBeenCalled();
    expect(pick).not.toHaveBeenCalled();
    expect(result.current.confirm.open).toBe(false);

    await act(async () => result.current.openWorkspace("/repo/b"));
    await act(async () => result.current.confirm.proceed());
    expect(open).toHaveBeenCalledWith("/repo/b");
  });

  it("does not switch when the open fails", async () => {
    const { result, onSwitched } = setup(0, false);
    await act(async () => result.current.openWorkspace("/repo/b"));
    expect(onSwitched).not.toHaveBeenCalled();
  });

  it("reads the run count at request time, not when the request was stored", async () => {
    const { result, rerender, pick } = setup(1);
    await act(async () => result.current.pickWorkspace());
    rerender({ runs: 0 });
    // The dialog is still open for the request made while a run was active.
    expect(result.current.confirm.open).toBe(true);
    expect(pick).not.toHaveBeenCalled();
  });
});
