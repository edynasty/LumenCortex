import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { Session, WorkspaceState } from "../../types";
import { beginWorkspaceUpdate, useWorkspaceController } from "./useWorkspaceController";

// OPUS-R5-A01: full snapshots and local patches keep separate commit boundaries.
const m = vi.hoisted(() => ({ state: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: m }));

const row = (status: string, updatedAt: string): Session => ({ id: "s1", goal: "g", status, createdAt: "2026-12-03T00:00:00Z", updatedAt });
const running: WorkspaceState = { workspace: "/a", workspaceGeneration: 1, sessions: [row("running", "2026-12-03T00:00:01Z")], activeRuns: [{ sessionId: "s1", runId: "r1", sessionEpoch: "1" }] };
const patchRow = (session: Session) => (current: WorkspaceState): WorkspaceState => ({
  ...current,
  sessions: current.sessions.map((item) => item.id === session.id ? session : item),
});

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
});

async function mount() {
  m.state.mockResolvedValueOnce(running);
  const hook = renderHook(() => useWorkspaceController({ setError: () => {} }));
  await waitFor(() => expect(hook.result.current.state).toEqual(running));
  return hook;
}

it("installs a snapshot that completes after a newer one-row patch, with the patch applied on top", async () => {
  const { result } = await mount();
  const snapshot = beginWorkspaceUpdate(result.current.setState);
  const patch = beginWorkspaceUpdate(result.current.setState);
  const interrupted = row("interrupted", "2026-12-03T00:00:09Z");
  act(() => { expect(patch(patchRow(interrupted))).toBe(true); });
  act(() => { expect(snapshot({ ...running, sessions: [row("running", "2026-12-03T00:00:01Z"), { ...interrupted, id: "s2" }], activeRuns: [] })).toBe(true); });
  expect(result.current.state.activeRuns).toEqual([]);
  expect(result.current.state.sessions.map((session) => [session.id, session.status])).toEqual([["s1", "interrupted"], ["s2", "interrupted"]]);
});

it("never replaces a session row with one Core reports as older, in either completion order", async () => {
  const { result } = await mount();
  const newer = row("running", "2026-12-03T00:00:10Z");
  const older = row("interrupted", "2026-12-03T00:00:09Z");
  const snapshot = beginWorkspaceUpdate(result.current.setState);
  const patch = beginWorkspaceUpdate(result.current.setState);
  act(() => { snapshot({ ...running, sessions: [newer], activeRuns: [{ sessionId: "s1", runId: "r2", sessionEpoch: "2" }] }); });
  act(() => { expect(patch(patchRow(older))).toBe(true); });
  expect(result.current.state.sessions[0]).toEqual(newer);

  const late = beginWorkspaceUpdate(result.current.setState);
  act(() => { result.current.setState(patchRow(row("completed", "2026-12-03T00:00:11Z"))); });
  act(() => { expect(late({ ...running, sessions: [newer], activeRuns: [] })).toBe(true); });
  expect(result.current.state.sessions[0]?.status).toBe("completed");
});

it("keeps at most 64 patches to apply again; an older snapshot is rejected rather than installed without one", async () => {
  const { result } = await mount();
  const withinCap = beginWorkspaceUpdate(result.current.setState);
  act(() => { for (let n = 0; n < 64; n++) result.current.setState(patchRow(row(`p${n}`, ""))); });
  act(() => { expect(withinCap({ ...running, activeRuns: [] })).toBe(true); });
  expect(result.current.state.sessions[0]?.status).toBe("p63");

  const beyondCap = beginWorkspaceUpdate(result.current.setState);
  act(() => { for (let n = 0; n < 65; n++) result.current.setState(patchRow(row(`q${n}`, ""))); });
  act(() => { expect(beyondCap({ ...running, activeRuns: [] })).toBe(false); });
  expect(result.current.state.sessions[0]?.status).toBe("q64");
});

