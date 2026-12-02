import { describe, expect, it } from "vitest";
import type { Message, StopOutcome, SubagentNode, TaskResult, ThreadTask } from "../types";
import { copy } from "./i18n/app-copy";
import { latestTaskResults, runningNodes, stopOutcomeNotice, taskPhase, taskResultOf, tasksInOrder, verification } from "./execution-tasks";

const header = "[runtime] An execution task of this thread reached a terminal state. This reports its recorded state; it is not a user message.";

function node(over: Partial<SubagentNode>): SubagentNode {
  return {
    sessionId: "c1",
    kind: "execution",
    goal: "g",
    status: "running",
    active: false,
    createdAt: "",
    updatedAt: "",
    runtime: { kind: "worktree" } as SubagentNode["runtime"],
    ...over,
  };
}

function resultRow(seq: number, result: Partial<TaskResult>): Message {
  return {
    sessionId: "p",
    seq,
    role: "user",
    json: { role: "user", origin: "task_result", content: header + "\n" + JSON.stringify({ sessionId: "c1", objective: "o", status: "completed", checks: [], ...result }) },
  };
}

const started: ThreadTask = { id: "t1", objective: "o", state: "started", sessionId: "c1" };

describe("taskPhase", () => {
  it("keeps a proposal a proposal until Core reports it started", () => {
    expect(taskPhase({ id: "t1", objective: "o", state: "proposed" }, undefined)).toBe("proposed");
    // A child that exists does not make a proposal running: Task State says what was started.
    expect(taskPhase({ id: "t1", objective: "o", state: "proposed" }, node({ active: true }))).toBe("proposed");
  });

  it("separates each run status; a completed run is only finished", () => {
    expect(taskPhase(started, node({ active: true }))).toBe("running");
    expect(taskPhase(started, node({ status: "running" }))).toBe("running_elsewhere");
    expect(taskPhase(started, node({ status: "waiting_gate" }))).toBe("waiting_gate");
    expect(taskPhase(started, node({ status: "interrupted" }))).toBe("interrupted");
    expect(taskPhase(started, node({ status: "failed" }))).toBe("failed");
    expect(taskPhase(started, node({ status: "completed" }))).toBe("finished");
    expect(taskPhase(started, undefined)).toBe("unknown");
  });
});

describe("runningNodes", () => {
  it("separates runs this process can stop from runs held elsewhere, through the whole tree", () => {
    const tree = [
      node({ sessionId: "a", active: true, children: [node({ sessionId: "a1", status: "running" })] }),
      node({ sessionId: "b", status: "completed" }),
    ];
    const { here, elsewhere } = runningNodes(tree);
    expect(here.map((n) => n.sessionId)).toEqual(["a"]);
    expect(elsewhere.map((n) => n.sessionId)).toEqual(["a1"]);
  });
});

describe("tasksInOrder", () => {
  const task = (id: string, sessionId?: string): ThreadTask =>
    sessionId ? { id, objective: id, state: "started", sessionId } : { id, objective: id, state: "proposed" };

  it("puts the tasks whose child needs you first, each group newest first", () => {
    // Task State lists oldest first.
    const tasks = [task("gate-old", "g1"), task("done", "d"), task("failed", "f"), task("running", "r"), task("idea"), task("gate-new", "g2")];
    const nodes = [
      node({ sessionId: "g1", status: "waiting_gate" }),
      node({ sessionId: "d", status: "completed" }),
      // A child nested under another child is found too.
      node({ sessionId: "r", active: true, children: [node({ sessionId: "f", status: "failed" })] }),
      node({ sessionId: "g2", status: "waiting_gate" }),
    ];
    expect(tasksInOrder(tasks, nodes).map((t) => t.id)).toEqual(["gate-new", "failed", "gate-old", "idea", "running", "done"]);
  });

  it("files an interrupted child as needing you, and a run this process holds as not, whatever Core stored", () => {
    const tasks = [task("stopped", "s"), task("live", "l")];
    const nodes = [node({ sessionId: "s", status: "interrupted" }), node({ sessionId: "l", status: "waiting_gate", active: true })];
    expect(tasksInOrder(tasks, nodes).map((t) => t.id)).toEqual(["stopped", "live"]);
  });

  it("keeps newest first when nothing needs you, and a task whose child is not in the tree stays in place", () => {
    const tasks = [task("a", "a"), task("b", "missing"), task("c", "c")];
    expect(tasksInOrder(tasks, [node({ sessionId: "a", status: "completed" }), node({ sessionId: "c", active: true })]).map((t) => t.id)).toEqual(["c", "b", "a"]);
  });
});

