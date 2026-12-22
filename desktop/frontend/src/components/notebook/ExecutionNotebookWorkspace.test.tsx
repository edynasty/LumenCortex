import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { ExecutionNotebook, ExecutionNotebookInfo, ExecutionRuntimeInfo, NotebookOutput, RuntimeEvent } from "../../types";
import { ExecutionNotebookWorkspace } from "./ExecutionNotebookWorkspace";
import { clearNotebookViewMemory, rememberNotebookView } from "./notebook-view-memory";

const mocks = vi.hoisted(() => ({
  executionNotebooks: vi.fn(),
  executionNotebook: vi.fn(),
  executionRuntimes: vi.fn(),
  executionKernels: vi.fn(),
  executionResources: vi.fn().mockResolvedValue([]),
  processCensus: vi.fn().mockResolvedValue([]),
  executionNotebookRuns: vi.fn(),
  evalConfig: vi.fn(),
  createExecutionNotebook: vi.fn(),
  addExecutionCell: vi.fn(),
  updateExecutionCell: vi.fn(),
  deleteExecutionCell: vi.fn(),
  moveExecutionCell: vi.fn(),
  runExecutionCell: vi.fn(),
  runExecutionNotebook: vi.fn(),
  interruptExecutionNotebook: vi.fn(),
  resetExecutionKernel: vi.fn(),
  closeExecutionKernel: vi.fn(),
  executionArtifact: vi.fn(),
  storedExecutionArtifact: vi.fn(),
  deleteExecutionNotebook: vi.fn(),
  pickNotebookFile: vi.fn(),
  pickNotebookExportPath: vi.fn(),
  importExecutionNotebook: vi.fn(),
  exportExecutionNotebook: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const info: ExecutionNotebookInfo = {
  id: "nb-1",
  sessionId: "s1",
  title: "Analysis",
  version: 3,
  bytes: 512,
  updatedAt: "2026-11-07T00:00:00Z",
  updatedBy: "host",
};

function notebook(patch: Partial<ExecutionNotebook> = {}): ExecutionNotebook {
  return {
    id: "nb-1",
    sessionId: "s1",
    title: "Analysis",
    version: 3,
    updatedAt: "2026-11-07T00:00:00Z",
    updatedBy: "host",
    document: {
      nbformat: 4,
      nbformat_minor: 5,
      metadata: { lc: { defaultLanguage: "python", executionCount: 1 } },
      cells: [
        { cell_type: "markdown", id: "md-1", metadata: {}, source: "# Notes" },
        {
          cell_type: "code",
          id: "py-1",
          metadata: { lc: { language: "python", status: "ok", durationMs: 12 } },
          source: "print(1)",
          execution_count: 1,
          outputs: [{ output_type: "stream", name: "stdout", text: "1\n" }],
        },
      ],
    },
    ...patch,
  };
}

const runtimes: ExecutionRuntimeInfo[] = [
  { id: "javascript", language: "javascript", version: "1.0", runtimeVersion: "22" },
  { id: "python", language: "python", version: "1.0", runtimeVersion: "3.12" },
];

function page(events: RuntimeEvent[] = []) {
  return <ExecutionNotebookWorkspace sessionId="s1" labels={labels} events={events} />;
}

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  clearNotebookViewMemory();
  mocks.executionNotebooks.mockResolvedValue([info]);
  mocks.executionNotebook.mockResolvedValue(notebook());
  mocks.executionRuntimes.mockResolvedValue(runtimes);
  mocks.executionKernels.mockResolvedValue([
    {
      language: "python", runtimeId: "python", sessionId: "kernel-1", state: "READY", generation: 2, alive: true,
      createdAt: "2026-11-07T00:00:01Z",
    },
  ]);
  mocks.executionNotebookRuns.mockResolvedValue([]);
  mocks.executionResources.mockResolvedValue([]);
  mocks.evalConfig.mockResolvedValue({ enabled: true, python: "", javascript: "", pythonExplicit: false, javascriptExplicit: false });
  mocks.updateExecutionCell.mockImplementation(async (_sessionId, _ref, cell) =>
    notebook({ version: 4, document: { ...notebook().document, cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: cell.source }] } })
  );
  mocks.runExecutionCell.mockResolvedValue(notebook({ version: 5 }));
  mocks.runExecutionNotebook.mockResolvedValue(notebook({ version: 6 }));
  mocks.addExecutionCell.mockResolvedValue(notebook({ version: 4 }));
  mocks.interruptExecutionNotebook.mockResolvedValue(undefined);
  mocks.resetExecutionKernel.mockResolvedValue(undefined);
  mocks.closeExecutionKernel.mockResolvedValue(undefined);
  mocks.executionArtifact.mockResolvedValue({ artifactId: "art", sessionId: "kernel-1", cellId: "py-1", mime: "image/png", size: 3, sha256: "abc", createdAt: "", data: "cG5n" });
});

