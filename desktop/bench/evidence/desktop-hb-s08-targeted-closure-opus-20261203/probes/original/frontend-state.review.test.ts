import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { useAllSessions } from '../src/components/sessions/useAllSessions';
import { useAgentHub } from '../src/components/timeline/useAgentHub';
import { copy } from '../src/lib/i18n/app-copy';
import type { HubEventNotice } from '../src/lib/hub-types';
import type { Session } from '../src/types';

const mocks = vi.hoisted(() => ({
  listSessions: vi.fn(), hubView: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(),
  onHubEvent: vi.fn(), workerMessages: vi.fn(), controlHub: vi.fn(),
}));
vi.mock('../src/lib/bridge', () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));
const row = (id: string, updatedAt = '2026-12-01T00:00:00Z'): Session => ({ id, goal: id, status: 'completed', createdAt: updatedAt, updatedAt });
const root = 'root';
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, notice: Partial<HubEventNotice>) => act(() => notify({
  sessionId: root, stream: 1, seq, events: [], ...notice,
}));

beforeEach(() => {
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation(fn => { notify = fn; return () => {}; });
  mocks.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: 'r', revision: 7 }], tasks: [], cursor: 99 });
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.stopHubEvents.mockResolvedValue(undefined);
});
afterEach(() => vi.useRealTimers());

it('keeps a confirmed deletion out of a page sequence already in flight', async () => {
  const tail = Promise.withResolvers<{ sessions: Session[] }>();
  mocks.listSessions.mockResolvedValueOnce({ sessions: [row('deleted')], nextPageToken: 'next' }).mockReturnValueOnce(tail.promise);
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: '/fixture', live: [] }));
  await waitFor(() => expect(mocks.listSessions).toHaveBeenCalledTimes(2));
  act(() => result.current.forget(['deleted']));
  await act(async () => tail.resolve({ sessions: [row('kept')] }));
  expect(result.current.sessions.map(r => r.id)).toEqual(['kept']);
});

it('retains available history but reports a failed reload as incomplete', async () => {
  mocks.listSessions.mockResolvedValueOnce({ sessions: [row('cached')] })
    .mockResolvedValueOnce({ sessions: [row('new')], nextPageToken: 'next' }).mockRejectedValueOnce(new Error('page unavailable'));
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: '/fixture', live: [] }));
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.reload());
  await waitFor(() => expect(result.current.status).toBe('error'));
  expect(result.current.stale).toBe(true);
  expect(result.current.sessions.map(r => r.id)).toContain('cached');
});

it('applies the 5000 limit and cap status to the displayed list after live merge', async () => {
  for (let page = 0; page < 25; page++) {
    mocks.listSessions.mockResolvedValueOnce({
      sessions: Array.from({ length: 200 }, (_, i) => row(`${page}-${i}`)),
      nextPageToken: page === 24 ? undefined : `page-${page + 1}`,
    });
  }
  const live = [row('new-live-row', '2026-12-02T00:00:00Z')];
  const { result, rerender } = renderHook(({ rows }) => useAllSessions({ enabled: true, workspace: '/fixture', live: rows }), { initialProps: { rows: [] as typeof live } });
  await waitFor(() => expect(result.current.status).toBe('ready'));
  rerender({ rows: live });
  expect({ length: result.current.sessions.length, capped: result.current.capped }).toEqual({ length: 5000, capped: true });
});

it('retries opening a Hub stream after a transient start rejection', async () => {
  vi.useFakeTimers();
  mocks.startHubEvents.mockRejectedValueOnce(new Error('transient start failure')).mockResolvedValue(2);
  renderHook(() => useAgentHub(root, copy.en));
  await tick(0);
  expect(mocks.startHubEvents).toHaveBeenCalledTimes(1);
  await tick(9000);
  expect(mocks.startHubEvents).toHaveBeenCalledTimes(2);
});

it('does not claim a steer is still queued when an identity-less applied notice precedes its accepted response', async () => {
  vi.useFakeTimers();
  mocks.startHubEvents.mockResolvedValue(1);
  const reply = Promise.withResolvers<{ status: string; verb: string; note: string }>();
  mocks.controlHub.mockReturnValue(reply.promise);
  const { result } = renderHook(() => useAgentHub(root, copy.en));
  await tick(0);
  deliver(1, { opened: true, cursor: 'c1' });
  await tick(150);
  let sent!: Promise<boolean>;
  act(() => { sent = result.current.steer(root, 'inspect this'); });
  deliver(2, { cursor: 'c2', events: [{ id: 'e2', type: 'agent.steer.applied', sessionId: root, cursor: 'c2', reliability: 'durable', schemaVersion: 1, at: '2026-12-02T00:00:00Z', data: { requestSeq: 1, steerSeq: 1 } }] });
  await act(async () => {
    reply.resolve({ status: 'accepted', verb: 'steer', note: 'queued' });
    await sent;
  });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown']);
});
