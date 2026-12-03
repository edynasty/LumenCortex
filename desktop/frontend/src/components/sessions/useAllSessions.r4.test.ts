import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TOMBSTONE_MAX, useAllSessions } from "./useAllSessions";
import type { Session } from "../../types";

const mocks = vi.hoisted(() => ({
  listSessions: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: {
    listSessions: mocks.listSessions,
  },
}));

const makeSession = (id: string): Session => ({
  id,
  goal: id,
  status: "completed",
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
});

beforeEach(() => {
  vi.resetAllMocks();
  mocks.listSessions.mockResolvedValue({ sessions: [] });
});

describe("R4 Workpack E (R3-SOL-06) — Safe tombstone reconciliation and bounded capacity eviction", () => {
  it("does not evict a tombstone when an optimistic live prune is followed by a returning stale live row and empty reload", async () => {
    const stale = [makeSession("deleted")];
    const { result, rerender } = renderHook(
      ({ live }) => useAllSessions({ enabled: true, workspace: "/ws-a", live }),
      { initialProps: { live: stale } },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["deleted"]);

    act(() => result.current.forget(["deleted"]));
    expect(result.current.sessions).toEqual([]);

    // Optimistic prune removes row temporarily, then stale state read brings it back!
    rerender({ live: [] });
    rerender({ live: stale });
    expect(result.current.sessions).toEqual([]);

    // Authoritative full reload returns empty: tombstone MUST NOT be evicted while live still has it!
    await act(async () => {
      result.current.reload();
    });
    await waitFor(() => expect(mocks.listSessions).toHaveBeenCalledTimes(2));
    expect(result.current.sessions).toEqual([]);
  });

  it("never evicts an active tombstone still present in stale live when TOMBSTONE_MAX inactive entries are forgotten", async () => {
    const stale = [makeSession("deleted")];
    const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: "/ws-a", live: stale }));
    await waitFor(() => expect(result.current.status).toBe("ready"));

    act(() => result.current.forget(["deleted"]));
    expect(result.current.sessions).toEqual([]);

    // Flood TOMBSTONE_MAX (2000) other IDs not in live/fetched -> must evict inactive ones, NEVER "deleted"!
    act(() => result.current.forget(Array.from({ length: TOMBSTONE_MAX }, (_, i) => `gone-${i}`)));
    expect(result.current.sessions).toEqual([]);
  });

  it("invalidates untrusted stale live projection and triggers authoritative reload if active tombstones exceed TOMBSTONE_MAX", async () => {
    // All TOMBSTONE_MAX + 1 rows are present in stale live!
    const hugeStaleLive = Array.from({ length: TOMBSTONE_MAX + 1 }, (_, i) => makeSession(`live-del-${i}`));
    const { result, rerender } = renderHook(
      ({ live, liveRevision }) => useAllSessions({ enabled: true, workspace: "/ws-a", live, liveRevision }),
      { initialProps: { live: hugeStaleLive, liveRevision: 1 } },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.length).toBe(TOMBSTONE_MAX + 1);

    // Forget all TOMBSTONE_MAX + 1 rows -> exceeds TOMBSTONE_MAX even among active rows!
    // Must invalidate the untrusted stale live projection & trigger reload rather than resurrecting row 0!
    await act(async () => {
      result.current.forget(hugeStaleLive.map((s) => s.id));
    });
    expect(result.current.sessions).toEqual([]);
    await waitFor(() => expect(mocks.listSessions).toHaveBeenCalledTimes(2));
    expect(result.current.sessions).toEqual([]);

    // Once a genuinely new live snapshot arrives without the deleted rows, new live rows render normally.
    const freshLive = [makeSession("brand-new")];
    rerender({ live: freshLive, liveRevision: 2 });
    expect(result.current.sessions.map((s) => s.id)).toEqual(["brand-new"]);
  });

  it("evicts reconciled tombstones once live truly drops the ID and a post-delete complete reload finishes with no older loads", async () => {
    const initialLive = [makeSession("deleted"), makeSession("kept")];
    mocks.listSessions
      .mockResolvedValueOnce({ sessions: initialLive })
      .mockResolvedValueOnce({ sessions: [makeSession("kept")] });

    const { result, rerender } = renderHook(
      ({ live }) => useAllSessions({ enabled: true, workspace: "/ws-a", live }),
      { initialProps: { live: initialLive } },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["deleted", "kept"]);

    act(() => result.current.forget(["deleted"]));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["kept"]);

    // Live updates to remove "deleted" AND a post-delete complete reload omits "deleted".
    rerender({ live: [makeSession("kept")] });
    await act(async () => {
      result.current.reload();
    });
    await waitFor(() => expect(mocks.listSessions).toHaveBeenCalledTimes(2));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["kept"]);
  });

  it("preserves tombstones across A -> B -> A workspace switches and isolates cross-workspace forget", async () => {
    const staleA = [makeSession("deleted-a"), makeSession("stay-a")];
    const liveB = [makeSession("stay-b")];
    mocks.listSessions.mockResolvedValue({ sessions: [] });

    const { result, rerender } = renderHook(
      ({ ws, live }) => useAllSessions({ enabled: true, workspace: ws, live }),
      { initialProps: { ws: "/ws-a", live: staleA } },
    );
    await waitFor(() => expect(result.current.status).toBe("ready"));
    act(() => result.current.forget(["deleted-a"]));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["stay-a"]);

    // Switch A -> B -> A with staleA still carrying deleted-a.
    rerender({ ws: "/ws-b", live: liveB });
    await waitFor(() => expect(result.current.sessions.map((s) => s.id)).toEqual(["stay-b"]));

    rerender({ ws: "/ws-a", live: staleA });
    await waitFor(() => expect(result.current.sessions.map((s) => s.id)).toEqual(["stay-a"]));
  });
});
