// Copy unchanged to frontend/test-results. Models the production HubFeed lifecycle: Opened followed by Resync.
import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { useAgentHub } from '../src/components/timeline/useAgentHub';
import { copy } from '../src/lib/i18n/app-copy';
import type { HubEventNotice } from '../src/lib/hub-types';

const m = vi.hoisted(() => ({ hubView: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(),
  eventsHistory: vi.fn(), workerMessages: vi.fn(), onHubEvent: vi.fn() }));
vi.mock('../src/lib/bridge', () => ({ bridge: m, onHubEvent: m.onHubEvent }));

it('does not reconnect forever when each opened stream immediately resets without useful events', async () => {
  vi.useFakeTimers();
  try {
    let notify: (notice: HubEventNotice) => void;
    m.onHubEvent.mockImplementation((fn: typeof notify) => { notify = fn; return () => {}; });
    m.hubView.mockResolvedValue({ root: 'r', agents: [], tasks: [] });
    m.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
    m.eventsHistory.mockResolvedValue({ events: [], hasMore: false });
    m.stopHubEvents.mockResolvedValue(undefined);
    let subscriptions = 0;
    m.startHubEvents.mockImplementation(async () => {
      const stream = ++subscriptions;
      window.setTimeout(() => notify({ sessionId: 'r', stream, seq: 1, events: [], opened: true, cursor: 'end' }), 10);
      window.setTimeout(() => notify({ sessionId: 'r', stream, seq: 2, events: [], closed: true, reset: true, end: 'resync' }), 20);
      return stream;
    });
    const { result, unmount } = renderHook(() => useAgentHub('r', copy.en));
    await act(async () => { await vi.advanceTimersByTimeAsync(49_000); });
    const first = subscriptions;
    await act(async () => { await vi.advanceTimersByTimeAsync(49_000); });
    const second = subscriptions;
    const exhausted = result.current.streamExhausted;
    unmount();
    expect({ second, exhausted }, `opened streams in first/second window: ${first}/${second}`).toEqual({ second: first, exhausted: true });
  } finally {
    vi.useRealTimers();
  }
});
