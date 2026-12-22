import { describe, expect, it } from "vitest";
import { activeEditor, activeGroup, checkIdeInvariants, initialIde, reduceIde } from "./ide-reducer";
import { CHAT_MAX, STASH_MAX, type Checkout, type IdeState, type ResourceRef, type IdeAction } from "./types";

const fileRef = (key: string): ResourceRef => ({ kind: "file", key });
const A = fileRef("src/a.ts");
const B = fileRef("src/b.ts");
const C = fileRef("src/c.ts");

function run(...actions: IdeAction[]): IdeState {
  let state = initialIde();
  for (const action of actions) {
    state = reduceIde(state, action);
    expect(checkIdeInvariants(state)).toEqual([]);
  }
  return state;
}

const editorKeys = (state: IdeState, group = 0) => state.groups[group].editors.map((editor) => `${editor.ref.key}${editor.preview ? "*" : ""}`);
const idOf = (state: IdeState, ref: ResourceRef) => state.groups.flatMap((group) => group.editors).find((editor) => editor.ref.key === ref.key)?.id ?? "";

describe("initialIde", () => {
  it("is the Explorer view and one empty group", () => {
    const state = initialIde();
    expect(state.view).toBe("explorer");
    expect(state.groups).toEqual([{ id: "g1", editors: [], activeEditorId: null, mru: [] }]);
    expect(checkIdeInvariants(state)).toEqual([]);
  });
});

describe("ideOpen", () => {
  it("opens new editors to the right of the active one and focuses them", () => {
    let state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B });
    state = reduceIde(state, { type: "ideActivate", editorId: idOf(state, A) });
    state = reduceIde(state, { type: "ideOpen", ref: C });
    expect(editorKeys(state)).toEqual(["src/a.ts", "src/c.ts", "src/b.ts"]);
    expect(activeEditor(state)?.ref).toEqual(C);
  });

  it("replaces the group's preview editor in place with the next preview", () => {
    const state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B, preview: true }, { type: "ideOpen", ref: C, preview: true });
    expect(editorKeys(state)).toEqual(["src/a.ts", "src/c.ts*"]);
    expect(activeGroup(state).mru).toHaveLength(2);
  });

  it("keeps an existing editor, revealing a new position, and a permanent open ends its preview", () => {
    const opened = run({ type: "ideOpen", ref: A, preview: true }, { type: "ideOpen", ref: B });
    const again = reduceIde(opened, { type: "ideOpen", ref: A, position: { anchor: "L42" } });
    expect(editorKeys(again)).toEqual(["src/a.ts", "src/b.ts"]);
    expect(activeEditor(again)?.position).toEqual({ anchor: "L42" });
    const previewAgain = reduceIde(run({ type: "ideOpen", ref: A, preview: true }), { type: "ideOpen", ref: A, preview: true });
    expect(editorKeys(previewAgain)).toEqual(["src/a.ts*"]);
  });

  it("returns the same state when the editor is already in front and nothing changes", () => {
    const state = run({ type: "ideOpen", ref: A });
    expect(reduceIde(state, { type: "ideOpen", ref: A })).toBe(state);
    expect(reduceIde(state, { type: "ideOpen", ref: A, groupId: "g99" })).toBe(state);
  });
});

describe("ideKeep, ideActivate and ideView", () => {
  it("makes a preview permanent once, and ignores permanent or unknown editors", () => {
    const state = run({ type: "ideOpen", ref: A, preview: true });
    const kept = reduceIde(state, { type: "ideKeep", editorId: idOf(state, A) });
    expect(editorKeys(kept)).toEqual(["src/a.ts"]);
    expect(reduceIde(kept, { type: "ideKeep", editorId: idOf(kept, A) })).toBe(kept);
    expect(reduceIde(kept, { type: "ideActivate", editorId: "e99" })).toBe(kept);
  });

  it("switches the side bar view and ignores the current or an unknown one", () => {
    const state = run({ type: "ideView", view: "search" });
    expect(state.view).toBe("search");
    expect(reduceIde(state, { type: "ideView", view: "search" })).toBe(state);
    expect(reduceIde(state, { type: "ideView", view: "nope" as IdeState["view"] })).toBe(state);
  });
});