it.each([
  ["inside one millisecond", "2026-12-03T00:00:01.1231Z", "2026-12-03T00:00:01.1239Z"],
  ["last nanosecond digit", "2026-12-03T00:00:01.123456788Z", "2026-12-03T00:00:01.123456789Z"],
  ["whole second to first nanosecond", "2026-12-03T00:00:01Z", "2026-12-03T00:00:01.000000001Z"],
  ["variable fraction width", "2026-12-03T00:00:01.1Z", "2026-12-03T00:00:01.12Z"],
  ["second roll-over", "2026-12-03T00:00:01.999999999Z", "2026-12-03T00:00:02Z"],
  ["minute roll-over", "2026-12-03T00:00:59.999999999Z", "2026-12-03T00:01:00Z"],
  ["date roll-over", "2026-12-03T23:59:59.999999999Z", "2026-12-04T00:00:00Z"],
  ["opposite offsets crossing UTC midnight", "2026-12-04T05:44:59.999999999+05:45", "2026-12-03T20:30:00-03:30"],
  ["negative epoch", "1969-12-31T23:59:59.999999999Z", "1970-01-01T00:00:00Z"],
])("compares newer and older rows in both directions: %s", async (_case, earlier, later) => {
  const { result } = await mount();
  const newest = row("running", later);
  const earlierRow = row("waiting", earlier);
  const snapshot = beginWorkspaceUpdate(result.current.setState);
  act(() => { snapshot({ ...running, sessions: [earlierRow] }); });
  expect(result.current.state.sessions[0]).toEqual(earlierRow);
  act(() => result.current.setState(patchRow(newest)));
  expect(result.current.state.sessions[0]).toEqual(newest);
  act(() => result.current.setState(patchRow(row("interrupted", earlier))));
  expect(result.current.state.sessions[0]).toEqual(newest);
});

it.each([
  ["identical timestamps", "2026-12-03T00:00:01.123456789Z", "2026-12-03T00:00:01.123456789Z"],
  ["trailing fractional zeros", "2026-12-03T00:00:01.1Z", "2026-12-03T00:00:01.100Z"],
  ["offset and fraction spelling", "2026-12-03T00:00:01Z", "2026-12-02T20:30:01.000-03:30"],
  ["explicit zero offset", "2026-12-03T00:00:01+00:00", "2026-12-03T00:00:01Z"],
])("keeps the patch for equal instants: %s", async (_case, baseTime, patchTime) => {
  const { result } = await mount();
  const patch = row("interrupted", patchTime);
  act(() => {
    result.current.setState(patchRow(row("running", baseTime)));
    result.current.setState(patchRow(patch));
  });
  expect(result.current.state.sessions[0]).toEqual(patch);
});

it.each([
  ["missing", undefined],
  ["empty", ""],
  ["malformed", "not a timestamp"],
  ["no offset", "2030-01-01T00:00:01"],
  ["invalid calendar date", "2030-02-29T00:00:01Z"],
  ["24:00 rolls into the next day in Date.parse", "2030-01-01T24:00:00Z"],
  ["invalid offset minutes", "2030-01-01T00:00:01+00:60"],
  ["invalid offset hours", "2030-01-01T00:00:01+24:00"],
  ["fraction beyond Go DTO precision", "2030-01-01T00:00:01.1234567890Z"],
])("preserves patch fallback for unordered timestamps: %s", async (_case, value) => {
  const { result } = await mount();
  // Model an omitted field at the bridge without changing the production Session DTO.
  const unknown = row("waiting", value ?? "");
  if (value === undefined) delete (unknown as Partial<Session>).updatedAt;
  const valid = row("interrupted", "2026-12-02T23:59:59Z");
  act(() => result.current.setState(patchRow(unknown)));
  expect(result.current.state.sessions[0]).toEqual(unknown);
  act(() => result.current.setState(patchRow(valid)));
  expect(result.current.state.sessions[0]).toEqual(valid);
});
