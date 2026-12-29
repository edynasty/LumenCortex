import { describe, expect, it } from "vitest";
import type { Session } from "../types";
import { byPosition, listThreads, moveProject, projectMark, projectNames, settleOrder, settlePositions, shortList, standsOut, type ListedThread } from "./projects";

const at = (minute: number) => new Date(Date.UTC(2026, 0, 1, 0, minute)).toISOString();
const row = (id: string, minute: number, more: Partial<Session> = {}): Session =>
  ({ id, goal: id, createdAt: at(minute), updatedAt: at(minute), status: "completed", ...more });
const list = (sessions: Session[], active: string[] = [], more: { unseen?: string[]; doing?: Record<string, { tool: string }> } = {}) =>
  listThreads("/p", { sessions, activeRunIds: new Set(active), ...more });
const ids = (threads: readonly ListedThread[]) => threads.map((thread) => thread.session.id);

describe("projects in the sidebar", () => {
  it("puts a new project first and never moves one that is opened again", () => {
    const order = settleOrder(["/a", "/b", "/c"], ["/c", "/new", "/a", "/b"]);
    expect(order).toEqual(["/new", "/a", "/b", "/c"]);
    expect(settleOrder(order, ["/b", "/new", "/a"])).toEqual(["/new", "/a", "/b"]);
  });

  it("moves a project before another, or to the end", () => {
    expect(moveProject(["/a", "/b", "/c"], "/c", "/a")).toEqual(["/c", "/a", "/b"]);
    expect(moveProject(["/a", "/b", "/c"], "/a", undefined)).toEqual(["/b", "/c", "/a"]);
    expect(moveProject(["/a", "/b", "/c"], "/b", "/b")).toEqual(["/a", "/b", "/c"]);
  });

  it("tells projects of the same name apart by the folder they lie in", () => {
    const names = projectNames(["/work/api", "/home/api", "/work/web"]);
    expect([...names.values()]).toEqual([{ name: "api", within: "work" }, { name: "api", within: "home" }, { name: "web" }]);
  });
});

describe("threads of a project", () => {
  it("leaves out archived threads, and children that need nobody", () => {
    const threads = list([
      row("a", 1), row("old", 2, { archived: true }),
      row("child", 3, { parentSessionId: "a" }), row("stuck", 4, { parentSessionId: "a", status: "waiting_gate" }),
    ]);
    expect(ids(threads)).toEqual(["a", "stuck"]);
    expect(threads[1].parent).toBe("a");
  });

  it("names a step only while this process runs the thread", () => {
    const doing = { a: { tool: "shell" }, b: { tool: "shell" } };
    const threads = list([row("a", 1, { status: "running" }), row("b", 2)], ["a"], { doing });
    expect(threads.map((thread) => thread.step?.tool)).toEqual(["shell", undefined]);
  });

  it("holds a running thread's place while its run writes, and moves it when the run starts or ends", () => {
    const order = (positions: ReturnType<typeof settlePositions>, threads: ListedThread[]) => ids([...threads].sort(byPosition(positions)));
    const idle = list([row("a", 1), row("b", 5)]);
    let positions = settlePositions(new Map(), idle);
    expect(order(positions, idle)).toEqual(["b", "a"]);
    // The user writes in the older thread: it comes first.
    const started = list([row("a", 6, { status: "running" }), row("b", 5)], ["a"]);
    positions = settlePositions(positions, started);
    expect(order(positions, started)).toEqual(["a", "b"]);
    // The other one starts later, then both keep writing.
    const both = list([row("a", 9, { status: "running" }), row("b", 8, { status: "running" })], ["a", "b"]);
    positions = settlePositions(positions, both);
    expect(order(positions, both)).toEqual(["b", "a"]);
    const later = list([row("a", 20, { status: "running" }), row("b", 12, { status: "running" })], ["a", "b"]);
    positions = settlePositions(positions, later);
    expect(order(positions, later)).toEqual(["b", "a"]);
    const ended = list([row("a", 21), row("b", 12, { status: "running" })], ["b"]);
    positions = settlePositions(positions, ended);
    expect(order(positions, ended)).toEqual(["a", "b"]);
  });

  it("keeps what matters on the short list, in its place", () => {
    const threads = list([row("1", 9), row("2", 8), row("3", 7), row("4", 6, { status: "waiting_gate" }), row("5", 5), row("6", 4)], [], { unseen: ["6"] });
    const { shown, hidden } = shortList(threads, 2, standsOut);
    expect(ids(shown)).toEqual(["1", "2", "4", "6"]);
    expect(hidden).toBe(2);
  });

  it("says the most urgent thing about a folded project, and nothing about an old failure", () => {
    const failed = row("f", 1, { status: "failed" });
    expect(projectMark(list([failed]))).toBeUndefined();
    expect(projectMark(list([failed], [], { unseen: ["f"] }))).toBe("failed");
    expect(projectMark(list([row("r", 2, { status: "running" }), row("d", 3)], ["r"], { unseen: ["d"] }))).toBe("running");
    expect(projectMark(list([row("g", 2, { status: "waiting_gate" }), row("r", 2, { status: "running" })], ["r"]))).toBe("gate");
  });
});
