import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { EvalKernelInspection } from "../../lib/eval-kernel-types";
import type { ExecutionKernel, ExecutionNotebook } from "../../types";
import { ExecutionNotebookWorkspace } from "./ExecutionNotebookWorkspace";
import { clearNotebookViewMemory } from "./notebook-view-memory";

const mocks = vi.hoisted(() => ({
  executionNotebooks: vi.fn(),
  executionNotebook: vi.fn(),
  executionRuntimes: vi.fn(),
  executionKernels: vi.fn(),
  executionResources: vi.fn(),
  processCensus: vi.fn(),
  executionNotebookRuns: vi.fn(),
  evalConfig: vi.fn(),
  runExecutionCell: vi.fn(),
  runExecutionNotebook: vi.fn(),
  resetExecutionKernel: vi.fn(),
  closeExecutionKernel: vi.fn(),
  inspectEvalKernel: vi.fn(),
  restartEvalKernel: vi.fn(),
  resetEvalKernel: vi.fn(),
  executeEvalKernel: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

function notebook(sessionId = "s1"): ExecutionNotebook {
  return {
    id: `nb-${sessionId}`, sessionId, title: "Analysis", version: 3, updatedAt: "", updatedBy: "host",
    document: {
      nbformat: 4, nbformat_minor: 5,
      metadata: { lc: { defaultLanguage: "python" } },
      cells: [{ cell_type: "code", id: "py-1", metadata: { lc: { language: "python" } }, source: "x = 1" }],
    },
  };
}

function kernel(patch: Partial<ExecutionKernel> = {}): ExecutionKernel {
  return {
    language: "python", runtimeId: "python", sessionId: "kernel-1", state: "READY", generation: 2, alive: true,
    createdAt: "2026-11-07T00:00:01Z", ...patch,
  };
}

function inspection(names: string[], patch: Partial<EvalKernelInspection> = {}): EvalKernelInspection {
  return {
    sessionId: "kernel-1", runtimeId: "python", language: "python", generation: 2, alive: true,
    entries: names.map((name) => ({ name, type: `${name}-type` })), total: names.length,
    enforcement: { memory: "hard", cpu: "hard", disk: "hard" }, ...patch,
  };
}

/** Lets a settled promise's callbacks and the renders they cause run. */
async function settle() {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, 0);
  await promise;
}

async function pythonRow() {
  return within(await screen.findByRole("group", { name: "python" }));
}

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  clearNotebookViewMemory();
  mocks.executionNotebooks.mockImplementation(async (sessionId: string) => [{
    id: `nb-${sessionId}`, sessionId, title: "Analysis", version: 3, bytes: 1, updatedAt: "", updatedBy: "host",
  }]);
  mocks.executionNotebook.mockImplementation(async (sessionId: string) => notebook(sessionId));
  mocks.executionRuntimes.mockResolvedValue([{ id: "python", language: "python", version: "1", runtimeVersion: "3.12" }]);
  mocks.executionKernels.mockResolvedValue([kernel()]);
  mocks.executionResources.mockResolvedValue([]);
  mocks.processCensus.mockResolvedValue([]);
  mocks.executionNotebookRuns.mockResolvedValue([]);
  mocks.evalConfig.mockResolvedValue({ enabled: true, python: "", javascript: "", pythonExplicit: false, javascriptExplicit: false });
  mocks.resetExecutionKernel.mockResolvedValue(undefined);
  mocks.closeExecutionKernel.mockResolvedValue(undefined);
});

