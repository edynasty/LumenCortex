import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { Session } from "../../types";
import { SESSIONS_MAX, useAllSessions } from "./useAllSessions";

const mocks = vi.hoisted(() => ({ listSessions: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { listSessions: mocks.listSessions } }));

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

beforeEach(() => mocks.listSessions.mockReset());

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
