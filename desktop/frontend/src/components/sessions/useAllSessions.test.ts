import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { Session, SessionMembershipEntry } from "../../types";
import { SESSIONS_MAX, useAllSessions } from "./useAllSessions";

const mocks = vi.hoisted(() => ({ listSessions: vi.fn(), confirmSessionMembership: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const session = (index: number): Session => ({
  id: `s${index}`, createdAt: "", updatedAt: new Date(Date.UTC(2026, 0, 1) - index * 1000).toISOString(), goal: "g", status: "completed",
});

// Pages of the given sizes (the Host may end a page short of its row count); the last carries no token.
function pages(sizes: number[], more = false) {
  let next = 0;
  const all = sizes.map((size, index) => {
    const rows = Array.from({ length: size }, () => session(next++));
    const last = index === sizes.length - 1;
    return { sessions: rows, nextPageToken: last && !more ? undefined : `t${index + 1}` };
  });
  mocks.listSessions.mockImplementation(async (_limit: number, token: string) => all[token ? Number(token.slice(1)) : 0]);
}

beforeEach(() => vi.resetAllMocks());

// HB-D15: capped says rows were dropped or Core has more, whatever the pages' sizes.
it.each([
  ["exactly the bound, no next token", [...Array(25).fill(199), 25], false, false],
  ["a last page crossing the bound, no next token", [...Array(25).fill(199), 35], false, true],
  ["the bound reached with a next token", Array(25).fill(200), true, true],
])("%s", async (_name, sizes, more, capped) => {
  pages(sizes as number[], more as boolean);
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: "/repo", live: [] }));
  await waitFor(() => expect(result.current.status).toBe("ready"));
  expect(result.current.sessions).toHaveLength(SESSIONS_MAX);
  expect(result.current.capped).toBe(capped);
});

it("prunes only explicitly absent rows omitted from a stitched page scan", async () => {
  const original = [session(0), session(1), session(2), session(3)];
  const live: Session[] = [];
  mocks.listSessions.mockResolvedValueOnce({ sessions: original })
    .mockResolvedValueOnce({ sessions: [session(4)], nextPageToken: "next" })
    .mockResolvedValueOnce({ sessions: [session(5)] });
  const membership = Promise.withResolvers<SessionMembershipEntry[]>();
  mocks.confirmSessionMembership.mockReturnValueOnce(membership.promise);
  const { result } = renderHook(() => useAllSessions({ enabled: true, workspace: "/repo", workspaceGeneration: 9, live }));
  await waitFor(() => expect(result.current.sessions).toEqual(original));
  act(() => result.current.reload());
  await waitFor(() => expect(mocks.confirmSessionMembership).toHaveBeenCalledWith(9, ["s0", "s1", "s2", "s3"]));
  expect(result.current.sessions.map((row) => row.id)).toEqual(["s0", "s1", "s2", "s3", "s4", "s5"]);
  await act(async () => membership.resolve([
    { sessionId: "s0", status: "absent" },
    { sessionId: "s1", status: "present", resourceRevision: "revision" },
    { sessionId: "s2", status: "fenced" },
    { sessionId: "s3", status: "unknown" },
  ]));
  expect(result.current.sessions.map((row) => row.id)).toEqual(["s1", "s2", "s3", "s4", "s5"]);
});

it.each([
  ["a failed proof", new Error("permission denied")],
  ["an invalid proof", [{ sessionId: "s0", status: "absent" }, { sessionId: "s1", status: "fenced", resourceRevision: "invalid" }]],
])("keeps former live rows after %s", async (_name, proof) => {
  const original = [session(0), session(1)];
  mocks.listSessions.mockResolvedValueOnce({ sessions: original });
  const membership = Promise.withResolvers<unknown>();
  mocks.confirmSessionMembership.mockReturnValueOnce(membership.promise);
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: "/repo", workspaceGeneration: 9, live }), {
    initialProps: { live: original },
  });
  await waitFor(() => expect(result.current.status).toBe("ready"));
  rerender({ live: [] });
  await waitFor(() => expect(mocks.confirmSessionMembership).toHaveBeenCalledWith(9, ["s0", "s1"]));
  await act(async () => {
    if (proof instanceof Error) membership.reject(proof);
    else membership.resolve(proof);
  });
  expect(result.current.sessions).toEqual(original);
});

it("confirms bounded batches and does not resurrect a proved absence when another row is forgotten", async () => {
  const original = Array.from({ length: 52 }, (_, index) => session(index));
  const stalePage = original.slice(0, 51);
  mocks.listSessions.mockResolvedValueOnce({ sessions: original });
  mocks.confirmSessionMembership.mockImplementation(async (_generation: number, ids: string[]): Promise<SessionMembershipEntry[]> =>
    ids.map((sessionId) => sessionId === "s50" ? { sessionId, status: "absent" } : { sessionId, status: "fenced" }));
  const { result, rerender } = renderHook(({ live }) => useAllSessions({ enabled: true, workspace: "/repo", workspaceGeneration: 9, live }), {
    initialProps: { live: original },
  });
  await waitFor(() => expect(result.current.status).toBe("ready"));
  rerender({ live: [original[51]] });
  await waitFor(() => expect(result.current.sessions).not.toContainEqual(original[50]));
  expect(mocks.confirmSessionMembership.mock.calls.map(([, ids]) => ids)).toEqual([
    stalePage.slice(0, 50).map((row) => row.id), ["s50"],
  ]);
  act(() => result.current.forget(["s0"]));
  expect(result.current.sessions).toEqual(original.filter((row) => row.id !== "s0" && row.id !== "s50"));
});

it("ignores a late absence after reopening the same workspace under a new owner", async () => {
  const original = [session(0)];
  mocks.listSessions.mockResolvedValue({ sessions: original });
  const membership = Promise.withResolvers<SessionMembershipEntry[]>();
  mocks.confirmSessionMembership.mockReturnValueOnce(membership.promise);
  const { result, rerender } = renderHook(({ live, generation }) => useAllSessions({ enabled: true, workspace: "/repo", workspaceGeneration: generation, live }), {
    initialProps: { live: original, generation: 9 },
  });
  await waitFor(() => expect(result.current.status).toBe("ready"));
  rerender({ live: [], generation: 9 });
  await waitFor(() => expect(mocks.confirmSessionMembership).toHaveBeenCalledTimes(1));
  rerender({ live: original, generation: 10 });
  await waitFor(() => expect(result.current.status).toBe("ready"));
  await act(async () => membership.resolve([{ sessionId: "s0", status: "absent" }]));
  expect(result.current.sessions).toEqual(original);
});