describe("ideClose and ideDrop", () => {
  it("falls back to the most recently used editor, not the neighbour", () => {
    let state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B }, { type: "ideOpen", ref: C });
    state = reduceIde(state, { type: "ideActivate", editorId: idOf(state, A) });
    state = reduceIde(state, { type: "ideActivate", editorId: idOf(state, C) });
    state = reduceIde(state, { type: "ideClose", editorId: idOf(state, C) });
    expect(activeEditor(state)?.ref).toEqual(A);
  });

  it("keeps the last group open when it empties", () => {
    const state = run({ type: "ideOpen", ref: A });
    const closed = reduceIde(state, { type: "ideClose", editorId: idOf(state, A) });
    expect(closed.groups).toEqual([{ id: "g1", editors: [], activeEditorId: null, mru: [] }]);
  });

  it("closes an emptied group beside others and moves the active group to its neighbour", () => {
    const two: IdeState = {
      ...initialIde(),
      groups: [
        { id: "g1", editors: [{ id: "e2", ref: A, preview: false, position: {} }], activeEditorId: "e2", mru: ["e2"] },
        { id: "g3", editors: [{ id: "e4", ref: A, preview: false, position: {} }, { id: "e5", ref: B, preview: true, position: {} }], activeEditorId: "e5", mru: ["e5", "e4"] },
      ],
      activeGroupId: "g1",
      nextId: 6,
      closed: [],
    };
    expect(checkIdeInvariants(two)).toEqual([]);
    const closed = reduceIde(two, { type: "ideClose", editorId: "e2" });
    expect(closed.groups.map((group) => group.id)).toEqual(["g3"]);
    expect(closed.activeGroupId).toBe("g3");
    // The same file in two groups is allowed (a split); dropping it removes both.
    const dropped = reduceIde(two, { type: "ideDrop", match: (ref) => ref.key === A.key });
    expect(dropped.groups.map((group) => group.editors.map((editor) => editor.id))).toEqual([["e5"]]);
    expect(reduceIde(two, { type: "ideDrop", match: () => false })).toBe(two);
  });
});

describe("ideReopen", () => {
  it("reopens the editor closed last, permanent, at the position it was showing", () => {
    let state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B, preview: true, position: { anchor: "L7" } });
    state = reduceIde(state, { type: "ideClose", editorId: idOf(state, B) });
    expect(state.closed).toEqual([{ ref: B, position: { anchor: "L7" } }]);
    const reopened = reduceIde(state, { type: "ideReopen" });
    expect(checkIdeInvariants(reopened)).toEqual([]);
    expect(editorKeys(reopened)).toEqual(["src/a.ts", "src/b.ts"]);
    expect(activeEditor(reopened)?.position).toEqual({ anchor: "L7" });
    expect(reopened.closed).toEqual([]);
  });

  it("skips entries already open again, and does nothing with none left", () => {
    let state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B });
    state = reduceIde(state, { type: "ideClose", editorId: idOf(state, A) });
    state = reduceIde(state, { type: "ideClose", editorId: idOf(state, B) });
    state = reduceIde(state, { type: "ideOpen", ref: B });
    // B was closed last but is open again: A comes back, and the B entry is used up.
    const reopened = reduceIde(state, { type: "ideReopen" });
    expect(editorKeys(reopened)).toEqual(["src/b.ts", "src/a.ts"]);
    expect(reopened.closed).toEqual([]);
    expect(reduceIde(reopened, { type: "ideReopen" })).toBe(reopened);
  });

  it("forgets dropped resources and keeps at most CLOSED_MAX entries", () => {
    let state = initialIde();
    for (let i = 0; i < 25; i += 1) {
      state = reduceIde(state, { type: "ideOpen", ref: fileRef(`f${i}`) });
      state = reduceIde(state, { type: "ideClose", editorId: activeGroup(state).activeEditorId! });
    }
    expect(state.closed.map((entry) => entry.ref.key)).toEqual(Array.from({ length: 20 }, (_, i) => `f${i + 5}`));
    const dropped = reduceIde(state, { type: "ideDrop", match: (ref) => ref.key === "f24" });
    expect(dropped.closed.at(-1)?.ref.key).toBe("f23");
  });
});

describe("checkIdeInvariants", () => {
  it("reports each broken rule", () => {
    const broken: IdeState = {
      view: "explorer",
      groups: [{ id: "g1", editors: [{ id: "e2", ref: A, preview: true, position: {} }, { id: "e3", ref: A, preview: true, position: {} }], activeEditorId: null, mru: ["e2"] }],
      activeGroupId: "g9",
      nextId: 3,
      closed: Array.from({ length: 21 }, () => ({ ref: A, position: {} })),
      chat: { sessions: ["s1", "s1", ""], active: "s9", open: true },
      tether: { followed: "", pinned: null },
      // A worktree with no session to ask through, and stashed again under its own key.
      checkout: { key: "/wt/a", session: "", branch: "" },
      stash: [{ key: "/wt/a", layout: { groups: [{ id: "g1", editors: [], activeEditorId: null, mru: [] }], activeGroupId: "g1", closed: [] } }],
    };
    const errors = checkIdeInvariants(broken);
    for (const rule of ["IDE-2", "IDE-3", "IDE-4", "IDE-5", "IDE-6", "IDE-7", "IDE-8", "IDE-9"]) {
      expect(errors.some((error) => error.startsWith(rule)), rule).toBe(true);
    }
  });
});

