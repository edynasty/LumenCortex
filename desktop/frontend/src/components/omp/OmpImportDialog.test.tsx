import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { ImportPreview, ImportSessionSummary, ImportSource, PluginInfo } from "../../types";
import { OmpImportDialog } from "./OmpImportDialog";
import { importCopy } from "./import-copy";

const mocks = vi.hoisted(() => ({
  importSources: vi.fn(),
  importSessions: vi.fn(),
  previewImport: vi.fn(),
  importSession: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const omp: ImportSource = { id: "omp", name: "OMP", converter: 1, defaultRoot: "/home/.omp/agent/sessions" };

const session: ImportSessionSummary = {
  source: "omp",
  path: "/home/.omp/agent/sessions/-work/2026-10-01T08-00-00-000Z_01a10000-0000-7000-8000-000000000001.jsonl",
  id: "01a10000-0000-7000-8000-000000000001",
  title: "Fix the parser bug",
  cwd: "/work",
  createdAt: "2026-10-01T08:00:00.000Z",
  updatedAt: "2026-10-01T09:00:00.000Z",
  size: 2048,
  children: 2,
  workspaceMatch: true,
};

function preview(patch: Partial<ImportPreview> = {}): ImportPreview {
  return {
    source: session,
    sessionId: "session-imported",
    goal: "Fix the parser bug",
    model: "prov/model-a",
    firstUser: "Fix the parser bug in src/parse.go.",
    lastAssistant: "Fixed the off-by-one; tests pass.",
    stats: {
      rows: 11, userMessages: 2, assistantMessages: 2, toolCalls: 3, toolResults: 3,
      notices: 1, markers: 1, thinkingBlocks: 4, hiddenMessages: 2, retriedTurns: 1,
      images: 1, compactions: 1, branchReturns: 0, interruptedCalls: 1,
      orphanResults: 0, duplicateCalls: 0, truncatedRows: 0,
    },
    offBranch: 1,
    malformed: 0,
    children: [
      { key: "Scout1", sessionId: "session-child", agent: "scout", goal: "Scout1 (scout)", rows: 4 },
      { key: "Killed", sessionId: "session-killed", agent: "scout", goal: "Killed (scout)", rows: 2, aborted: true },
    ],
    sha256: "sha256:abc",
    warnings: [{ code: "open_tool_calls", message: "Core's English explanation." }],
    ...patch,
  };
}

function renderDialog(onImported = vi.fn(), onClose = vi.fn(), onOpenPlugins = vi.fn(), initialSourceId?: string) {
  render(<OmpImportDialog open labels={labels} locale="en" initialSourceId={initialSourceId}
    onClose={onClose} onImported={onImported} onOpenPlugins={onOpenPlugins} />);
  return { onImported, onClose, onOpenPlugins };
}

describe("OmpImportDialog", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    mocks.importSources.mockResolvedValue([omp]);
    mocks.importSessions.mockResolvedValue([session]);
  });

  it("lists this workspace's sessions of the running source, previews one and imports it", async () => {
    const user = userEvent.setup();
    mocks.previewImport.mockResolvedValue(preview());
    mocks.importSession.mockResolvedValue({
      sessionId: "session-imported", alreadyImported: false, sourceChanged: false, sessions: 3, preview: preview(),
    });
    const { onImported } = renderDialog();

    await user.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    expect(await screen.findByText("Fix the parser bug in src/parse.go.")).toBeInTheDocument();
    expect(screen.getByText("Fixed the off-by-one; tests pass.")).toBeInTheDocument();
    expect(screen.getByText(labels.ompImportSafety)).toBeInTheDocument();
    expect(mocks.importSessions).toHaveBeenCalledWith("omp", { all: false, query: "", limit: 100 });
    expect(mocks.previewImport).toHaveBeenCalledWith("omp", session.path);

    await user.click(screen.getByRole("button", { name: labels.ompImportAction }));
    expect(mocks.importSession).toHaveBeenCalledWith("omp", session.path);
    await waitFor(() => expect(onImported).toHaveBeenCalledWith("session-imported"));
  });

  it("turns the button into Open for a session imported before and never imports it again", async () => {
    const user = userEvent.setup();
    const imported = { ...session, imported: { sessionId: "session-existing", importedAt: "2026-10-02T00:00:00Z", sourceChanged: true } };
    mocks.importSessions.mockResolvedValue([imported]);
    mocks.previewImport.mockResolvedValue(preview({ source: imported }));
    const { onImported } = renderDialog();

    await user.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    expect(await screen.findByText(labels.ompImportImportedHint)).toBeInTheDocument();
    expect(screen.getByText(labels.ompImportSourceChanged)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: labels.ompImportOpen }));
    await waitFor(() => expect(onImported).toHaveBeenCalledWith("session-existing"));
    expect(mocks.importSession).not.toHaveBeenCalled();
  });

  it("localizes known warning codes and falls back to Core's message for an unknown one", async () => {
    const user = userEvent.setup();
    mocks.previewImport.mockResolvedValue(preview({
      warnings: [
        { code: "workspace_mismatch", message: "ran elsewhere" },
        { code: "future_code", message: "Core explains this in English." },
      ],
    }));
    renderDialog();

    await user.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    expect(await screen.findByText(labels.ompWarnWorkspaceMismatch)).toBeInTheDocument();
    expect(screen.getByText("Core explains this in English.")).toBeInTheDocument();
  });

  it("asks for every workspace when the scope changes and keeps the search", async () => {
    const user = userEvent.setup();
    mocks.previewImport.mockResolvedValue(preview());
    renderDialog();

    await user.click(screen.getByRole("radio", { name: labels.ompImportAllWorkspaces }));
    await waitFor(() => expect(mocks.importSessions).toHaveBeenLastCalledWith("omp", { all: true, query: "", limit: 100 }));

    await user.type(screen.getByRole("textbox", { name: labels.ompImportSearch }), "parser");
    await waitFor(() => expect(mocks.importSessions).toHaveBeenLastCalledWith("omp", { all: true, query: "parser", limit: 100 }));
  });

  it("does not scan or grant trust until requested, and waits for confirmed access after a failed grant", async () => {
    const user = userEvent.setup();
    const onTrust = vi.fn().mockResolvedValueOnce("PRECONDITION_FAILED: /private/config").mockResolvedValue("");
    const props = { open: true, labels: copy["zh-CN"], locale: "zh-CN" as const, workspace: "/work", onTrust, onImported: vi.fn(), onClose: vi.fn() };
    const { rerender } = render(<OmpImportDialog {...props} trusted={false} />);
    expect(screen.getByText(importCopy["zh-CN"].trustRequired)).toBeVisible();
    expect(onTrust).not.toHaveBeenCalled();
    const trust = screen.getByRole("button", { name: props.labels.mcpTrustWorkspace });
    await user.click(trust);
    expect(await screen.findByRole("alert")).toHaveTextContent(importCopy["zh-CN"].trustFailed);
    expect(document.body).not.toHaveTextContent("/private/config");
    await user.click(trust);
    expect(onTrust).toHaveBeenCalledTimes(2);
    expect(mocks.importSources).not.toHaveBeenCalled();
    rerender(<OmpImportDialog {...props} trusted />);
    expect(await screen.findByRole("button", { name: /Fix the parser bug/ })).toBeVisible();
    expect(mocks.importSession).not.toHaveBeenCalled();
  });

  it("stops the remaining sources on a workspace refusal, drops late rows, then scans afresh", async () => {
    const sources = ["omp", "codex", "claude", "agy", "opencode"].map((id) => ({ ...omp, id, name: id }));
    const late = Promise.withResolvers<ImportSessionSummary[]>();
    mocks.importSources.mockResolvedValue(sources);
    mocks.importSessions.mockRejectedValueOnce(new Error("WORKSPACE_UNTRUSTED: /private/root")).mockReturnValue(late.promise);
    const onTrust = vi.fn().mockResolvedValue("");
    render(<OmpImportDialog open labels={labels} locale="en" workspace="/work" trusted onTrust={onTrust} onClose={vi.fn()} onImported={vi.fn()} />);
    const trust = await screen.findByRole("button", { name: labels.mcpTrustWorkspace });
    expect(onTrust).not.toHaveBeenCalled();
    await act(async () => late.resolve([session]));
    expect(mocks.importSessions).toHaveBeenCalledTimes(3);
    expect(document.body).not.toHaveTextContent(/WORKSPACE_UNTRUSTED|private\/root|Fix the parser bug/);
    mocks.importSessions.mockResolvedValue([]);
    await userEvent.click(trust);
    expect(await screen.findByText(labels.ompImportEmpty)).toBeVisible();
    expect(mocks.importSources).toHaveBeenCalledTimes(2);
    expect(mocks.importSessions).toHaveBeenCalledTimes(8);
  });

  it.each(["preview", "commit"])("drops the %s proof on trust loss and never replays an import", async (phase) => {
    const refusal = "WORKSPACE_UNTRUSTED: secret detail";
    if (phase === "preview") mocks.previewImport.mockRejectedValueOnce(refusal);
    else mocks.importSession.mockRejectedValueOnce(refusal);
    mocks.previewImport.mockResolvedValue(preview());
    const { onImported } = renderDialog();
    await userEvent.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    if (phase === "commit") await userEvent.click(screen.getByRole("button", { name: labels.ompImportAction }));
    expect(await screen.findByText(labels.hostErrors.WORKSPACE_UNTRUSTED)).toBeVisible();
    expect(document.body).not.toHaveTextContent(/secret detail|Fix the parser bug|off-by-one/);
    await userEvent.click(screen.getByRole("button", { name: labels.retry }));
    await screen.findByRole("button", { name: /Fix the parser bug/ });
    expect(screen.getByRole("button", { name: labels.ompImportAction })).toBeDisabled();
    expect(mocks.previewImport).toHaveBeenCalledTimes(1);
    expect(mocks.importSession).toHaveBeenCalledTimes(phase === "commit" ? 1 : 0);
    expect(onImported).not.toHaveBeenCalled();
  });

  it("shows Core's list failure inline", async () => {
    mocks.importSessions.mockRejectedValue("OMP directory is not readable");
    renderDialog();

    expect(await screen.findByText(labels.ompImportListError)).toBeInTheDocument();
    expect(screen.getByText("OMP directory is not readable")).toBeInTheDocument();
  });

  it("shows the disabled empty state and points at Settings → Plugins when no source runs", async () => {
    const user = userEvent.setup();
    mocks.importSources.mockResolvedValue([]);
    const { onOpenPlugins } = renderDialog();

    expect(await screen.findByText(labels.importSourcesEmpty)).toBeInTheDocument();
    expect(screen.getByText(labels.importSourcesEmptyHint)).toBeInTheDocument();
    expect(mocks.importSessions).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.importOpenPlugins }));
    expect(onOpenPlugins).toHaveBeenCalledTimes(1);
  });

  it("offers a source selector only when more than one source runs", async () => {
    const user = userEvent.setup();
    const other: ImportSource = { id: "other", name: "Other", converter: 1 };
    mocks.importSources.mockResolvedValue([omp, other]);
    mocks.importSessions.mockImplementation(async (source) => [{ ...session, source, title: `${source} thread` }]);
    renderDialog();

    const picker = await screen.findByRole("button", { name: labels.importSource });
    await waitFor(() => expect(mocks.importSessions).toHaveBeenCalledWith("omp", { all: false, query: "", limit: 100 }));

    await user.click(picker);
    await user.click(screen.getByRole("option", { name: "Other" }));
    await waitFor(() => expect(mocks.importSessions).toHaveBeenLastCalledWith("other", { all: false, query: "", limit: 100 }));
    expect(await screen.findByRole("button", { name: /other thread/ })).toBeVisible();
    expect(screen.queryByRole("button", { name: /omp thread/ })).toBeNull();
  });

  it("opens on the source its plugin entry named", async () => {
    const other: ImportSource = { id: "other", name: "Other", converter: 1 };
    mocks.importSources.mockResolvedValue([omp, other]);
    mocks.importSessions.mockResolvedValue([{ ...session, source: "other" }]);
    renderDialog(vi.fn(), vi.fn(), vi.fn(), "other");

    await waitFor(() => expect(mocks.importSessions).toHaveBeenCalledWith("other", { all: false, query: "", limit: 100 }));
    // The named source is confirmed before the list is read: the first source never flashes.
    expect(mocks.importSessions).not.toHaveBeenCalledWith("omp", expect.anything());
  });

  it("uses the generic title even for one source and shows no redundant selector", async () => {
    mocks.importSessions.mockResolvedValue([]);
    renderDialog();

    expect(await screen.findByRole("dialog", { name: labels.importTitle })).toBeInTheDocument();
    expect(await screen.findByText(labels.ompImportEmpty)).toBeVisible();
    expect(screen.queryByRole("button", { name: labels.importSource })).not.toBeInTheDocument();
  });

  it("renders Host-redacted list and preview without bogus timestamps or sizes", async () => {
    const redactedSession: ImportSessionSummary = {
      ...session, path: "opaque-rev.opaque-proof", id: "opaque-rev.opaque-proof", title: "Redacted session",
      cwd: "", createdAt: "0001-01-01T00:00:00Z", updatedAt: "0001-01-01T00:00:00Z", size: 0, children: 1, redacted: true,
    };
    mocks.importSources.mockResolvedValue([{ id: "omp", name: "OMP", converter: 1 }]);
    mocks.importSessions.mockResolvedValue([redactedSession]);
    mocks.previewImport.mockResolvedValue(preview({ source: { ...redactedSession, title: undefined }, goal: "", firstUser: "", lastAssistant: "", model: "", redacted: true }));
    renderDialog();
    const row = await screen.findByRole("button", { name: /Redacted session/ });
    expect(row).not.toHaveTextContent("0 B");
    await userEvent.click(row);
    await waitFor(() => expect(screen.getByRole("region", { name: labels.ompImportPreview })).toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Redacted session" })).toBeInTheDocument();
    expect(screen.queryByText(labels.ompImportThinking)).toBeNull();
  });

  it("clears the previous preview when switching selection so a stale preview cannot be submitted", async () => {
    const second: ImportSessionSummary = { ...session, path: "second.jsonl", id: "second-id", title: "Second session" };
    const { promise: secondPromise, resolve: resolveSecond } = Promise.withResolvers<ImportPreview>();
    mocks.importSources.mockResolvedValue([omp]);
    mocks.importSessions.mockResolvedValue([session, second]);
    mocks.previewImport.mockImplementation((_src, path) => (path === session.path ? Promise.resolve(preview()) : secondPromise));
    renderDialog();
    await userEvent.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    const action = await screen.findByRole("button", { name: labels.ompImportAction });
    await waitFor(() => expect(action).toBeEnabled());
    await userEvent.click(screen.getByRole("button", { name: /Second session/ }));
    expect(action).toBeDisabled();
    resolveSecond(preview({ source: second }));
    await waitFor(() => expect(action).toBeEnabled());
  });

  it("detects sessions across sources, puts this project first and isolates equal handles", async () => {
    const user = userEvent.setup();
    const sources = [omp, { ...omp, id: "claude", name: "Claude Code" }, { ...omp, id: "codex", name: "Codex" }];
    const other = { ...session, workspaceMatch: false, title: "Other project" };
    const local = { ...session, source: "claude", title: "Local project" };
    mocks.importSources.mockResolvedValue(sources);
    mocks.importSessions.mockImplementation(async (id, opts) => id === "claude" ? [local] : id === "omp" && opts.all ? [other] : []);
    const old = Promise.withResolvers<ImportPreview>();
    mocks.previewImport.mockImplementation((id) => id === "claude" ? old.promise : Promise.resolve(preview({ source: other, goal: "Second preview" })));
    mocks.importSession.mockResolvedValue({ sessionId: "native" });
    const { onImported } = renderDialog();
    await screen.findByRole("button", { name: /Local project/ });
    expect(mocks.importSessions).toHaveBeenCalledTimes(3);
    await user.click(screen.getByRole("radio", { name: labels.ompImportAllWorkspaces }));
    const list = screen.getByRole("navigation", { name: labels.importTitle });
    await within(list).findByText("Other project");
    const rows = within(list).getAllByRole("button");
    expect(rows[0]).toHaveTextContent("Local project");
    expect(rows[1]).toHaveTextContent("Other project");
    expect(within(list).queryByText("Codex")).toBeNull();
    await user.click(rows[0]);
    expect(mocks.previewImport).toHaveBeenLastCalledWith("claude", session.path);
    await user.click(rows[1]);
    expect(mocks.previewImport).toHaveBeenLastCalledWith("omp", session.path);
    await act(async () => old.resolve(preview({ source: local })));
    expect(screen.getByRole("heading", { name: "Second preview" })).toBeVisible();
    expect(rows[0]).toHaveAttribute("aria-pressed", "false");
    await user.click(screen.getByRole("button", { name: labels.ompImportAction }));
    expect(mocks.importSession).toHaveBeenCalledExactlyOnceWith("omp", session.path);
    expect(onImported).toHaveBeenCalledWith("native");
  });

  it("only scans eligible built-ins on intentional open; a project change discards queued work", async () => {
    const ids = ["omp", "agy", "vscode", "codex", "claude", "opencode", "external", "disabled", "hidden"];
    const plugins: PluginInfo[] = ids.map((id) => ({
      manifest: { id: `${id}-import`, name: id, apiVersion: 1, capabilities: ["session-import"], version: "1" },
      enabled: id !== "disabled", builtin: id !== "external", state: "running", failures: 0,
      importSource: { id, name: id, converter: 1 },
    }));
    mocks.importSources.mockResolvedValue(plugins.map((p) => p.importSource));
    const slow = Promise.withResolvers<ImportSessionSummary[]>();
    mocks.importSessions.mockReturnValue(slow.promise);
    const props = { labels, locale: "en" as const, onImported: vi.fn(), onClose: vi.fn(), plugins, workspace: "/project" };
    localStorage.setItem("lcx-rail-plugins", JSON.stringify(["hidden-import"]));
    try {
      const { rerender } = render(<OmpImportDialog {...props} open={false} />);
      expect(mocks.importSources).not.toHaveBeenCalled();
      rerender(<OmpImportDialog {...props} open />);
      await waitFor(() => expect(mocks.importSessions).toHaveBeenCalledTimes(3));
      rerender(<OmpImportDialog {...props} open workspaceGeneration={2} />);
      expect(props.onClose).toHaveBeenCalled();
      await act(async () => slow.resolve([session]));
      expect(mocks.importSessions).toHaveBeenCalledTimes(3);
      expect(screen.queryByRole("dialog")).toBeNull();
      rerender(<OmpImportDialog {...props} open={false} />);
      mocks.importSessions.mockClear().mockResolvedValue([]);
      rerender(<OmpImportDialog {...props} open />);
      await screen.findByText(labels.ompImportEmpty);
      expect(mocks.importSessions.mock.calls.map(([id]) => id)).toEqual(ids.slice(0, 6));
    } finally { localStorage.removeItem("lcx-rail-plugins"); }
  });

  it("drops a late list after search and invalidates a preview before the next search returns", async () => {
    const user = userEvent.setup();
    const old = Promise.withResolvers<ImportSessionSummary[]>();
    mocks.importSessions.mockReturnValueOnce(old.promise).mockResolvedValue([{ ...session, title: "New result" }]);
    mocks.previewImport.mockResolvedValue(preview());
    renderDialog();
    await waitFor(() => expect(mocks.importSessions).toHaveBeenCalledTimes(1));
    const field = screen.getByRole("textbox");
    await user.type(field, "new");
    await user.click(await screen.findByRole("button", { name: /New result/ }));
    await act(async () => old.resolve([session]));
    expect(screen.getByRole("button", { name: /New result/ })).toBeVisible();
    const action = screen.getByRole("button", { name: labels.ompImportAction });
    expect(action).toBeEnabled();
    await user.type(field, "er");
    expect(action).toBeDisabled();
    expect(screen.queryByRole("region", { name: labels.ompImportPreview })).toBeNull();
  });

  it.each(["preview", "commit"])("reloads a stale %s handle and requires selecting the new revision", async (phase) => {
    const changed = { ...session, title: "Revised session", path: "new-handle" };
    mocks.importSessions.mockResolvedValueOnce([session]).mockResolvedValue([changed]);
    if (phase === "preview") mocks.previewImport.mockRejectedValueOnce(new Error("NOT_FOUND: stale selection"));
    else mocks.importSession.mockRejectedValueOnce("PRECONDITION_FAILED: changed");
    mocks.previewImport.mockResolvedValue(preview());
    renderDialog();
    await userEvent.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    const submit = screen.getByRole("button", { name: labels.ompImportAction });
    if (phase === "commit") await userEvent.click(submit);
    const row = await screen.findByRole("button", { name: /Revised session/ });
    expect(submit).toBeDisabled();
    expect(mocks.previewImport).toHaveBeenCalledTimes(1);
    expect(mocks.importSession).toHaveBeenCalledTimes(phase === "commit" ? 1 : 0);
    await userEvent.click(row);
    expect(mocks.previewImport).toHaveBeenLastCalledWith("omp", "new-handle");
    expect(submit).toBeEnabled();
  });

  it("rechecks an uncertain write before offering Open without another commit", async () => {
    const imported = { sessionId: "written", sourceChanged: false, importedAt: "2026-10-02T00:00:00Z" };
    mocks.previewImport.mockResolvedValueOnce(preview()).mockResolvedValueOnce(preview({ source: { ...session, imported } }));
    mocks.importSession.mockRejectedValue("Receipt unavailable");
    const { onImported } = renderDialog();
    await userEvent.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    await userEvent.click(screen.getByRole("button", { name: labels.ompImportAction }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Receipt unavailable");
    await userEvent.click(await screen.findByRole("button", { name: labels.ompImportOpen }));
    expect(mocks.importSession).toHaveBeenCalledTimes(1);
    expect(onImported).toHaveBeenCalledWith("written");
  });

  it("does not navigate after the owner leaves during a pending write", async () => {
    const pending = Promise.withResolvers<{ sessionId: string }>();
    mocks.previewImport.mockResolvedValue(preview());
    mocks.importSession.mockReturnValue(pending.promise);
    const props = { labels, locale: "en" as const, onClose: vi.fn(), onImported: vi.fn() };
    const { unmount } = render(<OmpImportDialog {...props} open />);
    await userEvent.click(await screen.findByRole("button", { name: /Fix the parser bug/ }));
    await userEvent.dblClick(screen.getByRole("button", { name: labels.ompImportAction }));
    expect(mocks.importSession).toHaveBeenCalledTimes(1);
    unmount();
    await act(async () => pending.resolve({ sessionId: "old-owner" }));
    expect(props.onImported).not.toHaveBeenCalled();
  });

  it("preserves healthy sources on a partial failure and never falls back from a missing named source", async () => {
    mocks.importSources.mockResolvedValue([omp, { ...omp, id: "agy", name: "Antigravity" }]);
    mocks.importSessions.mockImplementation(async (id) => { if (id === "agy") throw new Error("Unreadable"); return [session]; });
    const props = { labels, locale: "en" as const, onClose: vi.fn(), onImported: vi.fn() };
    const { rerender } = render(<OmpImportDialog {...props} open />);
    expect(await screen.findByRole("alert")).toHaveTextContent(/Antigravity.*Unreadable/);
    expect(screen.getByRole("button", { name: /Fix the parser bug/ })).toBeVisible();
    mocks.importSessions.mockClear();
    rerender(<OmpImportDialog {...props} open initialSourceId="gone" />);
    expect(await screen.findByText(labels.importSourcesEmpty)).toBeVisible();
    expect(mocks.importSessions).not.toHaveBeenCalled();
  });
});
