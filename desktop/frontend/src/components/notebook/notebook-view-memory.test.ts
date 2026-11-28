import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  MAX_SESSIONS,
  clearNotebookViewMemory,
  onNotebookDraftSettled,
  recallNotebookView,
  rememberNotebookView,
  settleNotebookDraft,
} from "./notebook-view-memory";

beforeEach(() => clearNotebookViewMemory());

describe("notebook view memory", () => {
  it("remembers the notebook and its unsaved text per session", () => {
    rememberNotebookView("s1", { notebookId: "nb-1", drafts: { c1: "typed" } });
    rememberNotebookView("s2", { notebookId: "nb-2", drafts: {} });
    expect(recallNotebookView("s1")).toEqual({ notebookId: "nb-1", drafts: { c1: "typed" } });
    expect(recallNotebookView("s2")).toEqual({ notebookId: "nb-2", drafts: {} });
    expect(recallNotebookView("s3")).toBeUndefined();
  });

  it("keeps a copy of the drafts it is given", () => {
    const drafts = { c1: "typed" };
    rememberNotebookView("s1", { notebookId: "nb-1", drafts });
    drafts.c1 = "changed afterwards";
    expect(recallNotebookView("s1")?.drafts).toEqual({ c1: "typed" });
  });

  // DESIGN §15.4: the most recently left 32 sessions; evicting prefers one with no unsaved text.
  it("drops the oldest session without unsaved text before any session that holds some", () => {
    for (let index = 0; index < MAX_SESSIONS; index += 1) {
      rememberNotebookView(`s${index}`, { notebookId: "nb", drafts: index === 0 ? { c1: "typed" } : {} });
    }
    rememberNotebookView("newest", { notebookId: "nb-newest", drafts: {} });
    expect(recallNotebookView("newest")?.notebookId).toBe("nb-newest");
    // The oldest holds the only unsaved text, so the next-oldest without any goes instead.
    expect(recallNotebookView("s0")?.drafts).toEqual({ c1: "typed" });
    expect(recallNotebookView("s1")).toBeUndefined();
  });

  // The entry just stored is the session the user is on; the bound makes room for it, never for an
  // older one. Losing it lost the open notebook and the text of the session being left.
  it("keeps the session just left when every older entry holds unsaved text", () => {
    for (let index = 0; index < MAX_SESSIONS; index += 1) {
      rememberNotebookView(`s${index}`, { notebookId: "nb", drafts: { c1: "typed" } });
    }
    rememberNotebookView("newest", { notebookId: "nb-newest", drafts: {} });
    expect(recallNotebookView("newest")).toEqual({ notebookId: "nb-newest", drafts: {} });
    expect(recallNotebookView("s0")).toBeUndefined();
  });

  it("settles only the text that was actually saved", () => {
    rememberNotebookView("s1", { notebookId: "nb-1", drafts: { c1: "typed", c2: "other" } });
    settleNotebookDraft("s1", "nb-1", "c1", "typed");
    expect(recallNotebookView("s1")?.drafts).toEqual({ c2: "other" });
  });

  it("leaves alone a draft another writer's save did not write", () => {
    rememberNotebookView("s1", { notebookId: "nb-1", drafts: { c1: "typed later" } });
    // A save of the text before the last keystroke: the newer draft must stay.
    settleNotebookDraft("s1", "nb-1", "c1", "typed");
    expect(recallNotebookView("s1")?.drafts).toEqual({ c1: "typed later" });
  });

  it("does not settle a draft of another notebook or another session", () => {
    rememberNotebookView("s1", { notebookId: "nb-1", drafts: { c1: "typed" } });
    settleNotebookDraft("s1", "nb-2", "c1", "typed");
    settleNotebookDraft("s2", "nb-1", "c1", "typed");
    expect(recallNotebookView("s1")?.drafts).toEqual({ c1: "typed" });
  });

  // A save that finishes after its own view unmounted must reach the view that replaced it.
  it("tells whoever is watching when Core accepts a cell's text", () => {
    const heard = vi.fn();
    const stop = onNotebookDraftSettled(heard);
    rememberNotebookView("s1", { notebookId: "nb-1", drafts: { c1: "typed" } });
    settleNotebookDraft("s1", "nb-1", "c1", "typed");
    expect(heard).toHaveBeenCalledWith({ sessionId: "s1", notebookId: "nb-1", cellId: "c1", source: "typed" });
    // Also when the memory no longer holds it: the view on screen may have loaded it before the save.
    heard.mockClear();
    settleNotebookDraft("s1", "nb-1", "c1", "typed");
    expect(heard).toHaveBeenCalledTimes(1);
    stop();
    heard.mockClear();
    settleNotebookDraft("s1", "nb-1", "c1", "typed");
    expect(heard).not.toHaveBeenCalled();
  });
});
