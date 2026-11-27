import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";
import { EditingPanel } from "./EditingPanel";

const mocks = vi.hoisted(() => ({
  writeLeases: vi.fn(),
  releaseWriteLease: vi.fn(),
  acquireWriteLease: vi.fn(),
  fileRevision: vi.fn(),
  editDiff: vi.fn(),
  editSnapshot: vi.fn(),
  runtimeEventDetails: vi.fn(),
}));

let emit: ((event: RuntimeEvent) => void) | undefined;

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
  onRuntimeEvent: (callback: (event: RuntimeEvent) => void) => { emit = callback; return () => { emit = undefined; }; },
}));

const labels = copy.en;

function deliver(type: string, data: Record<string, unknown>): void {
  act(() => emit?.({ type, sessionId: "s1", at: "2026-11-11T00:00:00Z", seq: 1, data } as RuntimeEvent));
}

describe("EditingPanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    emit = undefined;
    mocks.writeLeases.mockResolvedValue([{
      root: "/w", target: "/w/a.txt", holder: "session-b", prefix: false,
      acquiredAt: "2026-11-11T00:00:00Z", expires: "2026-11-11T00:10:00Z",
    }]);
    mocks.releaseWriteLease.mockResolvedValue(undefined);
    mocks.fileRevision.mockResolvedValue("y4w25hhj");
    mocks.editDiff.mockResolvedValue("--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-alpha\n+beta\n");
  });

  it("lists the live leases with holder and expiry", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    expect(await screen.findByText(/session-b/)).toBeTruthy();
    expect(screen.getByText(/Expires/)).toBeTruthy();
  });

  it("releases a lease through Core", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    await userEvent.click(await screen.findByRole("button", { name: labels.editingRelease }));
    await waitFor(() => expect(mocks.releaseWriteLease).toHaveBeenCalledWith({ path: "/w/a.txt", holder: "session-b" }));
  });

  it("shows a committed edit with both revisions and its diff", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    deliver("edit.committed", { path: "a.txt", oldRev: "aaaa1111", newRev: "y4w25hhj", actor: "session-a", tool: "write_file" });
    expect(await screen.findByText(/aaaa1111 → y4w25hhj/)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: new RegExp(labels.editingCommit) }));
    await waitFor(() => expect(mocks.editDiff).toHaveBeenCalledWith("a.txt", "aaaa1111", "y4w25hhj"));
    expect(await screen.findByText(/\+\+ b\/a\.txt/)).toBeTruthy();
  });

  it("shows a conflict with its code, hint and holder", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    deliver("edit.conflict", {
      path: "a.txt", code: "lease_conflict", hint: "a write lease is held until 00:10", holder: "session-b",
      currentRev: "y4w25hhj", actor: "session-a", tool: "write_file", rev: "aaaa1111",
    });
    expect((await screen.findAllByText(/lease_conflict/)).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/a write lease is held until 00:10/).length).toBeGreaterThan(0);
    expect((screen.getAllByText(/session-b/)).length).toBeGreaterThan(0);
  });

  it("reads a file revision on request", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    await userEvent.type(screen.getByLabelText(labels.editingRevisionLookup), "a.txt");
    await userEvent.click(screen.getByRole("button", { name: labels.editingRevisionLookup }));
    expect(await screen.findByText(/y4w25hhj/)).toBeTruthy();
  });

  it("ignores another session's edit events", async () => {
    render(<EditingPanel sessionId="s1" labels={labels} />);
    act(() => emit?.({ type: "edit.committed", sessionId: "other", at: "2026-11-11T00:00:00Z", seq: 2, data: { path: "b.txt" } } as RuntimeEvent));
    expect(screen.getByText(labels.editingEmptyEvents)).toBeTruthy();
  });
});