describe("Agent panel conversations", () => {
  const chat = (state: IdeState) => [state.chat.sessions.join(","), state.chat.active];

  it("starts open on a new conversation with no tabs", () => {
    expect(chat(initialIde())).toEqual(["", ""]);
    expect(initialIde().chat.open).toBe(true);
  });

  it("closes and opens the panel without touching its conversations; showing a conversation opens it", () => {
    let state = run({ type: "chatOpen", sessionId: "a" }, { type: "chatPanel", open: false });
    expect([...chat(state), state.chat.open]).toEqual(["a", "a", false]);
    expect(reduceIde(state, { type: "chatPanel", open: false })).toBe(state);
    state = reduceIde(state, { type: "chatOpen", sessionId: "a" });
    expect([...chat(state), state.chat.open]).toEqual(["a", "a", true]);
    state = reduceIde(reduceIde(state, { type: "chatPanel", open: false }), { type: "chatOpen", sessionId: "" });
    expect([...chat(state), state.chat.open]).toEqual(["a", "", true]);
    // Closing a tab or dropping a session leaves a closed panel closed.
    state = reduceIde(reduceIde(state, { type: "chatPanel", open: false }), { type: "chatClose", sessionId: "a" });
    expect([...chat(state), state.chat.open]).toEqual(["", "", false]);
  });

  it("opens a session at the end and brings an open one forward without moving it", () => {
    let state = run({ type: "chatOpen", sessionId: "a" }, { type: "chatOpen", sessionId: "b" });
    expect(chat(state)).toEqual(["a,b", "b"]);
    state = reduceIde(state, { type: "chatOpen", sessionId: "a" });
    expect(chat(state)).toEqual(["a,b", "a"]);
    // A new conversation keeps the tabs; reopening the same state changes nothing.
    state = reduceIde(state, { type: "chatOpen", sessionId: "" });
    expect(chat(state)).toEqual(["a,b", ""]);
    expect(reduceIde(state, { type: "chatOpen", sessionId: "" })).toBe(state);
  });

  it("lets the first tab give way once CHAT_MAX are open", () => {
    const ids = Array.from({ length: CHAT_MAX + 1 }, (_, i) => `s${i}`);
    const state = run(...ids.map((sessionId): IdeAction => ({ type: "chatOpen", sessionId })));
    expect(state.chat.sessions).toEqual(ids.slice(1));
    expect(state.chat.active).toBe(`s${CHAT_MAX}`);
  });

  it("hands the front to the right neighbour, else the left, else a new conversation", () => {
    let state = run(
      { type: "chatOpen", sessionId: "a" },
      { type: "chatOpen", sessionId: "b" },
      { type: "chatOpen", sessionId: "c" },
      { type: "chatOpen", sessionId: "b" },
    );
    state = reduceIde(state, { type: "chatClose", sessionId: "b" });
    expect(chat(state)).toEqual(["a,c", "c"]);
    state = reduceIde(state, { type: "chatClose", sessionId: "c" });
    expect(chat(state)).toEqual(["a", "a"]);
    state = reduceIde(state, { type: "chatClose", sessionId: "a" });
    expect(chat(state)).toEqual(["", ""]);
    expect(reduceIde(state, { type: "chatClose", sessionId: "a" })).toBe(state);
  });

  it("drops gone sessions, moving the front past every dropped one", () => {
    let state = run(
      { type: "chatOpen", sessionId: "a" },
      { type: "chatOpen", sessionId: "b" },
      { type: "chatOpen", sessionId: "c" },
      { type: "chatOpen", sessionId: "d" },
      { type: "chatOpen", sessionId: "b" },
    );
    state = reduceIde(state, { type: "chatDrop", match: (id) => id === "b" || id === "c" });
    expect(chat(state)).toEqual(["a,d", "d"]);
    expect(checkIdeInvariants(state)).toEqual([]);
  });
});

