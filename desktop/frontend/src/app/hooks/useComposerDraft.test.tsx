import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useComposerDraft } from "./useComposerDraft";

describe("useComposerDraft", () => {
  it("keeps a separate draft per key and restores it when the key comes back", () => {
    const { result, rerender } = renderHook(({ id }) => useComposerDraft(id), { initialProps: { id: "" } });
    act(() => result.current[1]("new task text"));
    rerender({ id: "s1" });
    expect(result.current[0]).toBe("");
    act(() => result.current[1]("thread text"));
    rerender({ id: "" });
    expect(result.current[0]).toBe("new task text");
    rerender({ id: "s1" });
    expect(result.current[0]).toBe("thread text");
  });

  it("accepts an updater function against the draft of its own key", () => {
    const { result } = renderHook(() => useComposerDraft("s1"));
    act(() => result.current[1]("hello"));
    act(() => result.current[1]((text) => `${text} world`));
    expect(result.current[0]).toBe("hello world");
  });

  it("clears only the key it was bound to, even after the shown key changed", () => {
    const { result, rerender } = renderHook(({ id }) => useComposerDraft(id), { initialProps: { id: "s1" } });
    const setFromS1 = result.current[1];
    act(() => setFromS1("draft for s1"));
    rerender({ id: "s2" });
    act(() => result.current[1]("draft for s2"));
    act(() => setFromS1(""));
    expect(result.current[0]).toBe("draft for s2");
    rerender({ id: "s1" });
    expect(result.current[0]).toBe("");
  });
});
