import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { ProgramDebugState, ProgramDebugView } from "../../lib/program-debug-types";
import { ProgramDebugPanel } from "./ProgramDebugPanel";

const mocks = vi.hoisted(() => ({
  programDebugState: vi.fn(),
  programDebugGrant: vi.fn(),
  programDebugStart: vi.fn(),
  programDebugAttach: vi.fn(),
  programDebugControlWait: vi.fn(),
  programDebugStop: vi.fn(),
  programDebugTakeover: vi.fn(),
  programDebugBreakpoints: vi.fn(),
  programDebugExceptionFilters: vi.fn(),
  programDebugInspect: vi.fn(),
  programDebugEvaluate: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const session = {
  id: "debug-1", sessionId: "s1", adapterId: "lldb", state: "stopped", owner: "human", epoch: 2, threadId: 7,
  startedAt: "2026-11-11T00:00:00Z", deadline: "2026-11-11T00:01:00Z", droppedOutput: 0,
  exceptionFilters: ["throw"],
};

const state: ProgramDebugState = {
  adapters: [
    { id: "lldb", language: "c", available: true, version: "lldb-dap: LLVM", preset: true },
    { id: "delve", language: "go", available: false, reason: "dlv not found", preset: true },
  ],
  sessions: [session],
  grant: { enabled: true, allowAttach: true, allowEvaluate: true },
};

const frames: ProgramDebugView = { stackFrames: [{ id: 11, name: "main", line: 4, source: { path: "prog.c" } }], truncated: false };

function section(name: string): HTMLElement {
  return screen.getByRole("heading", { name }).closest("section") as HTMLElement;
}

async function stopped(): Promise<void> {
  render(<ProgramDebugPanel sessionId="s1" labels={labels} />);
  await waitFor(() => expect(screen.getByRole("button", { name: labels.agentDebugContinue })).not.toBeDisabled());
}

async function readStack(): Promise<void> {
  await userEvent.click(within(section(labels.programDebugThreads)).getByRole("button", { name: labels.runtimeRefresh }));
  await userEvent.click(await screen.findByRole("button", { name: /main 7/ }));
  await userEvent.click(await screen.findByRole("button", { name: /^main prog\.c:4$/ }));
}

describe("ProgramDebugPanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    mocks.programDebugState.mockResolvedValue(state);
    mocks.programDebugGrant.mockResolvedValue(undefined);
    mocks.programDebugControlWait.mockResolvedValue({
      session: { ...session, stopReason: "breakpoint" },
      stop: { reason: "breakpoint", threadId: 7, state: "stopped", topFrames: [{ id: 11, name: "main", line: 4, path: "prog.c" }] },
    });
    mocks.programDebugBreakpoints.mockResolvedValue({ path: "prog.c", exceptionFilters: ["throw"], breakpoints: [{ line: 4, verified: true }] });
    mocks.programDebugExceptionFilters.mockResolvedValue({ selected: [], supported: ["throw"] });
    mocks.programDebugInspect.mockImplementation(async (_control: unknown, kind: string) => {
      if (kind === "threads") return { threads: [{ id: 7, name: "main" }], truncated: false };
      if (kind === "stackTrace") return frames;
      if (kind === "scopes") return { scopes: [{ name: "Locals", variablesReference: 12 }], truncated: false };
      return { variables: [{ name: "x", value: "41", type: "int", variablesReference: 0 }], truncated: false };
    });
    mocks.programDebugEvaluate.mockResolvedValue({ expression: "x", value: "41" });
    mocks.programDebugStop.mockResolvedValue({ session: { ...session, state: "closed" }, cleanup: "disconnect" });
  });

  it("shows adapter availability, the version and the reason an adapter is unavailable", async () => {
    render(<ProgramDebugPanel sessionId="s1" labels={labels} />);
    expect(await screen.findByText(/lldb-dap: LLVM/)).toBeTruthy();
    expect(screen.getByText(/dlv not found/)).toBeTruthy();
    expect(screen.getByRole("button", { name: /delve/ })).toBeDisabled();
  });

  it("continues with wait semantics and reports the stop reason and frames", async () => {
    await stopped();
    await userEvent.click(screen.getByRole("button", { name: labels.agentDebugContinue }));
    await waitFor(() => expect(mocks.programDebugControlWait).toHaveBeenCalled());
    const [control, timeout, async] = mocks.programDebugControlWait.mock.calls[0];
    expect(control.action).toBe("continue");
    expect(timeout).toBe(10);
    expect(async).toBe(false);
    expect(await screen.findByText(new RegExp(labels.programDebugStopInfo))).toBeTruthy();
    expect(screen.getByText("prog.c:4")).toBeTruthy();
  });

  it("shows the adapter's breakpoint verification", async () => {
    await stopped();
    await userEvent.type(screen.getByLabelText(labels.programDebugSource), "prog.c");
    const line = screen.getByLabelText(labels.programDebugLine);
    await userEvent.clear(line);
    await userEvent.type(line, "4");
    await userEvent.click(screen.getByRole("button", { name: labels.programDebugBreakpoint }));
    expect(await screen.findByText(labels.programDebugBreakpointVerified)).toBeTruthy();
  });

  it("surfaces a stale reference instead of an empty variable list", async () => {
    await stopped();
    await userEvent.click(within(section(labels.programDebugThreads)).getByRole("button", { name: labels.runtimeRefresh }));
    await userEvent.click(await screen.findByRole("button", { name: /main 7/ }));
    mocks.programDebugInspect.mockResolvedValueOnce({ stale: true, truncated: false, variables: [] });
    await userEvent.click(await screen.findByRole("button", { name: /^main prog\.c:4$/ }));
    expect(await screen.findByText(labels.programDebugStale)).toBeTruthy();
  });

  it("reports evaluate not granted as a distinct state", async () => {
    await stopped();
    await readStack();
    mocks.programDebugEvaluate.mockResolvedValueOnce({ expression: "x = 1", value: "", notGranted: true });
    await userEvent.type(screen.getByLabelText(labels.programDebugWatch), "x = 1");
    await userEvent.click(screen.getByRole("button", { name: labels.programDebugInspect }));
    expect(await screen.findByText(labels.programDebugNotGranted)).toBeTruthy();
  });

  it("offers terminate and detach on the same wait path, and forwards the choice", async () => {
    await stopped();
    mocks.programDebugControlWait.mockResolvedValueOnce({
      session: { ...session, state: "closed" },
      stop: { reason: "detached", state: "closed", topFrames: [] },
    });
    await userEvent.click(screen.getByRole("button", { name: labels.programDebugDetach }));
    await waitFor(() => expect(mocks.programDebugControlWait).toHaveBeenCalled());
    const [control, , , terminateDebuggee] = mocks.programDebugControlWait.mock.calls.at(-1)!;
    expect(control.action).toBe("stop");
    expect(terminateDebuggee).toBe(false);
    expect(await screen.findByText(/detached/)).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: labels.programDebugStop }));
    await waitFor(() => expect(mocks.programDebugControlWait.mock.calls.at(-1)![3]).toBe(true));
  });

  it("renders a lost session with its error instead of an empty list", async () => {
    mocks.programDebugState.mockResolvedValue({ ...state, sessions: [{ ...session, state: "lost", error: "adapter exited" }] });
    render(<ProgramDebugPanel sessionId="s1" labels={labels} />);
    expect(await screen.findByText(/adapter exited/)).toBeTruthy();
    expect(screen.getByText(labels.programDebugLost, { exact: false })).toBeTruthy();
  });
});