import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useProjectSwitch } from "./useProjectSwitch";

/** `activeRuns` is the window's count; `core` what Core reports when asked (by default the same). */
/** `result` is the project Core answers the open with (null: the open failed); `/repo/a` is open. */
function setup(activeRuns: number, result: string | null = "/repo/b", core: () => Promise<number> = async () => activeRuns) {
  const pick = vi.fn().mockResolvedValue(result);
  const open = vi.fn().mockResolvedValue(result);
  const onSwitched = vi.fn();
  const countActiveRuns = vi.fn(core);
  const hook = renderHook(
    ({ runs }: { runs: number }) => useProjectSwitch({ workspace: "/repo/a", activeRuns: runs, countActiveRuns, pick, open, onSwitched }),
    { initialProps: { runs: activeRuns } },
  );
  return { ...hook, pick, open, onSwitched, countActiveRuns };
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
    const { result, onSwitched } = setup(0, null);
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

  it("asks first when Core reports a run the window has not heard of yet", async () => {
    // The run started a round trip ago: Core has it, the window's state does not yet (M1-L09).
    const { result, open, onSwitched } = setup(0, "/repo/b", async () => 1);
    await act(async () => result.current.openWorkspace("/repo/b"));
    expect(open).not.toHaveBeenCalled();
    expect(onSwitched).not.toHaveBeenCalled();
    expect(result.current.confirm).toMatchObject({ open: true, runs: 1 });
  });

  it("switches at once when Core reports no run, whatever the window still shows", async () => {
    const { result, open } = setup(1, "/repo/b", async () => 0);
    await act(async () => result.current.openWorkspace("/repo/b"));
    expect(open).toHaveBeenCalledWith("/repo/b");
    expect(result.current.confirm.open).toBe(false);
  });

  it("falls back to the window's count when Core does not answer", async () => {
    const { result, pick } = setup(2, "/repo/b", () => Promise.reject(new Error("engine closed")));
    await act(async () => result.current.pickWorkspace());
    expect(pick).not.toHaveBeenCalled();
    expect(result.current.confirm).toMatchObject({ open: true, runs: 2 });
  });

  it("opens the open project's own path at once and keeps the window's state (WS-01)", async () => {
    // Runs are active, but Core keeps the open project's engine: nothing to confirm, nothing to reset.
    const { result, open, onSwitched, countActiveRuns } = setup(2, "/repo/a");
    await act(async () => result.current.openWorkspace("/repo/a"));
    expect(open).toHaveBeenCalledWith("/repo/a");
    expect(countActiveRuns).not.toHaveBeenCalled();
    expect(result.current.confirm.open).toBe(false);
    expect(onSwitched).not.toHaveBeenCalled();
  });

  it("keeps the window's state when an alias turns out to be the open project", async () => {
    // Only Core can tell an alias is the open project: the switch asks, and Core answers with /repo/a.
    const { result, open, onSwitched } = setup(1, "/repo/a");
    await act(async () => result.current.openWorkspace("/links/a"));
    expect(result.current.confirm.open).toBe(true);
    await act(async () => result.current.confirm.proceed());
    expect(open).toHaveBeenCalledWith("/links/a");
    expect(onSwitched).not.toHaveBeenCalled();
  });

  it("keeps the window's state when the picker is cancelled", async () => {
    const { result, pick, onSwitched } = setup(0, "/repo/a");
    await act(async () => result.current.pickWorkspace());
    expect(pick).toHaveBeenCalledTimes(1);
    expect(onSwitched).not.toHaveBeenCalled();
  });
});
