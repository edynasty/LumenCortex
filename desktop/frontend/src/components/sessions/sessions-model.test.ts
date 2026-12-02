import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import {
  boardColumns, firstLine, folderCounts, homeSections, HOME_NEEDS_YOU_ROWS, LIVE_WINDOW, mergeSessions, needsYouEntries,
  sessionEntries, situation, sortEntries, visibleEntries,
} from "./sessions-model";

const labels = copy.en;

function session(id: string, overrides: Partial<Session> = {}): Session {
  return {
    id,
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
    status: "completed",
    goal: `goal ${id}`,
    ...overrides,
  };
}

const at = (minute: number) => new Date(Date.UTC(2026, 10, 1, 0, minute)).toISOString();
const ids = (sessions: readonly Session[]) => sessions.map((item) => item.id);

describe("mergeSessions", () => {
  it("keeps one copy per id, the newer one, newest first", () => {
    const fetched = [session("a", { updatedAt: at(5), status: "running" }), session("b", { updatedAt: at(3) }), session("a", { updatedAt: at(4) })];
    const live = [session("a", { updatedAt: at(9), status: "completed" })];
    const merged = mergeSessions(fetched, live, new Set(["a"]));
    expect(ids(merged)).toEqual(["a", "b"]);
    expect(merged[0].status).toBe("completed");
  });

  it("keeps the live copy on a tie and a newer read copy over a stale live one", () => {
    const tie = mergeSessions([session("a", { updatedAt: at(5), status: "running" })], [session("a", { updatedAt: at(5), status: "failed" })], new Set(["a"]));
    expect(tie[0].status).toBe("failed");
    const stale = mergeSessions([session("a", { updatedAt: at(6), status: "completed" })], [session("a", { updatedAt: at(5), status: "running" })], new Set(["a"]));
    expect(stale[0].status).toBe("completed");
  });

  it("drops a read session that left a window with room: it was deleted", () => {
    const merged = mergeSessions([session("a", { updatedAt: at(5) }), session("b", { updatedAt: at(4) })], [session("b", { updatedAt: at(4) })], new Set(["a", "b"]));
    expect(ids(merged)).toEqual(["b"]);
  });

  it("keeps a read session the window never held: another process created it", () => {
    const merged = mergeSessions([session("new", { updatedAt: at(8) })], [session("b", { updatedAt: at(4) })], new Set(["b"]));
    expect(ids(merged)).toEqual(["new", "b"]);
  });

  it("in a full window, drops only what is newer than its oldest; older ones were pushed out, not deleted", () => {
    const live = Array.from({ length: LIVE_WINDOW }, (_, index) => session(`live${index}`, { updatedAt: at(100 + index) }));
    const fetched = [session("gone", { updatedAt: at(150) }), session("aged", { updatedAt: at(50) })];
    const merged = mergeSessions(fetched, live, new Set(["gone", "aged", ...ids(live)]));
    expect(ids(merged)).toContain("aged");
    expect(ids(merged)).not.toContain("gone");
    expect(merged).toHaveLength(LIVE_WINDOW + 1);
  });

  // HB-D13: the Host ended the live page short of its row count (its encoding budget) and said it has more.
  it("in a short window Core says is incomplete, keeps a session older than its oldest", () => {
    const live = Array.from({ length: 40 }, (_, index) => session(`live${index}`, { updatedAt: at(100 + index) }));
    const fetched = [session("older", { updatedAt: at(60) }), session("gone", { updatedAt: at(120) })];
    const seen = new Set(["older", "gone", ...ids(live)]);
    const merged = mergeSessions(fetched, live, seen, true);
    expect(ids(merged)).toContain("older");
    expect(ids(merged)).not.toContain("gone");
    // A complete short window still says an earlier-seen session that left it was deleted.
    expect(ids(mergeSessions(fetched, live, seen, false))).not.toContain("older");
  });
});

