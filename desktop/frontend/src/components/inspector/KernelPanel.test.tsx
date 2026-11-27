import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { EvalKernel, EvalKernelResult } from "../../lib/eval-kernel-types";
import { KernelPanel } from "./KernelPanel";

const mocks = vi.hoisted(() => ({
  evalKernels: vi.fn(),
  createEvalKernel: vi.fn(),
  executeEvalKernel: vi.fn(),
  inspectEvalKernel: vi.fn(),
  restartEvalKernel: vi.fn(),
  resetEvalKernel: vi.fn(),
  interruptEvalKernel: vi.fn(),
  closeEvalKernel: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const kernel: EvalKernel = {
  id: "k1", runtimeId: "python", language: "python", state: "idle", alive: true, generation: 2,
  budget: { wallSeconds: 120, cpuSeconds: 120, memoryBytes: 2147483648, outputBytes: 1048576, artifactBytes: 67108864, diskBytes: 536870912, maxWorkers: 2, maxCallbacks: 32, maxDepth: 1 },
  enforcement: { memory: "supervised", cpu: "hard", disk: "hard", memoryLimitBytes: 2147483648, memoryPollMs: 200, notes: ["memory: host-supervised every 200ms"] },
  createdAt: "2026-11-11T00:00:00Z", updatedAt: "2026-11-11T00:00:00Z",
};

const result: EvalKernelResult = {
  requestId: "r1", sessionId: "k1", status: "timeout", stateStatus: "lost", lost: true, generation: 2, exitCode: 0,
  partialEffects: true, durationMs: 120000, limit: "memory", enforcement: "supervised",
  stdout: "partial", usage: { wallMs: 120000, cpuMs: 10, outputBytes: 7, artifactBytes: 0, callbacks: 0, toolCalls: 0, depth: 0 },
  startedAt: "2026-11-11T00:00:00Z", completedAt: "2026-11-11T00:02:00Z",
};

describe("KernelPanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    mocks.evalKernels.mockResolvedValue([kernel]);
    mocks.createEvalKernel.mockResolvedValue(kernel);
    mocks.executeEvalKernel.mockResolvedValue({ ...result, status: "completed", stateStatus: "ok", lost: false, limit: "", enforcement: "" });
    mocks.inspectEvalKernel.mockResolvedValue({ sessionId: "k1", runtimeId: "python", language: "python", generation: 2, alive: true, entries: [{ name: "x", type: "int" }], total: 1, enforcement: kernel.enforcement });
    mocks.restartEvalKernel.mockResolvedValue({ ...kernel, generation: 3 });
    mocks.resetEvalKernel.mockResolvedValue({ ...kernel, generation: 3 });
    mocks.closeEvalKernel.mockResolvedValue(undefined);
    mocks.interruptEvalKernel.mockResolvedValue({ status: "interrupted", requestId: "r1" });
  });

  it("shows the enforcement of each bound, its limit and the poll interval", async () => {
    render(<KernelPanel sessionId="s1" labels={labels} />);
    const notes = await screen.findByText(/host-supervised every 200ms/);
    expect(notes.closest("details")?.querySelector("summary")?.textContent).toContain(labels.kernelEnforcementHint);
    const rows = screen.getByText(labels.kernelEnforcement).closest("dl") as HTMLElement;
    expect(rows.textContent).toContain("Memory supervised");
    expect(rows.textContent).toContain("200ms");
    expect(rows.textContent).toContain("2.00 MiB");
  });

  it("runs a cell and shows its output and status", async () => {
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await waitFor(() => expect(screen.getByRole("button", { name: labels.kernelRun })).not.toBeDisabled());
    await userEvent.click(screen.getByRole("button", { name: labels.kernelRun }));
    await waitFor(() => expect(mocks.executeEvalKernel).toHaveBeenCalled());
    expect(await screen.findByText(/completed/)).toBeTruthy();
  });

  it("shows a lost-state result with the limit and enforcement that fired", async () => {
    mocks.executeEvalKernel.mockResolvedValueOnce(result);
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await waitFor(() => expect(screen.getByRole("button", { name: labels.kernelRun })).not.toBeDisabled());
    await userEvent.click(screen.getByRole("button", { name: labels.kernelRun }));
    expect(await screen.findByText(labels.kernelLostResult)).toBeTruthy();
    expect(screen.getByText(/memory \(supervised\)/)).toBeTruthy();
  });

  it("inspects names and types", async () => {
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await waitFor(() => expect(screen.getByRole("button", { name: labels.kernelInspect })).not.toBeDisabled());
    await userEvent.click(screen.getByRole("button", { name: labels.kernelInspect }));
    const details = (await screen.findByText("x")).closest("details") as HTMLElement;
    expect(within(details).getByText("int")).toBeTruthy();
  });

  it("restarts, resets, interrupts and closes through Core", async () => {
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await userEvent.click(await screen.findByRole("button", { name: labels.kernelRestart }));
    await waitFor(() => expect(mocks.restartEvalKernel).toHaveBeenCalledWith("s1", "k1"));
    await userEvent.click(screen.getByRole("button", { name: labels.kernelReset }));
    await waitFor(() => expect(mocks.resetEvalKernel).toHaveBeenCalledWith("s1", "k1"));
    await userEvent.click(screen.getByRole("button", { name: labels.kernelClose }));
    await waitFor(() => expect(mocks.closeEvalKernel).toHaveBeenCalledWith("s1", "k1"));
  });

  it("interrupts the cell it is running", async () => {
    let finish!: (value: EvalKernelResult) => void;
    mocks.executeEvalKernel.mockImplementationOnce(() => new Promise<EvalKernelResult>(resolve => { finish = resolve; }));
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await waitFor(() => expect(screen.getByRole("button", { name: labels.kernelRun })).not.toBeDisabled());
    await userEvent.click(screen.getByRole("button", { name: labels.kernelRun }));
    await waitFor(() => expect(mocks.executeEvalKernel).toHaveBeenCalled());
    // Core reports the request the cell runs as; the interrupt names exactly that one.
    mocks.evalKernels.mockResolvedValue([{ ...kernel, state: "busy", activeRequestId: "r9" }]);
    const interrupt = screen.getByRole("button", { name: labels.kernelInterrupt });
    await waitFor(() => expect(interrupt).not.toBeDisabled());
    await userEvent.click(interrupt);
    await waitFor(() => expect(mocks.interruptEvalKernel).toHaveBeenCalledWith("s1", "k1", "r9", 2));
    finish({ ...result, status: "cancelled", stateStatus: "ok", lost: false, limit: "", enforcement: "" });
    expect(await screen.findByText(/cancelled/)).toBeTruthy();
  });

  it("refreshes kernel state after interrupting an external cell", async () => {
    mocks.evalKernels.mockResolvedValue([{ ...kernel, activeRequestId: "r9" }]);
    render(<KernelPanel sessionId="s1" labels={labels} />);
    const interrupt = await screen.findByRole("button", { name: labels.kernelInterrupt });
    await userEvent.click(interrupt);
    await waitFor(() => expect(mocks.interruptEvalKernel).toHaveBeenCalledWith("s1", "k1", "r9", 2));
    await waitFor(() => expect(mocks.evalKernels).toHaveBeenCalledTimes(2));
  });

  it("says when an interrupt stops the kernel and loses its state", async () => {
    expect(labels.kernelInterruptLosesState).toBeTruthy();
    const notes = "synchronous V8 execution cannot be preempted in-process; the host terminates the worker group and the kernel state is lost";
    mocks.evalKernels.mockResolvedValue([{
      ...kernel, id: "k2", runtimeId: "javascript", language: "javascript", activeRequestId: "r2",
      interrupt: { name: "interrupt", supported: false, notes },
    }]);
    render(<KernelPanel sessionId="s1" labels={labels} />);
    expect(await screen.findByRole("button", { name: labels.kernelInterruptLosesState })).not.toBeDisabled();
    expect(screen.queryByRole("button", { name: labels.kernelInterrupt })).toBeNull();
    expect(screen.getByText(notes)).toBeInTheDocument();
  });

  it("creates a JavaScript kernel from the language picker", async () => {
    render(<KernelPanel sessionId="s1" labels={labels} />);
    await userEvent.selectOptions(await screen.findByRole("combobox"), "javascript");
    await userEvent.click(screen.getByRole("button", { name: labels.kernelCreate }));
    await waitFor(() => expect(mocks.createEvalKernel).toHaveBeenCalledWith("s1", "javascript"));
  });
});