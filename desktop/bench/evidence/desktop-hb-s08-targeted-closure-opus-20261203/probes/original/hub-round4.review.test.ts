// Run from frontend/test-results to exercise the production hooks with a deterministic Wails seam.
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { useAgentHub } from '../src/components/timeline/useAgentHub';
import { copy } from '../src/lib/i18n/app-copy';
import { useHubStream } from '../src/components/timeline/useHubStream';
import type { HubEventNotice } from '../src/lib/hub-types';
import type { HostEvent } from '../src/types';

const m = vi.hoisted(() => ({ hubView: vi.fn(), workerMessages: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(), eventsHistory: vi.fn(), controlHub: vi.fn(), onHubEvent: vi.fn() }));
vi.mock('../src/lib/bridge', () => ({ bridge: m, onHubEvent: m.onHubEvent }));
const root = 'thread';
const event: HostEvent = { id: 'prior-steer', sessionId: root, cursor: 'c2', type: 'agent.steer.applied', schemaVersion: 1, reliability: 'durable', at: '2026-12-03T00:00:00Z' };
let notify: (n: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
function deliver(stream: number, seq: number, patch: Partial<HubEventNotice>) {
  notify({ stream, seq, sessionId: root, events: [], ...patch });
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-12-03T12:00:00Z'));
  m.onHubEvent.mockImplementation((fn) => { notify = fn; return () => {}; });
  m.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: 'run-1', revision: 1 }], tasks: [], cursor: 1 });
  m.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  m.startHubEvents.mockResolvedValue(1);
  m.stopHubEvents.mockResolvedValue(undefined);
  m.eventsHistory.mockResolvedValue({ events: [], hasMore: false });
  m.controlHub.mockResolvedValue({ status: 'accepted', verb: 'steer' });
});
afterEach(() => vi.useRealTimers());

it('does not renew the retry budget on a replay already discarded by the consumer', async () => {
  let starts = 0;
  const applied = new Set<string>();
  m.startHubEvents.mockImplementation(async (_root: string, after: string) => {
    const id = ++starts;
    // hubFeed sends catch-up events before Opened when resuming from a cursor.
    if (id === 1) {
      setTimeout(() => deliver(id, 1, { opened: true, cursor: 'c1' }), 5);
      setTimeout(() => deliver(id, 2, { events: [event], cursor: 'c2' }), 20);
    } else {
      expect(after).toBe('c1');
      setTimeout(() => deliver(id, 1, { events: [event], cursor: 'c2' }), 5);
      setTimeout(() => deliver(id, 2, { opened: true, cursor: 'c2' }), 10);
    }
    setTimeout(() => deliver(id, 3, { closed: true, end: 'failed' }), 25);
    return id;
  });
  const onApplied = vi.fn();
  const none = () => {};
  const { result } = renderHook(() => useHubStream(root, 'closed', {
    onNotice: n => {
      for (const ev of n.events) if (!applied.has(ev.id)) { applied.add(ev.id); onApplied(ev.id); }
    },
    onMissed: none, onLost: none, onEnd: none, onError: none,
  }, 'degraded', '/a', 1));
  act(() => result.current.viewRead());
  await tick(10);
  act(() => result.current.viewRead(result.current.beginRead()));
  // Reconnect ticks do not carry a successful view-read token that covers c2.
  for (let i = 0; i < 8; i++) {
    await tick(32_000);
    act(() => result.current.viewRead());
  }
  expect(onApplied).toHaveBeenCalledTimes(1);
  expect(m.startHubEvents.mock.calls.slice(1).every(([, after]) => after === 'c1')).toBe(true);
  expect({ starts, exhausted: result.current.exhausted }).toEqual({ starts: 6, exhausted: true });
});

it('replenishes retry budget after over 30 seconds of healthy idle stream', async () => {
  m.startHubEvents.mockRejectedValueOnce(new Error('first outage'));
  const { result } = renderHook(() => useAgentHub(root, copy.en, '/a', 1));
  await tick(3200);
  expect(m.startHubEvents).toHaveBeenCalledTimes(2);
  act(() => deliver(1, 1, { opened: true, cursor: 'c1' }));
  await tick(31_000);
  m.startHubEvents.mockRejectedValue(new Error('second outage'));
  act(() => deliver(1, 2, { closed: true, end: 'failed' }));
  await tick(90_000);
  expect(m.startHubEvents).toHaveBeenCalledTimes(7);
  expect(result.current.streamExhausted).toBe(true);
});

it('recognizes the Host NOT_SUPPORTED code with its standard message as terminal', async () => {
  const { result } = renderHook(() => useAgentHub(root, copy.en, '/a', 1));
  await tick(0);
  act(() => deliver(1, 1, { opened: true, cursor: 'c1' }));
  await tick(200);
  m.eventsHistory.mockRejectedValue('NOT_SUPPORTED: the operation or capability is not supported by this server');
  await tick(90_000);
  expect({ reads: m.eventsHistory.mock.calls.length, lost: result.current.eventsLost }).toEqual({ reads: 1, lost: true });
});

it('uses the stable Host code instead of the message when recovering a failed read', async () => {
  const { result } = renderHook(() => useAgentHub(root, copy.en, '/a', 1));
  await tick(0);
  act(() => deliver(1, 1, { opened: true, cursor: 'c1' }));
  await tick(200);
  m.eventsHistory.mockRejectedValueOnce('UNAVAILABLE: recovering after a permission denied response from storage');
  await tick(36_000);
  expect({ cursors: m.eventsHistory.mock.calls.map(([, after]) => after), lost: result.current.eventsLost }).toEqual({ cursors: ['c1', 'c1'], lost: false });
});

it('preserves unidentified steer replay protection across a reset in the same owner', async () => {
  const { result } = renderHook(() => useAgentHub(root, copy.en, '/a', 1));
  await tick(0);
  act(() => deliver(1, 1, { opened: true, cursor: 'c1' }));
  act(() => deliver(1, 2, { events: [event], cursor: 'c2' }));
  m.startHubEvents.mockResolvedValue(2);
  act(() => deliver(1, 3, { closed: true, reset: true, end: 'resync' }));
  await tick(200);
  act(() => deliver(2, 1, { opened: true, cursor: 'c2' }));
  await act(async () => { await result.current.steer(root, 'new request'); });
  act(() => deliver(2, 2, { events: [event], cursor: 'c2' }));
  expect(result.current.eventsLost).toBe(true);
  expect(result.current.steers.at(-1)?.status).toBe('queued');
});

it('retries the failed history page before proceeding beyond a newer live cursor', async () => {
  const { result } = renderHook(() => useAgentHub(root, copy.en, '/a', 1));
  await tick(0);
  act(() => deliver(1, 1, { opened: true, cursor: 'c1' }));
  await tick(200);
  for (let i = 2; i <= 6; i++) m.eventsHistory.mockResolvedValueOnce({ events: [], nextCursor: `c${i}`, hasMore: true });
  m.eventsHistory.mockRejectedValueOnce(new Error('temporarily offline'));
  await tick(31_100);
  expect(m.eventsHistory).toHaveBeenLastCalledWith(root, 'c6', 200);
  expect(result.current.error).toContain('temporarily offline');
  act(() => deliver(1, 2, { events: [{ ...event, id: 'newer-event', type: 'session.complete', cursor: 'c20' }], cursor: 'c20' }));
  await tick(4_000);
  expect(m.eventsHistory.mock.calls.map(([, after]) => after)).toEqual(['c1', 'c2', 'c3', 'c4', 'c5', 'c6', 'c6']);
});