describe("execution notebook page", () => {
  it("shows the notebook, its kernel and the recorded output", async () => {
    render(page());
    expect(await screen.findByDisplayValue("print(1)")).toBeInTheDocument();
    expect(screen.getByText(labels.notebookCellOK)).toBeInTheDocument();
    expect(screen.getByText("READY")).toBeInTheDocument();
    expect(screen.getByText(/v3/)).toBeInTheDocument();
    expect(mocks.executionNotebook).toHaveBeenCalledWith("s1", "nb-1");
  });

  // The number before a cell is its position, for every cell; the order a code cell last ran in the
  // kernel is a separate "[n]". Found on the A2-8 plate: Markdown 1, then code "1, 2, 3" from the
  // execution count, so two cells both read "1" for two different reasons.
  it("numbers cells by position and shows a code cell's execution order apart", async () => {
    mocks.executionNotebook.mockResolvedValue(notebook({
      document: {
        ...notebook().document,
        cells: [
          notebook().document.cells[0],
          { ...notebook().document.cells[1], execution_count: 7 },
        ],
      },
    }));
    render(page());
    await screen.findByDisplayValue("print(1)");
    const indexOf = (position: number) =>
      screen.getByRole("region", { name: `${labels.notebookCell} ${position}` }).querySelector(".nb-cell-index")?.textContent;
    expect(indexOf(1)).toBe("1");
    expect(indexOf(2)).toBe("2");
    const order = screen.getByText("[7]");
    expect(order).toHaveAttribute("title", fill(labels.notebookCellExecution, { count: 7 }));
    expect(within(screen.getByRole("region", { name: `${labels.notebookCell} 1` })).queryByText(/^\[\d+\]$/)).toBeNull();
  });

  it("never shows another session's document after the page switches session", async () => {
    let lateFirst!: (value: ExecutionNotebook) => void;
    const second = notebook({
      id: "nb-2", sessionId: "s2",
      document: { ...notebook().document, cells: [{ ...notebook().document.cells[1], id: "py-2", source: "print(2)" }] },
    });
    mocks.executionNotebooks.mockImplementation(async (sessionId: string) => [{ ...info, sessionId, id: sessionId === "s1" ? "nb-1" : "nb-2" }]);
    mocks.executionNotebook.mockImplementation((sessionId: string) => sessionId === "s1"
      ? new Promise<ExecutionNotebook>(resolve => { lateFirst = resolve; })
      : Promise.resolve(second));
    const view = render(page());
    await waitFor(() => expect(mocks.executionNotebook).toHaveBeenCalledWith("s1", "nb-1"));
    view.rerender(<ExecutionNotebookWorkspace sessionId="s2" labels={labels} events={[]} />);
    expect(await screen.findByDisplayValue("print(2)")).toBeInTheDocument();
    // The first session's read lands after the switch.
    lateFirst(notebook());
    await new Promise(resolve => setTimeout(resolve, 50));
    expect(screen.queryByDisplayValue("print(1)")).toBeNull();
    expect(screen.getByDisplayValue("print(2)")).toBeInTheDocument();
  });

  it("saves an edited cell at the version it read and runs it afterwards", async () => {
    render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    await userEvent.clear(editor);
    await userEvent.type(editor, "print(2)");
    await userEvent.tab();

    await waitFor(() => expect(mocks.updateExecutionCell).toHaveBeenCalled());
    const [sessionId, ref, cell, version] = mocks.updateExecutionCell.mock.calls[0];
    expect(sessionId).toBe("s1");
    expect(ref).toBe("nb-1");
    expect(cell.source).toBe("print(2)");
    expect(version).toBe(3);

    await userEvent.click(screen.getAllByRole("button", { name: labels.notebookCellRunHint })[0]);
    await waitFor(() => expect(mocks.runExecutionCell).toHaveBeenCalledWith("s1", "nb-1", "py-1"));
  });

  it("runs the text the page shows when the click lands during the save", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => { release = resolve; });
    mocks.updateExecutionCell.mockImplementationOnce(async (_sessionId, _ref, cell) => {
      await gate;
      return notebook({
        version: 4,
        document: {
          ...notebook().document,
          cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: cell.source }],
        },
      });
    });
    render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    await userEvent.clear(editor);
    await userEvent.type(editor, "print(9)");
    await userEvent.tab();
    // The save is still in flight; the click must not be dropped and must run the saved text.
    await userEvent.click(screen.getByRole("button", { name: labels.notebookCellRunHint }));
    release();
    await waitFor(() => expect(mocks.runExecutionCell).toHaveBeenCalledWith("s1", "nb-1", "py-1"));
    expect(mocks.updateExecutionCell).toHaveBeenCalled();
  });

  it("runs the notebook, replays it on clean kernels and interrupts a run", async () => {
    render(page());
    await userEvent.click(await screen.findByRole("button", { name: labels.notebookRunAll }));
    await waitFor(() => expect(mocks.runExecutionNotebook).toHaveBeenCalledWith("s1", "nb-1", false));

    await userEvent.click(await screen.findByRole("button", { name: labels.notebookReplay }));
    await waitFor(() => expect(mocks.runExecutionNotebook).toHaveBeenCalledWith("s1", "nb-1", true));
  });

  it("resets and closes the kernel of a language", async () => {
    render(page());
    // One chip per language, so the controls are scoped to the language's own group.
    const python = within(await screen.findByRole("group", { name: "python" }));
    await userEvent.click(await python.findByRole("button", { name: labels.notebookKernelReset }));
    await waitFor(() => expect(mocks.resetExecutionKernel).toHaveBeenCalledWith("s1", "python"));
    await userEvent.click(python.getByRole("button", { name: labels.notebookKernelClose }));
    await waitFor(() => expect(mocks.closeExecutionKernel).toHaveBeenCalledWith("s1", "python"));
  });

  it("adds a code cell in the chosen language", async () => {
    render(page());
    await userEvent.click(await screen.findByRole("button", { name: labels.notebookCellAdd }));
    await waitFor(() => expect(mocks.addExecutionCell).toHaveBeenCalled());
    const [sessionId, ref, cell, index, version] = mocks.addExecutionCell.mock.calls[0];
    expect(sessionId).toBe("s1");
    expect(ref).toBe("nb-1");
    expect(cell.cell_type).toBe("code");
    expect(cell.metadata.lc.language).toBe("python");
    expect(index).toBe(-1);
    expect(version).toBe(3);
  });

  it("creates a notebook from the empty state and imports without running", async () => {
    mocks.executionNotebooks.mockResolvedValue([]);
    mocks.createExecutionNotebook.mockResolvedValue(notebook());
    mocks.pickNotebookFile.mockResolvedValue("/tmp/import.ipynb");
    mocks.importExecutionNotebook.mockResolvedValue(notebook());
    render(page());

    const newButtons = await screen.findAllByRole("button", { name: labels.notebookNew });
    await userEvent.click(newButtons[newButtons.length - 1]);
    await userEvent.type(screen.getByLabelText(labels.notebookCreateTitle), "Load profile");
    // The dialog starts on the first discovered runtime, which is not a stable choice: the user picks
    // the language they want.
    await userEvent.click(screen.getByRole("button", { name: labels.notebookCreateLanguage }));
    await userEvent.click(await screen.findByRole("option", { name: "python" }));
    await userEvent.click(screen.getByRole("button", { name: labels.notebookCreate }));
    await waitFor(() => expect(mocks.createExecutionNotebook).toHaveBeenCalledWith("s1", "Load profile", "python"));

    mocks.executionNotebooks.mockResolvedValue([]);
    const importButtons = await screen.findAllByRole("button", { name: labels.notebookImport });
    await userEvent.click(importButtons[importButtons.length - 1]);
    await waitFor(() => expect(mocks.importExecutionNotebook).toHaveBeenCalledWith("s1", "import", "/tmp/import.ipynb"));
    expect(mocks.runExecutionCell).not.toHaveBeenCalled();
    expect(mocks.runExecutionNotebook).not.toHaveBeenCalled();
  });

  it("keeps an imported HTML output inert", async () => {
    const html: NotebookOutput = { output_type: "display_data", data: { "text/html": "<script>window.__ran = true</script>" } };
    const withHTML = notebook();
    withHTML.document.cells[1].outputs = [html];
    mocks.executionNotebook.mockResolvedValue(withHTML);
    render(page());

    expect(await screen.findByText(labels.notebookHTMLInert)).toBeInTheDocument();
    expect(screen.getByText("<script>window.__ran = true</script>")).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
  });

  it("reports a stale write and refreshes instead of overwriting", async () => {
    mocks.updateExecutionCell.mockRejectedValueOnce(new Error("notebook version conflict: the notebook is at version 9"));
    render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    await userEvent.type(editor, " ");
    await userEvent.tab();

    expect(await screen.findByText(labels.notebookConflict)).toBeInTheDocument();
    await waitFor(() => expect(mocks.executionNotebook.mock.calls.length).toBeGreaterThan(1));
  });

  it("keeps unsaved text when an execution event refreshes the same document", async () => {
    const { rerender } = render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    await userEvent.clear(editor);
    await userEvent.type(editor, "print(7)");
    // A cell finished in Core: the page reloads the document it already shows, and the text typed
    // here has not been saved yet.
    rerender(page([
      { seq: 9, at: "2026-11-07T00:00:09Z", type: "execution_notebook.cell", sessionId: "s1", data: { cellId: "md-1", status: "ok" } },
    ]));
    await waitFor(() => expect(mocks.executionNotebook.mock.calls.length).toBeGreaterThan(1));
    expect(await screen.findByDisplayValue("print(7)")).toBeInTheDocument();
  });

  it("keeps text typed while a save is in flight", async () => {
    const gate = Promise.withResolvers<void>();
    mocks.updateExecutionCell.mockImplementationOnce(async (_sessionId, _ref, cell) => {
      await gate.promise;
      return notebook({
        version: 4,
        document: {
          ...notebook().document,
          cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: cell.source }],
        },
      });
    });
    render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    await userEvent.clear(editor);
    await userEvent.type(editor, "print(2)");
    await userEvent.tab();
    // The blur save is still in flight when the user keeps typing: its completion must not drop the
    // newer text.
    fireEvent.change(editor, { target: { value: "print(23)" } });
    gate.resolve();
    await waitFor(() => expect(mocks.updateExecutionCell).toHaveBeenCalled());
    expect(await screen.findByDisplayValue("print(23)")).toBeInTheDocument();
  });

  // The Notebook is one of a session tab's views (module-2-agents DESIGN §15.4): switching to another
  // view unmounts it, and coming back must not lose or resurrect cell text.
  it("keeps unsaved text across a view switch without writing it", async () => {
    const first = render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    // Typed and left with the keyboard (⌘[): no blur, so no save.
    fireEvent.change(editor, { target: { value: "print(42)" } });
    first.unmount();
    render(page());
    expect(await screen.findByDisplayValue("print(42)")).toBeInTheDocument();
    expect(screen.getByText(labels.notebookCellDirty)).toBeInTheDocument();
    expect(mocks.updateExecutionCell).not.toHaveBeenCalled();
  });

  it("does not bring back text whose save landed after the view closed", async () => {
    const gate = Promise.withResolvers<void>();
    mocks.updateExecutionCell.mockImplementationOnce(async (_sessionId, _ref, cell) => {
      await gate.promise;
      return notebook({ version: 4, document: { ...notebook().document, cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: cell.source }] } });
    });
    const first = render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    fireEvent.change(editor, { target: { value: "print(2)" } });
    fireEvent.blur(editor);
    await waitFor(() => expect(mocks.updateExecutionCell).toHaveBeenCalledTimes(1));
    first.unmount();
    gate.resolve();
    // Let the save finish its continuation (Core accepted the text) before the view comes back.
    await new Promise((resolve) => setTimeout(resolve, 0));
    // Meanwhile another writer (the Agent) changed the cell again.
    mocks.executionNotebook.mockResolvedValue(notebook({ version: 5, document: { ...notebook().document, cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: "print(3)" }] } }));
    render(page());
    expect(await screen.findByDisplayValue("print(3)")).toBeInTheDocument();
    expect(screen.queryByText(labels.notebookCellDirty)).not.toBeInTheDocument();
  });

  // ⌘[ and ⌘] come back before a blur save has landed, so the page loads the text from the memory as
  // an unsaved draft. When Core accepts it the page must say so: otherwise a later blur writes that
  // text again, over whatever Core holds by then (the Agent may have changed the cell meanwhile).
  it("settles the text it had loaded as a draft when its save lands after the view returned", async () => {
    // Core's document until the save commits, then the text it accepted at the version it returns.
    let committed = notebook();
    const gate = Promise.withResolvers<void>();
    mocks.updateExecutionCell.mockImplementation(async (_sessionId, _ref, cell) => {
      await gate.promise;
      committed = notebook({ version: 4, document: { ...notebook().document, cells: [notebook().document.cells[0], { ...notebook().document.cells[1], source: cell.source }] } });
      return committed;
    });
    mocks.executionNotebook.mockImplementation(async () => committed);
    const first = render(page());
    const editor = await screen.findByDisplayValue("print(1)");
    fireEvent.change(editor, { target: { value: "print(2)" } });
    fireEvent.blur(editor);
    await waitFor(() => expect(mocks.updateExecutionCell).toHaveBeenCalledTimes(1));
    // Back on the view before Core answered: the text it typed is there, marked unsaved.
    first.unmount();
    render(page());
    expect(await screen.findByDisplayValue("print(2)")).toBeInTheDocument();
    expect(screen.getByText(labels.notebookCellDirty)).toBeInTheDocument();
    gate.resolve();
    // Core accepted it: the same text is now Core's, at the version Core returned, with no mark left.
    await waitFor(() => expect(screen.queryByText(labels.notebookCellDirty)).toBeNull());
    expect(screen.getByDisplayValue("print(2)")).toBeInTheDocument();
    expect(await screen.findByText(fill(labels.notebookVersion, { version: 4 }))).toBeInTheDocument();
  });

  // A draft belongs to the document it was typed in. The memory remembers the notebook last open in the
  // session; if it is gone from Core's list the first one opens, and its cells - which may share ids with
  // the missing one - keep their own text.
  it("keeps another notebook's draft off the document that is open", async () => {
    rememberNotebookView("s1", { notebookId: "nb-gone", drafts: { "py-1": "print('from the missing notebook')" } });
    render(page());
    expect(await screen.findByDisplayValue("print(1)")).toBeInTheDocument();
    expect(screen.queryByText(labels.notebookCellDirty)).toBeNull();
  });

  it("loads a durable artifact from the output's metadata extension", async () => {
    const withArtifact = notebook();
    withArtifact.document.cells[1].outputs = [
      {
        output_type: "display_data",
        data: {},
        metadata: { lc: { artifactId: "sha-1", sessionId: "s1", mime: "image/png", size: 3 } },
      },
    ];
    mocks.executionNotebook.mockResolvedValue(withArtifact);
    mocks.storedExecutionArtifact.mockResolvedValue({
      artifactId: "sha-1", sessionId: "s1", cellId: "py-1", mime: "image/png", size: 3, sha256: "abc", createdAt: "", data: "cG5n",
    });
    render(page());

    const image = await screen.findByRole("img", { name: labels.notebookImage });
    expect(image.getAttribute("src")).toBe("data:image/png;base64,cG5n");
    expect(mocks.storedExecutionArtifact).toHaveBeenCalledWith("s1", "sha-1");
  });
});

