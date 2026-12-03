import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { Session, WorkspaceState } from "../../types";
import { beginWorkspaceUpdate, useWorkspaceController } from "./useWorkspaceController";

// OPUS-R5-A01: full snapshots and local patches keep separate commit boundaries.
const m = vi.hoisted(() => ({ state: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: m }));

const row = (status: string, updatedAt: string): Session => ({ id: "s1", goal: "g", status, createdAt: "2026-12-03T00:00:00Z", updatedAt });
const running: WorkspaceState = { workspace: "/a", workspaceGeneration: 1, sessions: [row("running", "2026-12-03T00:00:01Z")], activeRuns: [{ sessionId: "s1", runId: "r1", sessionEpoch: "1" }] };
const patchRow = (session: Session) => (current: WorkspaceState): WorkspaceState => ({
  ...current,
  sessions: current.sessions.map((item) => item.id === session.id ? session : item),
});

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
});

async function mount() {
  m.state.mockResolvedValueOnce(running);
  const hook = renderHook(() => useWorkspaceController({ setError: () => {} }));
  await waitFor(() => expect(hook.result.current.state).toEqual(running));
  return hook;
}

it("installs a snapshot that completes after a newer one-row patch, with the patch applied on top", async () => {
  const { result } = await mount();
  const snapshot = beginWorkspaceUpdate(result.current.setState);
  const patch = beginWorkspaceUpdate(result.current.setState);
  const interrupted = row("interrupted", "2026-12-03T00:00:09Z");
  act(() => { expect(patch(patchRow(interrupted))).toBe(true); });
  act(() => { expect(snapshot({ ...running, sessions: [row("running", "2026-12-03T00:00:01Z"), { ...interrupted, id: "s2" }], activeRuns: [] })).toBe(true); });
  expect(result.current.state.activeRuns).toEqual([]);
  expect(result.current.state.sessions.map((session) => [session.id, session.status])).toEqual([["s1", "interrupted"], ["s2", "interrupted"]]);
});

it("never replaces a session row with one Core reports as older, in either completion order", async () => {
  const { result } = await mount();
  const newer = row("running", "2026-12-03T00:00:10Z");
  const older = row("interrupted", "2026-12-03T00:00:09Z");
  const snapshot = beginWorkspaceUpdate(result.current.setState);
  const patch = beginWorkspaceUpdate(result.current.setState);
  act(() => { snapshot({ ...running, sessions: [newer], activeRuns: [{ sessionId: "s1", runId: "r2", sessionEpoch: "2" }] }); });
  act(() => { expect(patch(patchRow(older))).toBe(true); });
  expect(result.current.state.sessions[0]).toEqual(newer);

  const late = beginWorkspaceUpdate(result.current.setState);
  act(() => { result.current.setState(patchRow(row("completed", "2026-12-03T00:00:11Z"))); });
  act(() => { expect(late({ ...running, sessions: [newer], activeRuns: [] })).toBe(true); });
  expect(result.current.state.sessions[0]?.status).toBe("completed");
});

it("keeps at most 64 patches to apply again; an older snapshot is rejected rather than installed without one", async () => {
  const { result } = await mount();
  const withinCap = beginWorkspaceUpdate(result.current.setState);
  act(() => { for (let n = 0; n < 64; n++) result.current.setState(patchRow(row(`p${n}`, ""))); });
  act(() => { expect(withinCap({ ...running, activeRuns: [] })).toBe(true); });
  expect(result.current.state.sessions[0]?.status).toBe("p63");

  const beyondCap = beginWorkspaceUpdate(result.current.setState);
  act(() => { for (let n = 0; n < 65; n++) result.current.setState(patchRow(row(`q${n}`, ""))); });
  act(() => { expect(beyondCap({ ...running, activeRuns: [] })).toBe(false); });
  expect(result.current.state.sessions[0]?.status).toBe("q64");
});
