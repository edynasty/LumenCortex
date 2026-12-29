import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useSettledThrough } from "./drawn-messages";

describe("useSettledThrough", () => {
  it("keeps what a thread opens with still, and lets only what arrives after it rise in", () => {
    const view = renderHook(({ last }) => useSettledThrough("a", last), { initialProps: { last: undefined as number | undefined } });
    view.rerender({ last: 5 });
    expect(view.result.current).toBe(5);
    view.rerender({ last: 6 });
    expect(view.result.current).toBe(5);
  });

  it("reads afresh when the same view is handed another thread", () => {
    const view = renderHook(({ id, last }) => useSettledThrough(id, last), { initialProps: { id: "a", last: 9 as number | undefined } });
    view.rerender({ id: "b", last: undefined });
    view.rerender({ id: "b", last: 3 });
    expect(view.result.current).toBe(3);
  });
});