describe("notebook kernel variables", () => {
  it("lists the kernel's names and types read-only, without executing code", async () => {
    mocks.inspectEvalKernel.mockResolvedValue(inspection(["df", "x"], { total: 240, truncated: true }));
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    const row = await pythonRow();
    await userEvent.click(row.getByRole("button", { name: labels.notebookKernelVariables }));

    const panel = await screen.findByRole("region", { name: fill(labels.notebookKernelVariablesTitle, { language: "python" }) });
    expect(await within(panel).findByText("df")).toBeInTheDocument();
    expect(within(panel).getByText("df-type")).toBeInTheDocument();
    expect(within(panel).getByText("x-type")).toBeInTheDocument();
    expect(within(panel).getByText(fill(labels.notebookKernelVariablesCount, { shown: 2, total: 240 }))).toBeInTheDocument();
    expect(within(panel).getByText(labels.notebookKernelVariablesTruncated)).toBeInTheDocument();
    expect(mocks.inspectEvalKernel).toHaveBeenCalledWith("s1", "kernel-1", [], 100);
    expect(within(panel).queryByRole("textbox")).toBeNull();
    expect(mocks.executeEvalKernel).not.toHaveBeenCalled();
    expect(mocks.runExecutionCell).not.toHaveBeenCalled();
    expect(mocks.runExecutionNotebook).not.toHaveBeenCalled();
  });

  it("says so when the kernel holds no names", async () => {
    mocks.inspectEvalKernel.mockResolvedValue(inspection([]));
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    await userEvent.click((await pythonRow()).getByRole("button", { name: labels.notebookKernelVariables }));
    expect(await screen.findByText(labels.notebookKernelVariablesEmpty)).toBeInTheDocument();
  });

  it("shows a loading state, then Core's error when the read fails", async () => {
    const read = Promise.withResolvers<EvalKernelInspection>();
    mocks.inspectEvalKernel.mockReturnValue(read.promise);
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    await userEvent.click((await pythonRow()).getByRole("button", { name: labels.notebookKernelVariables }));
    expect(await screen.findByText(labels.notebookKernelVariablesLoading)).toBeInTheDocument();
    read.reject(new Error("kernel busy"));
    const alert = await screen.findByText("kernel busy");
    expect(alert.closest("[role=alert]")).toHaveTextContent(labels.notebookKernelVariablesError);
    expect(screen.queryByText(labels.notebookKernelVariablesLoading)).toBeNull();
  });

  it("drops a late read once the kernel restarted to a new generation", async () => {
    const stale = Promise.withResolvers<EvalKernelInspection>();
    mocks.inspectEvalKernel.mockReturnValueOnce(stale.promise);
    mocks.restartEvalKernel.mockResolvedValue(undefined);
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    const row = await pythonRow();
    await userEvent.click(row.getByRole("button", { name: labels.notebookKernelVariables }));
    mocks.executionKernels.mockResolvedValue([kernel({ generation: 3 })]);
    await userEvent.click(row.getByRole("button", { name: labels.notebookKernelRestart }));
    expect(await screen.findByText(fill(labels.notebookKernelGeneration, { generation: 3 }))).toBeInTheDocument();
    stale.resolve(inspection(["old_value"]));
    await settle();
    await waitFor(() => expect(screen.queryByRole("region", { name: /python/ })).toBeNull());
    expect(screen.queryByText("old_value")).toBeNull();

    mocks.inspectEvalKernel.mockResolvedValueOnce(inspection(["fresh"], { generation: 3 }));
    await userEvent.click(row.getByRole("button", { name: labels.notebookKernelVariables }));
    expect(await screen.findByText("fresh")).toBeInTheDocument();
    expect(screen.queryByText("old_value")).toBeNull();
  });

  it("drops a late read for another kernel id of the same language", async () => {
    const stale = Promise.withResolvers<EvalKernelInspection>();
    mocks.inspectEvalKernel.mockReturnValueOnce(stale.promise);
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    await userEvent.click((await pythonRow()).getByRole("button", { name: labels.notebookKernelVariables }));
    mocks.executionKernels.mockResolvedValue([kernel({ sessionId: "kernel-2", generation: 2, createdAt: "2026-11-08T00:00:00Z" })]);
    await userEvent.click(screen.getByRole("button", { name: labels.notebookRefresh }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /python/ })).toBeNull());
    stale.resolve(inspection(["other_kernel"]));
    await settle();
    expect(screen.queryByText("other_kernel")).toBeNull();
  });

  it("drops the read of a panel that was closed and opened again", async () => {
    const first = Promise.withResolvers<EvalKernelInspection>();
    const second = Promise.withResolvers<EvalKernelInspection>();
    mocks.inspectEvalKernel.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    const toggle = (await pythonRow()).getByRole("button", { name: labels.notebookKernelVariables });
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(toggle);
    first.resolve(inspection(["from_first_open"]));
    await settle();
    expect(screen.queryByText("from_first_open")).toBeNull();
    expect(screen.getByText(labels.notebookKernelVariablesLoading)).toBeInTheDocument();
    second.resolve(inspection(["from_second_open"]));
    expect(await screen.findByText("from_second_open")).toBeInTheDocument();
  });

  it("never shows one session's variables on another session's page", async () => {
    const stale = Promise.withResolvers<EvalKernelInspection>();
    mocks.inspectEvalKernel.mockReturnValueOnce(stale.promise);
    const view = render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    await userEvent.click((await pythonRow()).getByRole("button", { name: labels.notebookKernelVariables }));
    view.rerender(<ExecutionNotebookWorkspace sessionId="s2" labels={labels} events={[]} />);
    await waitFor(() => expect(mocks.executionNotebook).toHaveBeenCalledWith("s2", "nb-s2"));
    stale.resolve(inspection(["s1_secret"]));
    await settle();
    expect(screen.queryByText("s1_secret")).toBeNull();
    expect(screen.queryByRole("region", { name: /python/ })).toBeNull();
  });
});

describe("notebook kernel restart keeping files", () => {
  it("restarts the row's kernel by id, distinct from reset, and refreshes the kernels", async () => {
    const restart = Promise.withResolvers<void>();
    mocks.restartEvalKernel.mockReturnValue(restart.promise);
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    const row = await pythonRow();
    const button = row.getByRole("button", { name: labels.notebookKernelRestart });
    const reset = row.getByRole("button", { name: labels.notebookKernelReset });
    expect(button).toHaveAttribute("title", labels.notebookKernelRestartHint);
    expect(button.getAttribute("title")).not.toBe(reset.getAttribute("title"));
    const reads = mocks.executionKernels.mock.calls.length;

    await userEvent.click(button);
    expect(mocks.restartEvalKernel).toHaveBeenCalledWith("s1", "kernel-1");
    await waitFor(() => expect(button).toBeDisabled());
    restart.resolve();
    expect(await screen.findByText(labels.notebookKernelRestartDone)).toBeInTheDocument();
    expect(mocks.executionKernels.mock.calls.length).toBeGreaterThan(reads);
    expect(button).toBeEnabled();
    expect(mocks.resetExecutionKernel).not.toHaveBeenCalled();
    expect(mocks.resetEvalKernel).not.toHaveBeenCalled();
    expect(mocks.closeExecutionKernel).not.toHaveBeenCalled();
    expect(mocks.executeEvalKernel).not.toHaveBeenCalled();
  });

  it("shows Core's error when the restart fails", async () => {
    mocks.restartEvalKernel.mockRejectedValue(new Error("restart refused"));
    render(<ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={[]} />);
    await userEvent.click((await pythonRow()).getByRole("button", { name: labels.notebookKernelRestart }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("restart refused");
    expect(screen.queryByText(labels.notebookKernelRestartDone)).toBeNull();
  });
});
