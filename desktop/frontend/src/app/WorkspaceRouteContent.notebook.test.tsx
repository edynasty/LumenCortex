/*
 * NEON-W1-N01: the Notebook view belongs to one workspace owner and session. Another workspace or Go
 * generation mounts a fresh view (its kernel reads and tickets start over) even while execution stays
 * on, instead of relying on the execution answer turning off for a moment in between.
 */
import { render } from "@testing-library/react";
import { useEffect } from "react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { Conversation } from "./hooks/useConversation";

const mounts = vi.hoisted(() => ({ count: 0 }));
vi.mock("../components/notebook/ExecutionNotebookWorkspace", () => ({
  ExecutionNotebookWorkspace: () => {
    useEffect(() => { mounts.count += 1; }, []);
    return <div data-testid="notebook" />;
  },
}));
vi.mock("../lib/execution-capability", () => ({ useExecutionEnabled: () => true }));

import { WorkspaceRouteContent } from "./WorkspaceRouteContent";

type Props = Parameters<typeof WorkspaceRouteContent>[0];

function props(workspace: string, workspaceGeneration: number, sessionId = "s1"): Props {
  return {
    route: { kind: "thread", sessionId, view: "notebook" },
    conversation: { session: { id: sessionId } } as unknown as Conversation,
    labels: copy.en,
    workspace,
    workspaceGeneration,
    events: [],
  } as unknown as Props;
}

describe("WorkspaceRouteContent Notebook ownership", () => {
  it("mounts a fresh Notebook for another workspace, generation or session, and keeps it otherwise", () => {
    mounts.count = 0;
    const view = render(<WorkspaceRouteContent {...props("/a", 1)} />);
    expect(mounts.count).toBe(1);
    view.rerender(<WorkspaceRouteContent {...props("/a", 1)} />);
    expect(mounts.count).toBe(1);
    view.rerender(<WorkspaceRouteContent {...props("/a", 2)} />); // the same project opened again
    expect(mounts.count).toBe(2);
    view.rerender(<WorkspaceRouteContent {...props("/b", 2)} />);
    expect(mounts.count).toBe(3);
    view.rerender(<WorkspaceRouteContent {...props("/b", 2, "s2")} />);
    expect(mounts.count).toBe(4);
  });
});
