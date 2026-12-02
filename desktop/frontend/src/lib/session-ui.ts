import type { Delegation, Session } from "../types";
import { delegationOf } from "./execution-tasks";

export type SessionUI = {
  title: string;
  pinned: boolean;
  archived: boolean;
  // The thread's start_task grant as the user set it; "none" when unset.
  delegation: Delegation;
  parentSessionId?: string;
  // The child relation: "execution" for an execution task, else a read-only subagent.
  childMode?: string;
};

/** The presentation of a session as its Host row records it (title, pin, archive, delegation, parent). */
export function sessionUI(session: Session): SessionUI {
  const parentSessionId = session.parentSessionId || undefined;
  const title = session.title?.trim();
  return {
    title: title || session.goal,
    pinned: session.pinned === true,
    archived: session.archived === true,
    // A child never holds a grant: Core strips it at every Start of a child.
    delegation: parentSessionId ? "none" : delegationOf(session.delegation),
    parentSessionId,
    childMode: parentSessionId ? session.childMode || "subagent" : undefined,
  };
}