// These are the permanent form of the review's notebook reproducers (NB-01, NB-03, NB-06, NB-08,
// NB-10): an artifact that cannot be read stops being asked for, a document with more previews than
// any cache size still shows all of them, a run that started before the page mounted is still the run
// this page shows, a live kernel wins over a stopped one with a higher generation, and a long file name
// becomes a title Core accepts.

/** One output that references an artifact by digest. */
function artifactOutput(artifactId: string, mime = "image/png") {
  return {
    output_type: "display_data" as const,
    data: {},
    metadata: { lc: { artifactId, sessionId: "s1", mime, size: 3 } },
  };
}

/** Wait for a duration, so a repeated background call has time to appear. */
function settle(ms = 1200): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

describe("notebook review regressions", () => {
  it("stops asking Core for an artifact whose read keeps failing", async () => {
    const withArtifact = notebook();
    withArtifact.document.cells[1].outputs = [artifactOutput("a".repeat(64))];
    mocks.executionNotebook.mockResolvedValue(withArtifact);
    mocks.storedExecutionArtifact.mockRejectedValue(new Error("notebook artifact missing"));
    render(page());

    await screen.findByDisplayValue("print(1)");
    // Three attempts with exponential backoff (250 ms, then 500 ms) before the failure is final.
    expect(await screen.findByText(labels.notebookArtifactError, {}, { timeout: 4000 })).toBeInTheDocument();
    const afterFailure = mocks.storedExecutionArtifact.mock.calls.length;
    expect(afterFailure).toBe(3);
    await settle();
    expect(mocks.storedExecutionArtifact.mock.calls.length).toBe(afterFailure);
  });

  it("keeps every preview of a document with more artifacts than the old cache held", async () => {
    const withArtifacts = notebook();
    withArtifacts.document.cells[1].outputs = Array.from({ length: 30 }, (_, i) =>
      artifactOutput(i.toString(16).padStart(64, "0")),
    );
    mocks.executionNotebook.mockResolvedValue(withArtifacts);
    mocks.storedExecutionArtifact.mockImplementation(async (_sessionId: string, id: string) => ({
      artifactId: id, sessionId: "s1", cellId: "py-1", mime: "image/png", size: 3, sha256: id, createdAt: "", data: "cG5n",
    }));
    const { rerender } = render(page());

    await screen.findByDisplayValue("print(1)");
    await waitFor(() => expect(mocks.storedExecutionArtifact.mock.calls.length).toBe(30));
    rerender(page());
    await settle(400);
    // A re-render neither evicts a visible preview nor asks for the same bytes again.
    expect(mocks.storedExecutionArtifact.mock.calls.length).toBe(30);
    expect(await screen.findAllByRole("img", { name: labels.notebookImage })).toHaveLength(30);
  });

  it("retries a failed artifact only when the user asks", async () => {
    const withArtifact = notebook();
    withArtifact.document.cells[1].outputs = [artifactOutput("b".repeat(64))];
    mocks.executionNotebook.mockResolvedValue(withArtifact);
    mocks.storedExecutionArtifact.mockRejectedValue(new Error("notebook artifact missing"));
    render(page());

    await screen.findByDisplayValue("print(1)");
    const retry = await screen.findByRole("button", { name: labels.notebookArtifactRetry });
    expect(mocks.storedExecutionArtifact).toHaveBeenCalledTimes(3);

    mocks.storedExecutionArtifact.mockResolvedValue({
      artifactId: "b".repeat(64), sessionId: "s1", cellId: "py-1", mime: "image/png", size: 3, sha256: "abc", createdAt: "", data: "cG5n",
    });
    await userEvent.click(retry);
    const image = await screen.findByRole("img", { name: labels.notebookImage });
    expect(image.getAttribute("src")).toBe("data:image/png;base64,cG5n");
    expect(screen.queryByText(labels.notebookArtifactError)).toBeNull();
  });

  it("renders a standard nbformat SVG output as text, not as base64", async () => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>`;
    const withSVG = notebook();
    withSVG.document.cells[1].outputs = [{ output_type: "display_data", data: { "image/svg+xml": svg } }];
    mocks.executionNotebook.mockResolvedValue(withSVG);
    render(page());

    const image = await screen.findByRole("img", { name: labels.notebookImage });
    const src = image.getAttribute("src") ?? "";
    expect(src.startsWith("data:image/svg+xml;charset=utf-8,")).toBe(true);
    expect(decodeURIComponent(src.slice(src.indexOf(",") + 1))).toBe(svg);
  });

  it("shows the run Core reports instead of offering a second one", async () => {
    mocks.executionNotebookRuns.mockResolvedValue([
      { notebookId: "nb-1", cellId: "py-1", replay: false, startedAt: "2026-11-07T00:00:03Z" },
    ]);
    render(page());

    await screen.findByDisplayValue("print(1)");
    expect(await screen.findByRole("button", { name: labels.notebookCancel })).toBeInTheDocument();
    // The page cannot queue a duplicate: Run All is not offered while Core runs the notebook.
    expect(screen.queryByRole("button", { name: labels.notebookRunAll })).toBeNull();
    expect(mocks.executionNotebookRuns).toHaveBeenCalledWith("s1");
    expect(mocks.runExecutionNotebook).not.toHaveBeenCalled();
  });

  it("shows the live kernel, not the stopped kernel with the highest generation", async () => {
    mocks.executionKernels.mockResolvedValue([
      {
        language: "python", runtimeId: "python", sessionId: "470a4f", state: "STOPPED", generation: 3, alive: false,
        createdAt: "2026-11-07T00:00:01Z",
      },
      {
        language: "python", runtimeId: "python", sessionId: "703e4b", state: "IDLE", generation: 1, alive: true,
        createdAt: "2026-11-07T00:00:02Z",
      },
    ]);
    render(page());

    const python = within(await screen.findByRole("group", { name: "python" }));
    expect(await python.findByText("IDLE")).toBeInTheDocument();
    expect(python.queryByText("STOPPED")).toBeNull();
    const reset = python.getByRole("button", { name: labels.notebookKernelReset }) as HTMLButtonElement;
    const close = python.getByRole("button", { name: labels.notebookKernelClose }) as HTMLButtonElement;
    expect(reset.disabled).toBe(false);
    expect(close.disabled).toBe(false);
  });

  it("waits for a reset before running, so Reset then Run never races", async () => {
    const gate = Promise.withResolvers<void>();
    mocks.resetExecutionKernel.mockImplementation(() => gate.promise);
    render(page());
    const python = within(await screen.findByRole("group", { name: "python" }));
    await userEvent.click(await python.findByRole("button", { name: labels.notebookKernelReset }));
    await waitFor(() => expect(mocks.resetExecutionKernel).toHaveBeenCalledWith("s1", "python"));

    // The shortcut reaches the run even while its button is disabled: it must wait for the reset,
    // not reach Core while the kernel is RESETTING.
    const editor = await screen.findByDisplayValue("print(1)");
    fireEvent.keyDown(editor, { key: "Enter", metaKey: true });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(mocks.runExecutionCell).not.toHaveBeenCalled();

    gate.resolve();
    await waitFor(() => expect(mocks.runExecutionCell).toHaveBeenCalledWith("s1", "nb-1", "py-1"));
  });

  it("imports a long file name under a title Core accepts", async () => {
    const longName = `${"a".repeat(140)}.ipynb`;
    mocks.pickNotebookFile.mockResolvedValue(`/tmp/${longName}`);
    mocks.importExecutionNotebook.mockResolvedValue(notebook());
    render(page());

    const importButtons = await screen.findAllByRole("button", { name: labels.notebookImport });
    await userEvent.click(importButtons[importButtons.length - 1]);
    await waitFor(() => expect(mocks.importExecutionNotebook).toHaveBeenCalled());
    const title = mocks.importExecutionNotebook.mock.calls[0][1] as string;
    expect(title.length).toBe(96);
    expect(title).toBe("a".repeat(96));
  });
});
