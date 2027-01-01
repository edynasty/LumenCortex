import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useComposerDraft, useComposerDrafts } from "./useComposerDraft";

// One composer over the window's draft store.
function useOne(id: string) {
  return useComposerDraft(useComposerDrafts(), "/a", id, "");
}

describe("useComposerDraft", () => {
  it("keeps a separate draft per key and restores it when the key comes back", () => {
    const { result, rerender } = renderHook(({ id }) => useOne(id), { initialProps: { id: "" } });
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
    const { result } = renderHook(() => useOne("s1"));
    act(() => result.current[1]("hello"));
    act(() => result.current[1]((text) => `${text} world`));
    expect(result.current[0]).toBe("hello world");
  });

  it("clears only the key it was bound to, even after the shown key changed", () => {
    const { result, rerender } = renderHook(({ id }) => useOne(id), { initialProps: { id: "s1" } });
    const setFromS1 = result.current[1];
    act(() => setFromS1("draft for s1"));
    rerender({ id: "s2" });
    act(() => result.current[1]("draft for s2"));
    act(() => setFromS1(""));
    expect(result.current[0]).toBe("draft for s2");
    rerender({ id: "s1" });
    expect(result.current[0]).toBe("");
  });

  it.each(["", "s1"])("restores both workspaces and binds a late setter to its own workspace for %s", (id) => {
    const { result, rerender } = renderHook(({ workspace }) => useComposerDraft(useComposerDrafts(), workspace, id, ""), {
      initialProps: { workspace: "/a" },
    });
    const setA = result.current[1];
    act(() => setA("project A"));
    rerender({ workspace: "/b" });
    expect(result.current[0]).toBe("");
    act(() => result.current[1]("project B"));
    act(() => setA((draft) => draft + " changed"));
    expect(result.current[0]).toBe("project B");
    rerender({ workspace: "/a" });
    expect(result.current[0]).toBe("project A changed");
    rerender({ workspace: "/b" });
    expect(result.current[0]).toBe("project B");
  });

  it("separates new Agents and panel drafts from one another and from a matching thread id", () => {
    const { result } = renderHook(() => {
      const drafts = useComposerDrafts();
      return {
        agents: useComposerDraft(drafts, "/a", "", ""),
        panel: useComposerDraft(drafts, "/a", "", "panel:new"),
        thread: useComposerDraft(drafts, "/a", "panel:new", ""),
      };
    });
    act(() => result.current.agents[1]("new task"));
    act(() => result.current.panel[1]("new panel task"));
    expect(result.current.agents[0]).toBe("new task");
    expect(result.current.panel[0]).toBe("new panel task");
    expect(result.current.thread[0]).toBe("");
  });

  it("gives a thread open in two composers one draft", () => {
    // The Agents thread and the IDE's Agent panel on the same session.
    const { result } = renderHook(() => {
      const drafts = useComposerDrafts();
      return {
        thread: useComposerDraft(drafts, "/a", "s1", ""),
        panel: useComposerDraft(drafts, "/a", "s1", "panel:new"),
        other: useComposerDraft(drafts, "/a", "", "panel:new"),
      };
    });
    act(() => result.current.thread[1]("typed in Agents"));
    expect(result.current.panel[0]).toBe("typed in Agents");
    act(() => result.current.panel[1]((text) => `${text}, finished in the IDE`));
    expect(result.current.thread[0]).toBe("typed in Agents, finished in the IDE");
    expect(result.current.other[0]).toBe("");
  });
});