describe("task results", () => {
  it("parses the row after its header and ignores other rows", () => {
    expect(taskResultOf(resultRow(3, { status: "interrupted" }))?.status).toBe("interrupted");
    expect(taskResultOf({ sessionId: "p", seq: 1, role: "user", json: { content: "hi" } })).toBeNull();
    expect(taskResultOf({ sessionId: "p", seq: 1, role: "user", json: { origin: "task_result", content: header + "\n{" } })).toBeNull();
  });

  it("reads Core's first notification, a runtime notice led by the header, as the same result", () => {
    const content = header + "\n" + JSON.stringify({ sessionId: "c1", objective: "o", status: "completed", checks: [], notificationId: "n1", pull: "task_inspect" });
    expect(taskResultOf({ sessionId: "p", seq: 4, role: "user", json: { origin: "runtime_notice", content } })?.status).toBe("completed");
    // Any other runtime notice is not a task result, even when it carries JSON.
    expect(taskResultOf({ sessionId: "p", seq: 5, role: "user", json: { origin: "runtime_notice", content: "[runtime] Recorded terminal transition; not a user instruction.\n{\"sessionId\":\"c1\"}" } })).toBeNull();
  });

  it("keeps the newest delivered transition of each child", () => {
    const results = latestTaskResults([resultRow(3, { status: "interrupted" }), resultRow(9, { status: "completed" })]);
    expect(results.get("c1")?.status).toBe("completed");
  });

  it("reports verification from required checks only", () => {
    const base = { sessionId: "c1", objective: "o", status: "completed" };
    expect(verification({ ...base, checks: [] })).toBe("none");
    expect(verification({ ...base, checks: [{ id: "lint", required: false, satisfied: false, status: "failed" }] })).toBe("none");
    expect(verification({ ...base, checks: [{ id: "t", required: true, satisfied: true, status: "passed" }] })).toBe("passed");
    expect(verification({ ...base, checks: [{ id: "t", required: true, satisfied: false, status: "failed" }] })).toBe("failed");
    expect(verification({ ...base, checks: [{ id: "t", required: true, satisfied: false, status: "pending" }] })).toBe("pending");
    expect(verification({ ...base, checks: null, checksError: "boom" })).toBe("error");
  });
});

describe("stopOutcomeNotice", () => {
  const none: StopOutcome = { requested: [], elsewhere: [], changed: [], unknown: [], truncated: false };
  const notice = (patch: Partial<StopOutcome>) =>
    stopOutcomeNotice(copy.en, { ...none, ...patch });

  it("says nothing more when every run was asked to stop", () => {
    expect(notice({ requested: ["a", "b"] })).toBeNull();
  });

  it("says nothing was running for an empty answer", () => {
    expect(notice({})).toEqual({ tone: "info", text: copy.en.taskStopNone });
  });

  it("never reports a truncated list as complete, even when the listed runs were requested", () => {
    const result = notice({ requested: ["a"], truncated: true });
    expect(result?.tone).toBe("danger");
    expect(result?.text).toContain(copy.en.taskStopTruncated);
  });

  it("names runs elsewhere, changed runs and unknown states instead of counting them stopped", () => {
    const result = notice({ requested: ["a"], elsewhere: ["b", "c"], changed: ["d"], unknown: ["e"] });
    expect(result?.tone).toBe("danger");
    expect(result?.text).toContain(copy.en.taskStopElsewhere.replace("{count}", "2"));
    expect(result?.text).toContain(copy.en.taskStopChanged.replace("{count}", "1"));
    expect(result?.text).toContain(copy.en.taskStopUnknown.replace("{count}", "1"));
    expect(result?.text).not.toContain(copy.en.taskStopNone);
  });

  it("keeps a run elsewhere informational", () => {
    expect(notice({ elsewhere: ["b"] })).toEqual({ tone: "info", text: copy.en.taskStopElsewhere.replace("{count}", "1") });
  });
});
