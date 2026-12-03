import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createElement } from 'react';
import { useAllSessions } from '../src/components/sessions/useAllSessions';
import { useAgentHub } from '../src/components/timeline/useAgentHub';
import { WorktreeCleanupDialog } from '../src/components/worktree/WorktreeCleanupDialog';
import { copy } from '../src/lib/i18n/app-copy';
import type { HubEventNotice } from '../src/lib/hub-types';

const mocks = vi.hoisted(() => ({ listSessions: vi.fn(), hubView: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(), onHubEvent: vi.fn(), workerMessages: vi.fn(), controlHub: vi.fn(), eventsHistory: vi.fn(), inspectSessionWorktree: vi.fn(), deleteSession: vi.fn() }));
vi.mock('../src/lib/bridge', () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));
let notify: (notice: HubEventNotice) => void;
const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, notice: Partial<HubEventNotice>) => act(() => notify({ sessionId: 'root', stream: 1, seq, events: [], ...notice }));
const applied = { id: 'old-applied', type: 'agent.steer.applied', sessionId: 'root', cursor: 'c2', reliability: 'durable' as const, schemaVersion: 1, at: '2026-12-03T00:00:00Z', data: { requestSeq: 1, steerSeq: 1 } };

beforeEach(() => {
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation(fn => { notify = fn; return () => {}; });
  mocks.hubView.mockResolvedValue({ root: 'root', agents: [{ sessionId: 'root', runId: 'run', revision: 1 }], tasks: [], cursor: 9 });
  mocks.startHubEvents.mockResolvedValue(1);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.controlHub.mockResolvedValue({ status: 'accepted', verb: 'steer', note: 'queued' });
  mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: '', hasMore: false });
});
afterEach(() => vi.useRealTimers());

it('does not count replay of the same durable applied event as a new occurrence', async () => {
  vi.useFakeTimers();
  const { result } = renderHook(() => useAgentHub('root', copy.en));
  await advance(0);
  deliver(1, { opened: true, cursor: 'c1' });
  await advance(150);
  await act(async () => { await result.current.steer('root', 'old'); });
  mocks.eventsHistory.mockResolvedValueOnce({ events: [applied], nextCursor: 'c2', hasMore: false });
  await advance(30000);
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown']);
  await act(async () => { await result.current.steer('root', 'new'); });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown','queued']);
  deliver(2, { cursor: 'c2', events: [applied] });
  expect(result.current.steers.map(s => s.status)).toEqual(['unknown','queued']);
});

it('stops background subscribe attempts after the retry budget is exhausted', async () => {
  vi.useFakeTimers();
  mocks.startHubEvents.mockRejectedValue(new Error('transport stays unavailable'));
  const { unmount } = renderHook(() => useAgentHub('root', copy.en));
  await advance(600000);
  const atTenMinutes = mocks.startHubEvents.mock.calls.length;
  await advance(600000);
  const atTwentyMinutes = mocks.startHubEvents.mock.calls.length;
  unmount();
  await advance(60000);
  expect(mocks.startHubEvents).toHaveBeenCalledTimes(atTwentyMinutes);
  expect(atTwentyMinutes, `attempts after 10 and 20 min: ${atTenMinutes}, ${atTwentyMinutes}`).toBe(atTenMinutes);
});

it('a successful delete hides a matching stale live row even if state refresh has not arrived', async () => {
  const removed = { id: 'deleted', goal: 'deleted', status: 'completed', createdAt: '2026-12-03T00:00:00Z', updatedAt: '2026-12-03T00:00:00Z' };
  mocks.listSessions.mockResolvedValue({ sessions: [removed] });
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: '/fixture', live: [removed] }));
  await waitFor(() => expect(result.current.status).toBe('ready'));
  act(() => result.current.forget([removed.id]));
  expect(result.current.sessions.map(s => s.id)).toEqual([]);
});

it('an A dialog is invalidated by switching the open Workspace to B even if its target prop remains', async () => {
  mocks.inspectSessionWorktree.mockResolvedValue({ sessionId: 's1', runtime: { kind: 'local' } });
  mocks.deleteSession.mockResolvedValue({ result: {} });
  const target = { sessionId: 's1', mode: 'delete' as const, workspace: '/project-a' };
  const props = { target, labels: copy.en, onClose: vi.fn(), onCompleted: vi.fn() };
  const view = render(createElement(WorktreeCleanupDialog, { ...props, workspace: '/project-a' }));
  await screen.findByRole('button', { name: copy.en.deleteSessionSafe });
  view.rerender(createElement(WorktreeCleanupDialog, { ...props, workspace: '/project-b' }));
  const stale = screen.queryByRole('button', { name: copy.en.deleteSessionSafe });
  if (stale) fireEvent.click(stale);
  expect(mocks.deleteSession).not.toHaveBeenCalled();
});
