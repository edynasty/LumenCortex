/*
 * "New debug conversation" (module-4-debug DESIGN §3.2): a conversation in the project checkout for
 * program debugging to hang under. Creating it sends no model request; its goal is the brief a later
 * run in it would carry. The session list commits before anything opens the conversation, so the
 * Agent panel never renders a tab for a session it does not know.
 */
import type { Dispatch, SetStateAction } from "react";
import { flushSync } from "react-dom";
import { bridge } from "../../lib/bridge";
import type { WorkspaceState } from "../../types";

export async function createDebugConversation(goal: string, setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>): Promise<string> {
  const session = await bridge.createSession(goal);
  flushSync(() => setWorkspaceState((current) => ({
    ...current,
    sessions: [session, ...current.sessions.filter((item) => item.id !== session.id)],
  })));
  return session.id;
}
