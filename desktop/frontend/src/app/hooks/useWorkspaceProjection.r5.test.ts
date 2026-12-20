import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { RuntimeEvent, Session, WorkspaceState } from "../../types";
import { useAllSessions } from "../../components/sessions/useAllSessions";
import { useRuntimeEvents } from "./useRuntimeEvents";
import { readWorkspace, useWorkspaceController } from "./useWorkspaceController";

const m = vi.hoisted(() => ({ state: vi.fn(), openWorkspace: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn(), listSessions: vi.fn(), subscribe: vi.fn(), watchSessionEvents: vi.fn(async () => undefined) }));
vi.mock("../../lib/bridge", () => ({ bridge: m, onRuntimeEvent: m.subscribe }));
const noop = () => {};
const noopAsync = async () => {};
const row = (id: string, goal = id): Session => ({ id, goal, status: "completed", createdAt: "", updatedAt: "" });
const snapshot = (workspace: string, workspaceGeneration: number, sessions: Session[]): WorkspaceState => ({ workspace, workspaceGeneration, sessions, activeRuns: [] });

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
  m.listSessions.mockResolvedValue({ sessions: [] });
});

it("rejects reverse-order refreshes and queued events from the old owner even when the session id is reused", async () => {
  const a = snapshot("/a", 1, [row("shared", "original")]);
  const b = snapshot("/b", 2, [row("shared", "other project")]);
  const a3 = snapshot("/a", 3, [row("shared", "new A owner")]);
  m.state.mockResolvedValueOnce(a);
  m.openWorkspace.mockResolvedValueOnce(b).mockResolvedValueOnce(a3);
  const process = vi.fn();
  const { result } = renderHook(() => {
    const ctrl = useWorkspaceController({ setError: noop });
    useRuntimeEvents({ selectedSessionId: "shared", workspaceGeneration: ctrl.state.workspaceGeneration ?? 0, setWorkspaceState: ctrl.setState, refreshLSPStatus: noopAsync, handleSessionRuntimeEvent: process });
    return ctrl;
  });
  await waitFor(() => expect(result.current.state).toEqual(a));
  const old = Promise.withResolvers<WorkspaceState>();
  m.state.mockReturnValueOnce(old.promise).mockResolvedValueOnce({ ...a, sessions: [row("shared", "fresh read")] });
  const first = readWorkspace(result.current.setState);
  await act(async () => { await readWorkspace(result.current.setState); });
  await act(async () => { old.resolve(a); expect(await first).toBe(false); });
  expect(result.current.state.sessions[0]?.goal).toBe("fresh read");

  const queued = m.subscribe.mock.lastCall![0] as (event: RuntimeEvent) => void;
  const late = Promise.withResolvers<WorkspaceState>();
  m.state.mockReturnValueOnce(late.promise);
  const priorOwnerRead = readWorkspace(result.current.setState);
  await act(async () => { await result.current.openWorkspace("/b"); await result.current.openWorkspace("/a"); });
  const reads = m.state.mock.calls.length;
  act(() => queued({ workspaceGeneration: 1, type: "session.complete", sessionId: "shared" } as RuntimeEvent));
  expect(m.state.mock.calls.length).toBe(reads);
  expect(process).not.toHaveBeenCalled();
  await act(async () => { late.resolve(a); expect(await priorOwnerRead).toBe(false); });
  expect(result.current.state).toEqual(a3);
});

it("accepts only post-delete live and fetched projections when both old reads complete late", async () => {
  const deleted = row("deleted");
  const kept = row("kept");
  const a = snapshot("/a", 1, [deleted, kept]);
  const oldPage = Promise.withResolvers<{ sessions: Session[] }>();
  m.listSessions.mockReturnValueOnce(oldPage.promise).mockResolvedValueOnce({ sessions: [kept] });
  m.state.mockResolvedValueOnce(a);
  const { result } = renderHook(() => {
    const ctrl = useWorkspaceController({ setError: noop });
    const page = useAllSessions({ enabled: true, workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration, liveRevision: ctrl.liveRevision, live: ctrl.state.sessions });
    return { ctrl, page };
  });
  await waitFor(() => expect(m.listSessions).toHaveBeenCalledTimes(1));
  const oldState = Promise.withResolvers<WorkspaceState>();
  m.state.mockReturnValueOnce(oldState.promise);
  const stale = readWorkspace(result.current.ctrl.setState);
  act(() => {
    result.current.page.forget([deleted.id]);
    result.current.ctrl.setState(current => ({ ...current, sessions: [kept] }));
  });
  await waitFor(() => expect(result.current.page.status).toBe("ready"));
  // OPUS-R5-A01: the late snapshot is installed, with the deletion committed after it was issued
  // applied again on top; neither projection shows the deleted row.
  await act(async () => { oldPage.resolve({ sessions: [deleted, kept] }); oldState.resolve(a); expect(await stale).toBe(true); });
  expect(result.current.ctrl.state.sessions.map(session => session.id)).toEqual([kept.id]);
  expect(result.current.page.sessions.map(session => session.id)).toEqual([kept.id]);
});
