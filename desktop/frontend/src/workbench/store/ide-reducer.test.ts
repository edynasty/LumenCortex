import { describe, expect, it } from "vitest";
import { activeEditor, activeGroup, checkIdeInvariants, initialIde, reduceIde } from "./ide-reducer";
import type { IdeAction, IdeState, ResourceRef } from "./types";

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
      view: "explorer",
      groups: [
        { id: "g1", editors: [{ id: "e2", ref: A, preview: false, position: {} }], activeEditorId: "e2", mru: ["e2"] },
        { id: "g3", editors: [{ id: "e4", ref: A, preview: false, position: {} }, { id: "e5", ref: B, preview: true, position: {} }], activeEditorId: "e5", mru: ["e5", "e4"] },
      ],
      activeGroupId: "g1",
      nextId: 6,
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

describe("checkIdeInvariants", () => {
  it("reports each broken rule", () => {
    const broken: IdeState = {
      view: "explorer",
      groups: [{ id: "g1", editors: [{ id: "e2", ref: A, preview: true, position: {} }, { id: "e3", ref: A, preview: true, position: {} }], activeEditorId: null, mru: ["e2"] }],
      activeGroupId: "g9",
      nextId: 3,
    };
    const errors = checkIdeInvariants(broken);
    for (const rule of ["IDE-2", "IDE-3", "IDE-4", "IDE-5", "IDE-6"]) {
      expect(errors.some((error) => error.startsWith(rule)), rule).toBe(true);
    }
  });
});