describe("folders", () => {
  const sessions = [
    session("run", { status: "running" }),
    session("gate", { status: "waiting_gate" }),
    session("fail", { status: "failed" }),
    session("new", { status: "created" }),
    session("done", { status: "completed" }),
    session("old", { status: "completed", archived: true }),
    session("child", { status: "completed", parentSessionId: "run", childMode: "subagent" }),
    session("stuck-child", { status: "waiting_gate", parentSessionId: "done", childMode: "execution" }),
  ];
  const entries = sessionEntries(sessions, new Set(["run"]));

  it("counts each folder; children only where they need you; archived only in the archive", () => {
    // All holds the five top-level unarchived sessions: the two children are under their parents, and the
    // one that needs you is in Needs you instead (DESIGN §2).
    expect(folderCounts(entries)).toEqual({ all: 5, attention: 3, running: 1, created: 1, completed: 1, unknown: 0, archived: 1 });
  });

  it("counts a parent's children, listed or not", () => {
    const byId = new Map(entries.map((entry) => [entry.session.id, entry]));
    expect(byId.get("run")?.children).toBe(1);
    expect(byId.get("done")?.children).toBe(1);
    expect(byId.get("stuck-child")?.parentId).toBe("done");
  });

  it("filters by title or goal, ignoring case", () => {
    const titled = sessionEntries([session("a", { goal: "Fix the Parser" }), session("b", { goal: "x", title: "Parser docs" }), session("c")], new Set());
    expect(visibleEntries(titled, "all", "PARSER", "title", "en").map((entry) => entry.session.id)).toEqual(["a", "b"]);
    expect(visibleEntries(titled, "all", "  ", "title", "en")).toHaveLength(3);
  });

  it("files an archived child in the archive, not nowhere", () => {
    // DESIGN §2: archiving is filing, not a status; an archived session keeps its phase and shows only in
    // the archive. The child rule must not overrule that, or the child is in no folder at all.
    const archivedChild = sessionEntries([
      session("parent", { status: "running" }),
      session("child", { parentSessionId: "parent", childMode: "subagent", archived: true }),
    ], new Set(["parent"]));
    expect(visibleEntries(archivedChild, "archived", "", "updated", "en").map((entry) => entry.session.id)).toEqual(["child"]);
    expect(folderCounts(archivedChild).archived).toBe(1);
  });

  it("keeps a child that needs you in Needs you and out of All", () => {
    const stuck = sessionEntries([session("parent", { status: "running" }), session("child", { status: "waiting_gate", parentSessionId: "parent" })], new Set(["parent"]));
    expect(visibleEntries(stuck, "attention", "", "updated", "en").map((entry) => entry.session.id)).toEqual(["child"]);
    expect(visibleEntries(stuck, "all", "", "updated", "en").map((entry) => entry.session.id)).toEqual(["parent"]);
  });

  it("puts every column on the board for All and the archive, one for a phase folder", () => {
    expect(boardColumns("all")).toEqual(["attention", "running", "created", "completed", "unknown"]);
    expect(boardColumns("archived")).toEqual(["attention", "running", "created", "completed", "unknown"]);
    expect(boardColumns("created")).toEqual(["created"]);
  });

  it("files a status this build does not know as unknown, not as ended (HB-UNK-01)", () => {
    const mixed = sessionEntries([session("new", { status: "paused_v2", final: "half done" }), session("old", { status: "completed" })], new Set());
    expect(folderCounts(mixed)).toMatchObject({ all: 2, completed: 1, unknown: 1 });
    expect(visibleEntries(mixed, "completed", "", "updated", "en").map((entry) => entry.session.id)).toEqual(["old"]);
    expect(visibleEntries(mixed, "unknown", "", "updated", "en").map((entry) => entry.session.id)).toEqual(["new"]);
    // An ended session's line is its final answer; an unknown one is not said to have ended.
    const unknown = mixed.find((entry) => entry.session.id === "new");
    expect(unknown?.folder).toBe("unknown");
    if (unknown) expect(situation(unknown, labels)).toBe("");
  });
});

