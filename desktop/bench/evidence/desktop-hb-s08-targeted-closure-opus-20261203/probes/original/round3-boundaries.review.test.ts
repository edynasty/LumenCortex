// Copy unchanged to frontend/test-results before running Vitest. Only the Wails transport is substituted.
import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { useAgentHub } from '../src/components/timeline/useAgentHub';
import { useAllSessions, TOMBSTONE_MAX } from '../src/components/sessions/useAllSessions';
import { useSessionRuntimeState } from '../src/app/hooks/useSessionRuntimeState';
import { copy } from '../src/lib/i18n/app-copy';
import type { HubEventNotice } from '../src/lib/hub-types';
import type { HostEvent, Session } from '../src/types';

const m = vi.hoisted(() => ({ hubView: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(),
  eventsHistory: vi.fn(), workerMessages: vi.fn(), controlHub: vi.fn(), onHubEvent: vi.fn(),
  listSessions: vi.fn(), getSession: vi.fn(), messagePage: vi.fn(), workflowSummary: vi.fn(),
  subagentTree: vi.fn(), sessionCheckpoints: vi.fn() }));
vi.mock('../src/lib/bridge', () => ({ bridge: m, onHubEvent: m.onHubEvent }));
const root = 'root';
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, data: Partial<HubEventNotice>) => act(() => {
  notify({ stream: 1, sessionId: root, seq, events: [], ...data });
});
function event(id: string, type = 'session.complete'): HostEvent {
  return { id, type, sessionId: root, cursor: id, schemaVersion: 1, reliability: 'durable', at: '2026-12-03T00:00:00Z' };
}
const row = (id: string): Session => ({ id, goal: id, status: 'completed', createdAt: '2026-12-03T00:00:00Z', updatedAt: '2026-12-03T00:00:00Z' });

beforeEach(() => {
  vi.resetAllMocks();
  m.onHubEvent.mockImplementation(fn => { notify = fn; return () => {}; });
  m.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: 'run', revision: 1 }], tasks: [] });
  m.startHubEvents.mockResolvedValue(1);
  m.stopHubEvents.mockResolvedValue(undefined);
  m.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  m.controlHub.mockResolvedValue({ status: 'accepted', verb: 'steer' });
  m.eventsHistory.mockResolvedValue({ events: [], hasMore: false });
  m.listSessions.mockResolvedValue({ sessions: [] });
});
afterEach(() => vi.useRealTimers());

it('R3 history resumes page six after one transient error with no later Wails notices', async () => {
  vi.useFakeTimers();
  const { result } = renderHook(() => useAgentHub(root, copy.en));
  await tick(0);
  deliver(1, { opened: true, cursor: 'c1' });
  await tick(150);
  for (let i = 1; i <= 5; i++) {
    m.eventsHistory.mockResolvedValueOnce({ events: [], nextCursor: `c${i + 1}`, hasMore: true });
  }
  m.eventsHistory.mockRejectedValueOnce(new Error('temporary history read failure'));
  m.eventsHistory.mockResolvedValue({ events: [event('c7')], nextCursor: 'c7', hasMore: false });
  await tick(31_100);
  expect(m.eventsHistory.mock.calls.map((args) => args[1])).toEqual(['c1','c2','c3','c4','c5','c6']);
  await tick(90_000);
  expect(m.eventsHistory.mock.calls.map((args) => args[1])).toEqual(expect.arrayContaining(['c6','c6']));
  expect(m.eventsHistory.mock.calls.filter((args) => args[1] === 'c6').length).toBeGreaterThanOrEqual(2);
  expect(result.current.error).not.toContain('temporary history read failure');
});

it('R3 dedup pressure must not let a replayed old durable event mutate a fresh Steer', async () => {
  vi.useFakeTimers();
  const { result } = renderHook(() => useAgentHub(root, copy.en));
  await tick(0);
  const old = event('old-applied', 'agent.steer.applied');
  deliver(1, { opened: true, cursor: 'c1' });
  await act(async () => { await result.current.steer(root, 'first'); });
  deliver(2, { cursor: old.cursor, events: [old] });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown']);
  for (let page = 0; page < 21; page++) {
    const events = Array.from({ length: page === 20 ? 96 : 200 }, (_, index) => event(`filler-${page}-${index}`));
    deliver(page + 3, { cursor: events.at(-1)?.cursor, events });
  }
  await act(async () => { await result.current.steer(root, 'fresh'); });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown', 'queued']);
  deliver(24, { events: [old], cursor: old.cursor });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown', 'queued']);
});

it('R3 tombstone reconciliation must use current live absence, not a previous optimistic prune', async () => {
  const stale = [row('deleted')];
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: '/a', live }), { initialProps: { live: stale } });
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget(['deleted']));
  rerender({ live: [] }); // optimistic prune by the active Workspace state
  rerender({ live: stale }); // an older state read returns with the deleted row
  expect(result.current.sessions).toEqual([]);
  await act(async () => { result.current.reload(); }); // authoritative full history is still empty
  expect(m.listSessions).toHaveBeenCalledTimes(2);
  expect(result.current.sessions).toEqual([]);
});

it('R3 tombstone capacity cannot evict an ID still in a stale projection', async () => {
  const stale = [row('deleted')];
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: '/a', live: stale }));
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget(['deleted']));
  expect(result.current.sessions).toEqual([]);
  act(() => result.current.forget(Array.from({ length: TOMBSTONE_MAX }, (_, i) => `gone-${i}`)));
  expect(result.current.sessions).toEqual([]);
});

it('R3 partial approval readback can show B workflow without relabelling A transcript as B', async () => {
  const textA = { seq: 1, role: 'user', content: 'A-only transcript' };
  const summaryB = { id: 'workflow-B' };
  m.messagePage.mockImplementation(async id => {
    if (id === 'B') throw new Error('B history unavailable');
    return { messages: [textA] };
  });
  m.workflowSummary.mockImplementation(async id => id === 'B' ? summaryB : null);
  m.getSession.mockImplementation(async id => row(id));
  m.subagentTree.mockResolvedValue([]);
  m.sessionCheckpoints.mockResolvedValue([]);
  const setWorkspaceState = vi.fn();
  const setError = vi.fn();
  const { result, rerender } = renderHook(({ id }) => useSessionRuntimeState({ selectedSessionId: id, setWorkspaceState, setError }), { initialProps: { id: 'A' } });
  await waitFor(() => expect(result.current.messages).toEqual([textA]));
  rerender({ id: 'B' });
  expect(result.current.messages).toEqual([]);
  await act(async () => { await expect(result.current.refreshCurrent('B')).rejects.toThrow('B history unavailable'); });
  expect(result.current.workflowSummary).toEqual(summaryB);
  expect(result.current.messages).toEqual([]);
});
