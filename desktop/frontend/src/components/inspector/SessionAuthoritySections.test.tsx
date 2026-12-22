import { act, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { resetContextGraphStore, setContextGraphOwner } from "../../lib/context-graph-store";
import { copy } from "../../lib/i18n/app-copy";
import type { SessionContextWindow, SessionVerification } from "../../types";
import { ContextWindowSection, VerificationSection } from "./SessionAuthoritySections";

const bridge = vi.hoisted(() => ({ sessionContextWindow: vi.fn(), verification: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge }));

const labels = copy.en;
const props = { sessionId: "s1", events: [], labels };
const exact = (tokens: number) => ({ quality: "exact" as const, tokens });
const unknown = { quality: "unknown" as const, tokens: null };
const windowView: SessionContextWindow = {
  scope: { workspaceId: "w1", sessionId: "s1" }, capturedAt: "2026-12-18T10:00:00Z", observationId: "obs1",
  sampleStatus: "available", answeredSeq: "7", projectionMode: "full", sampleRelation: "current_window",
  modelContextLimit: exact(200), limitSource: "configured", outputReserve: exact(80), effectiveMargin: exact(20),
  usableLimit: exact(100), used: exact(50), occupancy: 0.5,
  segments: [
    { kind: "system", ...exact(5) }, { kind: "state", ...exact(15) },
    { kind: "tools", ...exact(0) }, { kind: "history", ...exact(30) },
  ],
  lastReset: null, lastCompaction: null,
};
const verification: SessionVerification = {
  scope: windowView.scope, recordStatus: "passed", freshness: "stale", verifiedNow: false,
  claims: { required: 3, confirmed: 1, stale: 1, unsettled: 1, rejected: 0, complete: false },
};

beforeEach(() => {
  bridge.sessionContextWindow.mockReset();
  bridge.verification.mockReset();
  resetContextGraphStore();
});

describe("answered request context window", () => {
  it("shows the Host's occupancy, usable budget, and the exact four-way split, including zero", async () => {
    bridge.sessionContextWindow.mockResolvedValueOnce(windowView);
    const { container } = render(<ContextWindowSection {...props} />);
    expect(await screen.findByText("50% of the usable window occupied · Exact")).toBeVisible();
    expect(screen.getByText("50 / 100 tokens (used / usable)")).toBeVisible();
    expect(Array.from(container.querySelectorAll<HTMLElement>(".ctx-window-track span"), (segment) => segment.style.width))
      .toEqual(["5%", "15%", "0%", "30%"]);
    for (const [kind, tokens] of [["System", 5], ["State", 15], ["Tools", 0], ["History", 30]]) {
      expect(screen.getByText(kind).parentElement).toHaveTextContent(`${tokens} · Exact`);
    }
  });

  it("does not derive occupancy from a prior window or fill unknown token counts with zeros", async () => {
    bridge.sessionContextWindow.mockResolvedValueOnce({
      ...windowView, occupancy: undefined, sampleRelation: "prior_window",
      used: { quality: "estimated", tokens: 50 },
      segments: windowView.segments.map((segment) => segment.kind === "tools" ? { ...segment, ...unknown } : segment),
    });
    const { container } = render(<ContextWindowSection {...props} />);
    expect(await screen.findByText(labels.ctxWindowOccupancyUnknown)).toBeVisible();
    expect(screen.getByText(labels.ctxWindowPrior)).toBeVisible();
    expect(screen.getByText("Tools").parentElement).toHaveTextContent("Unknown");
    expect(container.querySelector(".ctx-window-track")).toBeNull();
    expect(screen.queryByText(/50%/)).toBeNull();
    expect(screen.queryByText("0 · Exact")).toBeNull();
  });
});

describe("session verification", () => {
  it("shows the current authority verdict separately from a stale passed record; offers no write action", async () => {
    bridge.verification.mockResolvedValueOnce(verification);
    render(<VerificationSection {...props} />);
    const verdict = await screen.findByText("Not verified now");
    const section = within(verdict.closest("section")!);
    expect(section.getByText("Latest record: Passed, Stale")).toBeVisible();
    expect(section.getByText(/1 \/ 3 required claims confirmed/)).toBeVisible();
    expect(section.getAllByRole("button")).toEqual([section.getByRole("button", { name: labels.runtimeRefresh })]);
  });

  it("does not show a previous owner's late verdict for the same session ID", async () => {
    setContextGraphOwner("/same", 1);
    const old = Promise.withResolvers<SessionVerification>();
    bridge.verification.mockReturnValueOnce(old.promise)
      .mockResolvedValueOnce({ ...verification, recordStatus: "unknown", freshness: "unknown", verifiedNow: null });
    render(<VerificationSection {...props} />);
    act(() => setContextGraphOwner("/same", 2));
    expect(await screen.findByText("Current verification is unknown")).toBeVisible();
    await act(async () => old.resolve({ ...verification, verifiedNow: true }));
    expect(screen.queryByText("Verified now")).toBeNull();
    expect(screen.getByText("Current verification is unknown")).toBeVisible();
  });
});
