import { describe, expect, it } from "vitest";
import type { Session } from "../types";
import { sessionUI } from "./session-ui";

const base: Session = {
  id: "s1",
  createdAt: "",
  updatedAt: "",
  status: "completed",
  goal: "Original goal",
};

describe("sessionUI", () => {
  it("falls back to the durable goal when the row has no presentation", () => {
    expect(sessionUI(base)).toEqual({
      title: "Original goal",
      pinned: false,
      archived: false,
      delegation: "none",
      parentSessionId: undefined,
      childMode: undefined,
    });
  });

  it("reads the row's title, pin and archive without changing the goal", () => {
    const session: Session = { ...base, title: "  Readable title ", pinned: true, archived: true };
    expect(sessionUI(session)).toEqual({
      title: "Readable title",
      pinned: true,
      archived: true,
      delegation: "none",
      parentSessionId: undefined,
      childMode: undefined,
    });
    expect(session.goal).toBe("Original goal");
    // A blank title is no title: the goal names the thread.
    expect(sessionUI({ ...base, title: "   " }).title).toBe("Original goal");
  });

  it("identifies a child by its parent, and a child without a recorded mode as a subagent", () => {
    const session: Session = { ...base, kind: "child", parentSessionId: "parent-session", childMode: "read-only" };
    expect(sessionUI(session).parentSessionId).toBe("parent-session");
    expect(sessionUI(session).childMode).toBe("read-only");
    expect(sessionUI({ ...base, kind: "child", parentSessionId: "p" }).childMode).toBe("subagent");
  });

  it("reads the thread's delegation preference; an unknown value is none", () => {
    const withGrant = (delegation: string): Session => ({ ...base, delegation });
    expect(sessionUI(withGrant("propose")).delegation).toBe("propose");
    expect(sessionUI(withGrant("isolated")).delegation).toBe("isolated");
    expect(sessionUI(withGrant("full")).delegation).toBe("none");
  });

  it("never reports a grant for a child, whatever its row holds", () => {
    const child: Session = { ...base, kind: "child", delegation: "isolated", parentSessionId: "parent", childMode: "execution" };
    expect(sessionUI(child).delegation).toBe("none");
    expect(sessionUI(child).childMode).toBe("execution");
  });
});
