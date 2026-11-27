import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useSettledThrough } from "./drawn-messages";

describe("useSettledThrough", () => {
  it("lets what arrives after a thread is drawn rise in, and keeps what was shown still when it is drawn again", () => {
    const first = renderHook(({ last }) => useSettledThrough("thread-a", last), { initialProps: { last: 5 as number | undefined } });
    // Never drawn in this window: everything is new.
    expect(first.result.current).toBe(-1);
    // A message arrives while the thread is on screen: still newer than what was there when it was drawn.
    first.rerender({ last: 6 });
    expect(first.result.current).toBe(-1);
    first.unmount();

    // Its tab switched back to: the view remounts, and everything it showed is history.
    const again = renderHook(({ last }) => useSettledThrough("thread-a", last), { initialProps: { last: 6 as number | undefined } });
    expect(again.result.current).toBe(6);
    again.rerender({ last: 7 });
    expect(again.result.current).toBe(6);
  });

  it("reads afresh when the same view is handed another thread", () => {
    renderHook(() => useSettledThrough("thread-b", 3)).unmount();
    const view = renderHook(({ id }) => useSettledThrough(id, 9), { initialProps: { id: "thread-c" } });
    expect(view.result.current).toBe(-1);
    view.rerender({ id: "thread-b" });
    expect(view.result.current).toBe(3);
  });
});