describe("checkouts (module-3-ide/DESIGN.md §4.6)", () => {
  const wt = (name: string, branch = name): Checkout => ({ key: `/wt/${name}`, session: `s-${name}`, branch });
  const project: Checkout = { key: "", session: "", branch: "" };
  const files = (state: IdeState) => state.groups.flatMap((group) => group.editors.map((editor) => editor.ref.key));

  it("brings another checkout's editors forward and keeps the ones in front for when it comes back", () => {
    const onProject = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B, preview: true }, { type: "ideClose", editorId: "e2" });
    const onWorktree = reduceIde(onProject, { type: "ideCheckout", checkout: wt("a") });
    expect(checkIdeInvariants(onWorktree)).toEqual([]);
    // The worktree starts with one empty group, its own closed list and a fresh group id.
    expect(files(onWorktree)).toEqual([]);
    expect(onWorktree.closed).toEqual([]);
    expect(onProject.groups.map((group) => group.id)).not.toContain(onWorktree.activeGroupId);
    expect(onWorktree.stash.map((entry) => entry.key)).toEqual([""]);
    const edited = reduceIde(onWorktree, { type: "ideOpen", ref: C });
    const back = reduceIde(edited, { type: "ideCheckout", checkout: project });
    expect(checkIdeInvariants(back)).toEqual([]);
    // The project checkout's editors, preview, active group and closed list come back as they were.
    expect(back.groups).toEqual(onProject.groups);
    expect(back.activeGroupId).toBe(onProject.activeGroupId);
    expect(back.closed).toEqual(onProject.closed);
    expect(back.stash.map((entry) => entry.key)).toEqual(["/wt/a"]);
    const again = reduceIde(back, { type: "ideCheckout", checkout: wt("a") });
    expect(files(again)).toEqual([C.key]);
    expect(again.checkout).toEqual(wt("a"));
  });

  it("updates the same checkout's session and branch in place, and is a no-op for the same answer", () => {
    const state = run({ type: "ideCheckout", checkout: wt("a") }, { type: "ideOpen", ref: A });
    const renamed = reduceIde(state, { type: "ideCheckout", checkout: { ...wt("a"), session: "s-other", branch: "feat/x" } });
    expect(renamed.checkout).toEqual({ key: "/wt/a", session: "s-other", branch: "feat/x" });
    expect(renamed.groups).toBe(state.groups);
    expect(reduceIde(renamed, { type: "ideCheckout", checkout: { ...renamed.checkout } })).toBe(renamed);
  });

  it("does not stash a checkout with nothing to bring back", () => {
    const state = run({ type: "ideCheckout", checkout: wt("a") }, { type: "ideCheckout", checkout: wt("b") });
    expect(state.stash).toEqual([]);
  });

  it("keeps the STASH_MAX checkouts left most recently", () => {
    let state = initialIde();
    const names = Array.from({ length: STASH_MAX + 3 }, (_, i) => `c${i}`);
    for (const name of names) {
      state = reduceIde(state, { type: "ideCheckout", checkout: wt(name) });
      state = reduceIde(state, { type: "ideOpen", ref: fileRef(`${name}.ts`) });
      expect(checkIdeInvariants(state)).toEqual([]);
    }
    state = reduceIde(state, { type: "ideCheckout", checkout: project });
    expect(state.stash.map((entry) => entry.key)).toEqual(names.slice(-STASH_MAX).map((name) => `/wt/${name}`));
    expect(checkIdeInvariants(state)).toEqual([]);
  });

  it("drops a gone resource from every checkout's editors and closed lists", () => {
    let state = run({ type: "ideOpen", ref: A }, { type: "ideOpen", ref: B }, { type: "ideCheckout", checkout: wt("a") }, { type: "ideOpen", ref: A }, { type: "ideOpen", ref: C });
    state = reduceIde(state, { type: "ideClose", editorId: idOf(state, C) });
    const dropped = reduceIde(state, { type: "ideDrop", match: (ref) => ref.key === A.key || ref.key === C.key });
    expect(checkIdeInvariants(dropped)).toEqual([]);
    expect(files(dropped)).toEqual([]);
    expect(dropped.closed).toEqual([]);
    const stashed = dropped.stash[0].layout;
    expect(stashed.groups.flatMap((group) => group.editors.map((editor) => editor.ref.key))).toEqual([B.key]);
    expect(reduceIde(dropped, { type: "ideDrop", match: (ref) => ref.key === A.key })).toBe(dropped);
  });

  it("pins and unpins the tether without touching the editors", () => {
    const state = run({ type: "ideOpen", ref: A });
    const pinned = reduceIde(state, { type: "ideTether", pinned: "s-a" });
    expect(pinned.tether).toEqual({ followed: "", pinned: "s-a" });
    expect(pinned.groups).toBe(state.groups);
    expect(reduceIde(pinned, { type: "ideTether", pinned: "s-a" })).toBe(pinned);
    expect(reduceIde(pinned, { type: "ideTether", pinned: null }).tether.pinned).toBeNull();
    expect(reduceIde(pinned, { type: "ideTether", pinned: "" }).tether.pinned).toBe("");
  });
});
