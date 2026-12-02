import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Session, SessionPage } from "../../types";
import { SESSIONS_MAX, useAllSessions } from "./useAllSessions";

const mocks = vi.hoisted(() => ({ listSessions: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { listSessions: mocks.listSessions } }));

const session = (id: string, minute: number): Session => ({
  id,
  createdAt: new Date(Date.UTC(2026, 0, 1, 0, minute)).toISOString(),
  updatedAt: new Date(Date.UTC(2026, 0, 1, 0, minute)).toISOString(),
  goal: `Goal ${id}`,
  status: "completed",
});

describe("SR-07: session pagination tombstones and post-merge 5,000 cap", () => {
  beforeEach(() => mocks.listSessions.mockReset());

  // Sol probe #1: forget(deleted) running mid-pagination must prevent page 1's deleted row from
  // resurrecting when page 2 resolves and commits fetched state.
  it("never resurrects a session forgotten while multi-page listing is in flight", async () => {
    const page2 = Promise.withResolvers<SessionPage>();
    mocks.listSessions
      .mockResolvedValueOnce({ sessions: [session("deleted", 2)], nextPageToken: "next" })
      .mockReturnValueOnce(page2.promise);

    const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: "/repo", live: [] }));
    await waitFor(() => expect(mocks.listSessions).toHaveBeenCalledTimes(2));

    // Deletion finishes while page 2 is still in flight.
    act(() => result.current.forget(["deleted"]));

    await act(async () => {
      page2.resolve({ sessions: [session("kept", 1)] });
    });
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["kept"]);
  });

  // Sol probe #3: merging live sessions with 5,000 fetched sessions must enforce SESSIONS_MAX AFTER
  // merge and mark capped=true when the merged set exceeds 5,000.
  it("enforces SESSIONS_MAX and sets capped=true after merging live sessions over a full 5,000 fetch", async () => {
    const fetched = Array.from({ length: SESSIONS_MAX }, (_, idx) => session(`f-${idx}`, SESSIONS_MAX - idx));
    mocks.listSessions.mockImplementation(async (_limit: number, token: string) => {
      const start = token ? Number(token) : 0;
      const chunk = fetched.slice(start, start + 200);
      const next = start + chunk.length;
      return { sessions: chunk, nextPageToken: next < fetched.length ? String(next) : undefined };
    });

    const { result, rerender } = renderHook(
      ({ live }) => useAllSessions({ enabled: true, workspace: "/repo", live }),
      { initialProps: { live: [] as Session[] } },
    );

    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX);
    expect(result.current.capped).toBe(false);

    // A brand-new live session arrives, pushing merged total to 5,001 -> must stay <= 5,000 and set capped=true!
    rerender({ live: [session("new-live-row", SESSIONS_MAX + 10)] });
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX);
    expect(result.current.sessions[0].id).toBe("new-live-row");
    expect(result.current.capped).toBe(true);
  });

  // Boundary matrix: 4,999 + 1 live = 5,000 (not capped); 4,999 + 2 live = 5,000 (capped);
  // short incomplete page with nextPageToken; stale cache preserved on reload failure; workspace switch isolation.
  it("handles 4999/5000/5001 boundaries, reload failure stale cache, and workspace switch isolation", async () => {
    const rows = Array.from({ length: SESSIONS_MAX - 1 }, (_, idx) => session(`b-${idx}`, SESSIONS_MAX - idx));
    mocks.listSessions.mockImplementation(async (_limit: number, token: string) => {
      const start = token ? Number(token) : 0;
      // Deliberately short pages (150 items < SESSIONS_PAGE) to prove nextPageToken, not page length, ends paging.
      const chunk = rows.slice(start, start + 150);
      const next = start + chunk.length;
      return { sessions: chunk, nextPageToken: next < rows.length ? String(next) : undefined };
    });

    const { result, rerender } = renderHook(
      ({ workspace, live }) => useAllSessions({ enabled: true, workspace, live }),
      { initialProps: { workspace: "/repo-a", live: [] as Session[] } },
    );

    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX - 1);
    expect(result.current.capped).toBe(false);

    // 4999 + 1 new live = 5000, still not capped.
    rerender({ workspace: "/repo-a", live: [session("live-1", SESSIONS_MAX + 1)] });
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX);
    expect(result.current.capped).toBe(false);

    // 4999 + 2 new live = 5001 -> sliced to 5000 and capped=true.
    rerender({
      workspace: "/repo-a",
      live: [session("live-2", SESSIONS_MAX + 2), session("live-1", SESSIONS_MAX + 1)],
    });
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX);
    expect(result.current.capped).toBe(true);

    // Reload failure keeps previous fetched data as stale instead of wiping it.
    mocks.listSessions.mockRejectedValueOnce(new Error("transient list failure"));
    act(() => result.current.reload());
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.stale).toBe(true);
    expect(result.current.sessions).toHaveLength(SESSIONS_MAX);

    // Workspace switch clears old workspace rows and tombstones cleanly.
    mocks.listSessions.mockResolvedValueOnce({ sessions: [session("ws-b-only", 1)] });
    rerender({ workspace: "/repo-b", live: [] });
    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["ws-b-only"]);
    expect(result.current.capped).toBe(false);
    expect(result.current.stale).toBe(false);
  });
});
