import { describe, expect, it } from "vitest";
import { buildSidebarGroups } from "./presentation-model";
import type { Session } from "../types";

const labels = {
  active: "Active",
  created: "Created",
  completed: "Completed",
  interrupted: "Interrupted",
  failed: "Failed",
  waiting: "Waiting",
  runningElsewhere: "Running elsewhere",
  unknown: "Unknown",
  runningThreads: "Running",
  attentionThreads: "Attention",
  pinnedThreads: "Pinned",
  recentThreads: "Recent",
  archivedThreads: "Archived",
  sessionsInParent: (title: string) => `In ${title}`,
};

function session(id: string, status: string, row?: Partial<Session>): Session {
  return {
    id,
    createdAt: "2026-09-22T03:00:00Z",
    updatedAt: "2026-09-22T03:00:00Z",
    status,
    goal: id,
    runtime: { kind: "local" },
    ...row,
  };
}

describe("presentation model", () => {
  it("groups top-level threads by runtime attention and UI metadata", () => {
    const sessions = [
      session("active", "running"),
      session("orphan-running", "running"),
      session("waiting", "waiting_gate"),
      session("failed", "failed"),
      { ...session("stale-error", "completed"), cause: { kind: "storage" } },
      session("interrupted", "interrupted"),
      session("pinned", "completed", { pinned: true, title: "Pinned title" }),
      session("recent", "completed"),
      session("archived", "completed", { archived: true }),
      session("child", "running", { parentSessionId: "active" }),
    ];

    const groups = buildSidebarGroups({
      sessions,
      activeRunIds: new Set(["active"]),
      workspace: "/repo",
      labels,
    });

    expect(groups.map((group) => [group.key, group.sessions.map((item) => item.session.id)])).toEqual([
      // The threads that need the user lead the list (Lumen Glass sidebar order).
      ["attention", ["waiting", "failed", "interrupted"]],
      ["running", ["active", "orphan-running"]],
      ["pinned", ["pinned"]],
      ["recent", ["stale-error", "recent"]],
      ["archived", ["archived"]],
    ]);

    const [running, elsewhere] = groups[1].sessions;
    expect(running.statusLabel).toBe("Active");
    // Durably running but not run by this process: shown as such, never rewritten as interrupted.
    expect(elsewhere).toMatchObject({ statusLabel: "Running elsewhere", attentionTone: undefined, active: false });
    const attention = groups[0].sessions;
    expect(attention[0]).toMatchObject({ statusLabel: "Waiting", attentionTone: "warning" });
    expect(attention[1]).toMatchObject({ statusLabel: "Failed", attentionTone: "danger" });
    expect(attention[2]).toMatchObject({ statusLabel: "Interrupted", attentionTone: "danger" });
    // error_json presence does not decide the label: a completed session stays Completed.
    expect(groups[3].sessions[0]).toMatchObject({ statusLabel: "Completed", attentionTone: undefined });
    expect(groups[2].sessions[0].title).toBe("Pinned title");
  });

  it("lists a child session at the top only while it needs you, with its parent's name", () => {
    const sessions = [
      session("parent", "running", { title: "Parent task" }),
      session("gated-child", "waiting_gate", { parentSessionId: "parent" }),
      session("failed-child", "failed", { parentSessionId: "parent" }),
      session("running-child", "running", { parentSessionId: "parent" }),
      session("done-child", "completed", { parentSessionId: "parent" }),
      session("orphan-child", "interrupted", { parentSessionId: "gone" }),
      session("archived-child", "failed", { parentSessionId: "parent", archived: true }),
    ];

    const groups = buildSidebarGroups({ sessions, activeRunIds: new Set(["parent", "running-child"]), workspace: "/repo", labels });

    // The Focus Pulse counts the attention group, so a subagent stopped at a gate reaches it too.
    expect(groups.map((group) => [group.key, group.sessions.map((item) => item.session.id)])).toEqual([
      ["attention", ["gated-child", "failed-child", "orphan-child"]],
      ["running", ["parent"]],
      ["archived", ["archived-child"]],
    ]);
    expect(groups[0].sessions.map((item) => item.parent)).toEqual(["In Parent task", "In Parent task", undefined]);
    expect(groups[1].sessions[0].parent).toBeUndefined();
  });

  it("files an archived child in the archived group, like the All Sessions archive", () => {
    // The sidebar and All Sessions share the filing rule (DESIGN §2): an archived child keeps its own
    // group instead of disappearing from every group.
    const groups = buildSidebarGroups({
      sessions: [
        session("active", "running"),
        session("child", "completed", { parentSessionId: "active", archived: true }),
      ],
      activeRunIds: new Set(["active"]),
      workspace: "/repo",
      labels,
    });
    expect(groups.map((group) => [group.key, group.sessions.map((item) => item.session.id)])).toEqual([
      ["running", ["active"]],
      ["archived", ["child"]],
    ]);
  });
});
