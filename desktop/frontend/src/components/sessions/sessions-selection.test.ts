import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { SessionPhase } from "../../lib/session-phase";
import type { Session } from "../../types";
import {
  batchActions, batchNotice, batchTargets, extendByKey, NO_SELECTION, selectAll, selectionState, selectRange, toggleSelected,
  undoKind, visibleSelection, type SessionsSelection,
} from "./sessions-selection";
import type { SessionRowView } from "./session-row-view";

const en = copy.en;
const zh = copy["zh-CN"];
const ORDER = ["a", "b", "c", "d", "e"];
const sorted = (selection: SessionsSelection) => [...selection.ids].sort();

function row(id: string, phase: SessionPhase = "completed", ui: { pinned?: boolean; archived?: boolean } = {}): SessionRowView {
  const session: Session = {
    id,
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
    status: phase === "running" ? "running" : "completed",
    goal: `goal ${id}`,
    metadata: { ui },
  };
  return {
    id, session, title: id, phase, status: "", hint: "", situation: "", parent: "", children: "", agent: "", model: "",
    runtime: { kind: "local", label: "" }, time: "",
  };
}

describe("selection", () => {
  it("a ⇧-range from the anchor replaces the previous range, so going back shrinks it (Finder)", () => {
    let selection = toggleSelected(NO_SELECTION, "b");
    selection = selectRange(selection, ORDER, "d");
    expect(sorted(selection)).toEqual(["b", "c", "d"]);
    selection = selectRange(selection, ORDER, "c");
    expect(sorted(selection)).toEqual(["b", "c"]);
    // Backwards past the anchor.
    selection = selectRange(selection, ORDER, "a");
    expect(sorted(selection)).toEqual(["a", "b"]);
    expect(selection.anchor).toBe("b");
  });

  it("keeps what was ⌘-clicked before the anchor moved, and adds the new range to it", () => {
    let selection = toggleSelected(NO_SELECTION, "a");
    selection = toggleSelected(selection, "d");
    selection = selectRange(selection, ORDER, "e");
    expect(sorted(selection)).toEqual(["a", "d", "e"]);
  });

  it("without an anchor, a ⇧-click is a toggle; a ⇧-arrow starts from the row the keyboard was on", () => {
    expect(sorted(selectRange(NO_SELECTION, ORDER, "c"))).toEqual(["c"]);
    const fromKeyboard = extendByKey(NO_SELECTION, ORDER, "b", "c");
    expect(sorted(fromKeyboard)).toEqual(["b", "c"]);
    expect(fromKeyboard.anchor).toBe("b");
  });

  it("a ⇧-arrow from a row other than where the last change ended anchors there and keeps the rest", () => {
    let selection = toggleSelected(NO_SELECTION, "e");
    selection = extendByKey(selection, ORDER, "a", "b");
    expect(sorted(selection)).toEqual(["a", "b", "e"]);
    selection = extendByKey(selection, ORDER, "b", "c");
    expect(sorted(selection)).toEqual(["a", "b", "c", "e"]);
    selection = extendByKey(selection, ORDER, "c", "b");
    expect(sorted(selection)).toEqual(["a", "b", "e"]);
  });

  it("an anchor the current rows no longer show (search, folder) does not reach across them", () => {
    const selection = toggleSelected(NO_SELECTION, "z");
    expect(sorted(selectRange(selection, ORDER, "c"))).toEqual(["c", "z"]);
  });

  it("counts and acts on the selected rows the folder and search show, in their order", () => {
    const selection = selectAll(["e", "a", "x"]);
    expect(visibleSelection(selection, ORDER.map((id) => ({ id }))).map((item) => item.id)).toEqual(["a", "e"]);
    expect(selectionState(0, 5)).toBe("none");
    expect(selectionState(2, 5)).toBe("some");
    expect(selectionState(5, 5)).toBe("all");
  });
});

describe("batch actions", () => {
  it("offers Pin until every selected session is pinned, then Unpin; the archive offers Restore only", () => {
    expect(batchActions([row("a", "completed", { pinned: true }), row("b")], "all")).toEqual(["pin", "archive"]);
    expect(batchActions([row("a", "completed", { pinned: true })], "completed")).toEqual(["unpin", "archive"]);
    expect(batchActions([row("a", "completed", { archived: true })], "archived")).toEqual(["unarchive"]);
  });

  it("archiving skips a session this process runs, not one running elsewhere (Core decides that one)", () => {
    const rows = [row("a"), row("b", "running"), row("c", "elsewhere"), row("d", "gate")];
    expect(batchTargets("archive", rows)).toEqual({ targets: ["a", "c", "d"], skipped: ["b"] });
  });

  it("Pin and Unpin send only the sessions they change", () => {
    const rows = [row("a", "completed", { pinned: true }), row("b"), row("c", "running")];
    expect(batchTargets("pin", rows)).toEqual({ targets: ["b", "c"], skipped: [] });
    expect(batchTargets("unpin", rows)).toEqual({ targets: ["a"], skipped: [] });
  });

  it("Archive and Restore undo each other; Pin's undo is the bar's opposite button", () => {
    expect(undoKind("archive")).toBe("unarchive");
    expect(undoKind("unarchive")).toBe("archive");
    expect(undoKind("pin")).toBeNull();
    expect(undoKind("unpin")).toBeNull();
  });
});

describe("batch notice", () => {
  it("says what was archived and what was skipped because it runs here (AC-A-07)", () => {
    const result = { done: ["a", "c", "d", "e"], failed: [] };
    expect(batchNotice("archive", result, 1, zh)).toBe("已归档 4 项，跳过 1 项运行中的会话");
    expect(batchNotice("archive", result, 1, en)).toBe("Archived 4 sessions, skipped 1 running session");
    expect(batchNotice("archive", { done: ["a"], failed: [] }, 0, en)).toBe("Archived 1 session");
  });

  it("names Core's refusal with its first reason, and says when there were others", () => {
    const one = { done: ["a"], failed: [{ id: "b", error: "session is busy" }] };
    expect(batchNotice("archive", one, 0, zh)).toBe("已归档 1 项；1 项未能归档：session is busy");
    const two = { done: [], failed: [{ id: "b", error: "busy" }, { id: "c", error: "gone" }] };
    expect(batchNotice("archive", two, 0, en)).toBe("Nothing archived; 2 could not be archived: busy (and other reasons)");
  });

  it("after an Undo reads 'restored' or 'archived again', not the action's own words", () => {
    expect(batchNotice("unarchive", { done: ["a", "b"], failed: [] }, 0, zh, true)).toBe("已恢复 2 项");
    expect(batchNotice("archive", { done: ["a", "b", "c"], failed: [] }, 0, zh, true)).toBe("已重新归档 3 项");
    expect(batchNotice("archive", { done: ["a"], failed: [] }, 0, en, true)).toBe("Archived 1 session again");
    expect(batchNotice("pin", { done: ["a", "b"], failed: [] }, 0, zh)).toBe("已固定 2 项");
  });
});