describe("homeSections", () => {
  const entryIds = (entries: readonly { session: Session }[]) => entries.map((entry) => entry.session.id);

  it("splits what needs you from what to continue, top-level only, nothing archived", () => {
    const entries = sessionEntries([
      session("run", { status: "running", updatedAt: at(9) }),
      session("gate", { status: "waiting_gate", updatedAt: at(2) }),
      session("fail", { status: "failed", updatedAt: at(5) }),
      session("new", { status: "created", updatedAt: at(7) }),
      session("done", { status: "completed", updatedAt: at(8) }),
      session("old", { status: "failed", updatedAt: at(10), archived: true }),
      session("child", { status: "running", updatedAt: at(11), parentSessionId: "run" }),
      session("stuck-child", { status: "waiting_gate", updatedAt: at(6), parentSessionId: "done" }),
    ], new Set(["run", "child"]));
    const home = homeSections(entries);
    // The "Needs you" folder's rows in the inbox's order (CP-F12): waiting for approval before failed,
    // newest first within one, so home and the Focus Pulse's inbox put the same session first.
    expect(entryIds(home.needsYou)).toEqual(["stuck-child", "gate", "fail"]);
    expect(entryIds(home.needsYou)).toEqual(entryIds(needsYouEntries(entries)));
    expect(new Set(entryIds(home.needsYou))).toEqual(new Set(entryIds(visibleEntries(entries, "attention", "", "updated", "en"))));
    expect(home.needsYouCount).toBe(3);
    expect(entryIds(home.resume)).toEqual(["run", "done", "new"]);
  });

  it("caps each section but counts every session that needs you", () => {
    const entries = sessionEntries([
      ...Array.from({ length: 5 }, (_, i) => session(`gate-${i}`, { status: "waiting_gate", updatedAt: at(i) })),
      ...Array.from({ length: 6 }, (_, i) => session(`done-${i}`, { updatedAt: at(10 + i) })),
    ], new Set());
    const home = homeSections(entries);
    expect(home.needsYou).toHaveLength(HOME_NEEDS_YOU_ROWS);
    expect(entryIds(home.needsYou)).toEqual(["gate-4", "gate-3", "gate-2"]);
    expect(home.needsYouCount).toBe(5);
    expect(entryIds(home.resume)).toEqual(["done-5", "done-4", "done-3", "done-2"]);
  });

  it("is empty for a project with no sessions, or only archived ones", () => {
    expect(homeSections([])).toEqual({ needsYou: [], needsYouCount: 0, resume: [] });
    const archived = sessionEntries([session("a", { archived: true })], new Set());
    expect(homeSections(archived)).toEqual({ needsYou: [], needsYouCount: 0, resume: [] });
  });
});

describe("sortEntries", () => {
  const entries = sessionEntries([
    session("b", { goal: "beta", createdAt: at(1), updatedAt: at(9) }),
    session("a", { goal: "Alpha 10", createdAt: at(3), updatedAt: at(2) }),
    session("c", { goal: "alpha 9", createdAt: at(2), updatedAt: at(5) }),
  ], new Set());
  const order = (sort: "updated" | "created" | "title") => sortEntries(entries, sort, "en").map((entry) => entry.session.id);

  it("orders by last activity or creation, newest first", () => {
    expect(order("updated")).toEqual(["b", "c", "a"]);
    expect(order("created")).toEqual(["a", "c", "b"]);
  });

  it("orders titles A to Z, ignoring case, with numbers in numeric order", () => {
    expect(order("title")).toEqual(["c", "a", "b"]);
  });
});

describe("situation", () => {
  const one = (overrides: Partial<Session>, active = false) => situation(sessionEntries([session("s", overrides)], new Set(active ? ["s"] : []))[0], labels);

  it("says why a session stopped by the kind the Host row carries (no error text, DT04-CR-01)", () => {
    expect(one({ status: "failed", cause: { kind: "provider:capacity" } })).toBe(labels.kindProviderCapacity);
    // A kind this build does not know is shown as stored.
    expect(one({ status: "interrupted", cause: { kind: "brand_new" } })).toBe("brand_new");
  });

  it("starts a finished session's final answer, without Markdown", () => {
    expect(one({ status: "completed", final: "## Done\n\nmore" })).toBe("Done");
    expect(one({ status: "completed", final: "**Fixed** the [parser](src/p.ts) `bug`" })).toBe("Fixed the parser bug");
  });

  it("gives a session not started its goal, unless the goal is the title", () => {
    expect(one({ status: "created", goal: "Write docs" })).toBe("");
    expect(one({ status: "created", goal: "Write docs\nfor the API", title: "Docs" })).toBe("Write docs");
  });

  it("adds nothing to a running session", () => {
    expect(one({ status: "running", final: "partial" }, true)).toBe("");
    expect(one({ status: "running", final: "partial" })).toBe("");
  });
});

describe("firstLine", () => {
  it("skips blank lines and list, quote and heading marks", () => {
    expect(firstLine("\n\n> - 1. **item**")).toBe("item");
    expect(firstLine(undefined)).toBe("");
  });
});
