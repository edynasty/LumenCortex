import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { HubAgent } from "../../lib/hub-types";
import type { AgentDebugSnapshot, AgentDebugWatchBatch } from "../../types";
import { useRunDebug } from "./AgentDebug";

const mocks = vi.hoisted(() => ({
  agentDebugSnapshot: vi.fn(),
  watchAgentDebug: vi.fn(),
  controlAgentDebug: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const snap = (revision: number, state = "running"): AgentDebugSnapshot => ({ runId: "r1", state, revision, boundary: { event: "", step: 0 }, breakpoints: [], breakpointsUnknown: true });
const agent = { sessionId: "s1", runId: "r1", live: true, revision: 7 } as HubAgent;

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  mocks.agentDebugSnapshot.mockResolvedValue(snap(7));
});

// DESK-W3 C29: debug.agent.watch moves the detail on, from the revision it last applied.
it("applies watched snapshots and resumes after the applied revision", async () => {
  const second = Promise.withResolvers<AgentDebugWatchBatch>();
  mocks.watchAgentDebug
    .mockResolvedValueOnce({ items: [{ kind: "status", sequence: "1", snapshot: snap(9, "paused") }] })
    .mockReturnValueOnce(second.promise);
  const { result } = renderHook(() => useRunDebug(agent));
  await waitFor(() => expect(result.current.snapshot?.revision).toBe(9));
  await waitFor(() => expect(mocks.watchAgentDebug).toHaveBeenCalledTimes(2));
  expect(mocks.watchAgentDebug).toHaveBeenNthCalledWith(1, "s1", "r1", "");
  expect(mocks.watchAgentDebug).toHaveBeenNthCalledWith(2, "s1", "r1", "9");
  await act(async () => second.resolve({ items: [{ kind: "end", sequence: "2", snapshot: snap(10, "completed") }] }));
  expect(result.current.snapshot?.state).toBe("completed");
  expect(mocks.watchAgentDebug).toHaveBeenCalledTimes(2);
  expect(mocks.controlAgentDebug).not.toHaveBeenCalled();
});

// Closing the detail is an observer leaving: a late frame is dropped and nothing is sent to the run.
it("drops a late frame after unmount and never sends a control", async () => {
  const gate = Promise.withResolvers<AgentDebugWatchBatch>();
  mocks.watchAgentDebug.mockReturnValue(gate.promise);
  const { result, unmount } = renderHook(() => useRunDebug(agent));
  await waitFor(() => expect(result.current.snapshot?.revision).toBe(7));
  unmount();
  await act(async () => gate.resolve({ items: [{ kind: "status", sequence: "1", snapshot: snap(9, "paused") }] }));
  expect(mocks.watchAgentDebug).toHaveBeenCalledTimes(1);
  expect(mocks.controlAgentDebug).not.toHaveBeenCalled();
});

// The Embedded session has no watch: one call, no loop, no error.
it("stops watching where the session has no watch", async () => {
  mocks.watchAgentDebug.mockResolvedValue({ items: [], unavailable: true });
  const { result } = renderHook(() => useRunDebug(agent));
  await waitFor(() => expect(result.current.snapshot?.revision).toBe(7));
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(mocks.watchAgentDebug).toHaveBeenCalledTimes(1);
  expect(result.current.error).toBe("");
});
