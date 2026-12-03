// Copy to frontend/test-results. Real production hooks and Review UI, isolated local bridge fixture.
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { useWorkspaceController } from '../src/app/hooks/useWorkspaceController';
import { useRuntimeEvents } from '../src/app/hooks/useRuntimeEvents';
import { useAllSessions, TOMBSTONE_MAX } from '../src/components/sessions/useAllSessions';
import { ReviewWorkspace } from '../src/components/review/ReviewWorkspace';
import { copy } from '../src/lib/i18n/app-copy';
import type { RuntimeEvent, Session, WorkspaceState } from '../src/types';

const m = vi.hoisted(() => ({ state: vi.fn(), openWorkspace: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn(), listSessions: vi.fn(), sessionGitStatus: vi.fn(), sessionGitDiff: vi.fn(), worktreeConflicts: vi.fn(), sessionChecks: vi.fn(), taskState: vi.fn() }));
let emit: (event: RuntimeEvent) => void;
vi.mock('../src/lib/bridge', () => ({ bridge: m, onRuntimeEvent: (fn: typeof emit) => { emit = fn; return () => {}; } }));
const row = (id: string): Session => ({ id, goal: id, status: 'completed', createdAt: '', updatedAt: '' });
const snap = (workspace: string, workspaceGeneration: number, sessions: Session[]): WorkspaceState => ({ workspace, workspaceGeneration, sessions, activeRuns: [] });
const noop = () => {};
const noopAsync = async () => {};

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
  m.listSessions.mockResolvedValue({ sessions: [] });
  m.sessionGitStatus.mockResolvedValue({ branch: 'main', files: [{ path: 'src/a.ts', index: ' ', worktree: 'M' }] });
  m.sessionGitDiff.mockResolvedValue({ path: 'src/a.ts', content: '', bytes: 0, truncated: false });
  m.worktreeConflicts.mockResolvedValue([]);
  m.sessionChecks.mockResolvedValue({ env: { head: 'abc' }, checks: [] });
  m.taskState.mockResolvedValue({ state: { tasks: [], resolution: { state: 'done' } } });
});

it('does not roll the current workspace back when a previously started runtime-event read returns late', async () => {
  const lateA = Promise.withResolvers<WorkspaceState>();
  m.state.mockResolvedValueOnce(snap('/a', 1, [row('from-A')])).mockReturnValueOnce(lateA.promise);
  m.openWorkspace.mockResolvedValueOnce(snap('/b', 2, [row('from-B')]));
  const { result } = renderHook(() => {
    const ctrl = useWorkspaceController({ setError: noop });
    useRuntimeEvents({ selectedSessionId: 'shared', setWorkspaceState: ctrl.setState, refreshLSPStatus: noopAsync, handleSessionRuntimeEvent: noop });
    return ctrl;
  });
  await waitFor(() => expect(result.current.state.workspaceGeneration).toBe(1));
  act(() => emit({ type: 'session.complete', sessionId: 'shared' } as RuntimeEvent));
  expect(m.state).toHaveBeenCalledTimes(2);
  await act(async () => { await result.current.openWorkspace('/b'); });
  expect(result.current.state.workspaceGeneration).toBe(2);
  await act(async () => { lateA.resolve(snap('/a', 1, [row('from-A')])); await lateA.promise; });
  expect(result.current.state).toEqual(snap('/b', 2, [row('from-B')]));
});

it('protects a future late live row when capacity trimmed an apparently inactive tombstone', async () => {
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: '/a', live }), { initialProps: { live: [row('deleted')] } });
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget(['deleted']));
  rerender({ live: [] }); // production deletion callback optimistically prunes the live window
  act(() => result.current.forget(Array.from({ length: TOMBSTONE_MAX }, (_, i) => `other-deleted-${i}`)));
  expect(result.current.sessions).toEqual([]);
  rerender({ live: [row('deleted')] }); // state snapshot from a read started before the delete
  expect(result.current.sessions.map((s) => s.id)).toEqual([]);
});

it('protects a deleted row after an optimistic prune and a complete listing when a pre-delete live read is still in flight', async () => {
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: '/a', live }), { initialProps: { live: [row('deleted')] } });
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget(['deleted']));
  rerender({ live: [] });
  await act(async () => { result.current.reload(); });
  expect(m.listSessions).toHaveBeenCalledTimes(2);
  expect(result.current.sessions).toEqual([]);
  rerender({ live: [row('deleted')] });
  expect(result.current.sessions.map((s) => s.id)).toEqual([]);
});

it('keeps an invalidated live snapshot hidden while authoritative reload fails', async () => {
  const old = Array.from({ length: TOMBSTONE_MAX + 1 }, (_, i) => row(`gone-${i}`));
  m.listSessions.mockResolvedValueOnce({ sessions: [] }).mockRejectedValue(new Error('read offline'));
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: '/a', live }), { initialProps: { live: old } });
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget(old.map((s) => s.id)));
  await waitFor(() => expect(result.current.status).toBe('error'));
  expect(result.current.sessions).toEqual([]);
  rerender({ live: [row('gone-0')] }); // a different serialized reply from an old read
  expect(result.current.sessions.map((s) => s.id)).toEqual([]);
});

it('preserves newer Review draft edits when an earlier send for the same thread completes', async () => {
  const send = Promise.withResolvers<{ status: 'sent' }>();
  const onSendInstruction = vi.fn().mockReturnValueOnce(send.promise);
  render(<ReviewWorkspace sessionId='thread' sessionStatus='completed' runtime={{ kind: 'local', path: '/a' }} agentBusy={false} agentRunning={false} onSendInstruction={onSendInstruction} labels={copy.en} />);
  const box = await screen.findByLabelText(copy.en.reviewInstruction) as HTMLTextAreaElement;
  fireEvent.change(box, { target: { value: 'submitted' } });
  fireEvent.click(screen.getByRole('button', { name: copy.en.sendToAgent }));
  expect(onSendInstruction).toHaveBeenCalledTimes(1);
  fireEvent.change(box, { target: { value: 'new unsent draft' } });
  expect(box.value).toBe('new unsent draft');
  await act(async () => { send.resolve({ status: 'sent' }); await send.promise; });
  expect(box.value).toBe('new unsent draft');
});
