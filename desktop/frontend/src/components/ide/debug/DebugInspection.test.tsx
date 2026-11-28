/*
 * The selected debug session's Variables and Call Stack against Core's inspection contract
 * (module-4-debug DESIGN §3.6): pages of 100 variables, a stale reference read again and said so,
 * and nothing from a stop presented as current once the program runs. Independent review D4-2a
 * (D42a-IR-F06–F08).
 */
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost, ProgramDebugSession, ProgramDebugState, ProgramDebugView } from "../../../lib/program-debug-types";
import { PROJECT_CHECKOUT } from "../../../workbench/store/types";
import { DebugView } from "./DebugView";
import { useDebugInspection } from "./useDebugInspection";

const mocks = vi.hoisted(() => ({ host: vi.fn(), state: vi.fn(), inspect: vi.fn() }));

vi.mock("../../../lib/bridge", () => ({
  bridge: { programDebugHost: mocks.host, programDebugState: mocks.state, programDebugInspect: mocks.inspect },
  onRuntimeEvent: () => () => undefined,
}));

const labels = copy.en;
const ROOT = "/repo";
const configured: ProgramDebugHost = { environment: false, discover: true, source: "setting", adapters: [{ id: "lldb", language: "c", available: true }] };
const paused: ProgramDebugSession = {
  id: "d1", sessionId: "s1", adapterId: "lldb", state: "stopped", owner: "human", epoch: 1, threadId: 1, stopEpoch: 1,
  stopReason: "breakpoint", startedAt: "", deadline: "", droppedOutput: 0,
};
const target = { sessionId: "s1", debugId: "d1", epoch: 1 };
const frames = [
  { id: 9, name: "main", line: 3, source: { path: `${ROOT}/main.c` } },
  { id: 10, name: "caller", line: 12, source: { path: `${ROOT}/caller.c` } },
];

function view() {
  return render(
    <DebugView
      workspace={ROOT}
      checkout={PROJECT_CHECKOUT}
      chatActive="s1"
      sessions={[{ id: "s1", createdAt: "", updatedAt: "", status: "idle", goal: "s1" }]}
      visible
      links={{ onOpenConversation: vi.fn(), onOpenSettings: vi.fn(), onReopenProject: vi.fn(), onCreateConversation: vi.fn(async () => "new") }}
      labels={labels}
      onOpenFile={() => {}}
    />,
  );
}

function stop(kind: string, reference: number, start = 0): ProgramDebugView {
  switch (kind) {
    case "threads": return { threads: [{ id: 1, name: "main" }], truncated: false };
    case "stackTrace": return { stackFrames: frames, truncated: false };
    case "scopes": return { scopes: [{ name: "Locals", variablesReference: 5 }], truncated: false };
    default: return { variables: [{ name: `v${reference}-${start}`, value: "1", type: "int", variablesReference: 0 }], truncated: false };
  }
}

beforeEach(() => {
  Object.values(mocks).forEach((mock) => mock.mockReset());
  mocks.host.mockResolvedValue(configured);
  mocks.state.mockResolvedValue({ adapters: [], sessions: [paused], grant: { enabled: true, allowAttach: false, allowEvaluate: false } } satisfies ProgramDebugState);
});

describe("Run and Debug inspection", () => {
  // D42a-IR-F06. Core reads at most 100 variables at a time (internal/debugger Inspect count ≤ 100) and
  // an adapter that pages answers exactly that many with nothing marked truncated: the rest of an array
  // must be reachable rather than silently missing.
  it("reads a scope's variables past the first 100 on request", async () => {
    mocks.inspect.mockImplementation(async (_target, kind: string, reference: number, start = 0) => {
      if (kind !== "variables") return stop(kind, reference);
      const count = start === 0 ? 100 : 1;
      return { variables: Array.from({ length: count }, (_, index) => ({ name: `item${start + index}`, value: String(start + index), type: "int", variablesReference: 0 })), truncated: false };
    });
    view();
    expect(await screen.findByRole("button", { name: /^item99/ })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: labels.rdMoreVariables }));
    expect(await screen.findByRole("button", { name: /^item100/ })).toBeInTheDocument();
    expect(mocks.inspect).toHaveBeenCalledWith(target, "variables", 5, 100, 100);
    expect(screen.queryByRole("button", { name: labels.rdMoreVariables })).toBeNull();
  });

  // D42a-IR-F07. A read that started at the stop and answers after the program ran on is the last
  // stop's content: it is never shown as current (not frozen) while the program runs.
  it("does not present a read that answers after the program resumed as current", async () => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => { release = resolve; });
    mocks.inspect.mockImplementation(async (_target, kind: string, reference: number) => {
      if (kind === "threads") await gate;
      return stop(kind, reference);
    });
    const { result, rerender } = renderHook(({ session }) => useDebugInspection("s1", session), { initialProps: { session: paused } });
    await waitFor(() => expect(mocks.inspect).toHaveBeenCalledWith(target, "threads", 0));
    rerender({ session: { ...paused, state: "running", stopEpoch: 2 } });
    await act(async () => { release(); await new Promise((resolve) => setTimeout(resolve, 0)); });
    expect(result.current.view.threads.length === 0 || result.current.view.frozen).toBe(true);
  });

  // D42a-IR-F08. DESIGN §3.6: a stale reference is read again and the view says the program moved on,
  // also when the reference was a frame the person picked.
  it("says the program moved on when a picked frame's reference was stale", async () => {
    mocks.inspect.mockImplementation(async (_target, kind: string, reference: number) => (kind === "scopes" && reference === 10 ? { stale: true, truncated: false } : stop(kind, reference)));
    view();
    await userEvent.click(await screen.findByRole("button", { name: /^caller/ }));
    expect(await screen.findByText(labels.rdReread)).toBeInTheDocument();
  });
});
