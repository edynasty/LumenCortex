import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceRoute } from "../../app/workspace-route";
import { copy } from "../../lib/i18n/app-copy";
import type { AgentEntry, Session } from "../../types";
import { focusSessionsSearch } from "./SessionsPageBar";
import { useSessionsPage } from "./useSessionsPage";
import type { SessionMenuActions } from "./useSessionMenu";
import { SESSIONS_PAGE } from "./useAllSessions";

const mocks = vi.hoisted(() => ({ listSessions: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { listSessions: mocks.listSessions } }));

const labels = copy.en;
const at = (minute: number) => new Date(Date.UTC(2026, 10, 1, 0, minute)).toISOString();

function session(id: string, minute: number, overrides: Partial<Session> = {}): Session {
  return { id, createdAt: at(minute), updatedAt: at(minute), status: "completed", goal: `Goal ${id}`, ...overrides };
}

const agents = [{ id: "agent", name: "Agent", builtin: true } as AgentEntry];

type HarnessProps = {
  initial?: WorkspaceRoute;
  live: Session[];
  activeRunIds?: ReadonlySet<string>;
  onOpenThread?: (id: string) => void;
  onNewTask?: () => void;
  actions?: Partial<SessionMenuActions>;
};

function Harness({ initial = { kind: "sessions", folder: "all", layout: "list" }, live, activeRunIds = new Set(), onOpenThread = () => {}, onNewTask = () => {}, actions = {} }: HarnessProps) {
  const [route, setRoute] = useState<WorkspaceRoute>(initial);
  const page = useSessionsPage({
    route, workspace: "/repo", sessions: live, activeRunIds, agents, labels, locale: "en",
    onSetRoute: setRoute, onOpenThread, onNewTask,
    onRename: () => {}, onPin: () => {}, onArchive: () => {}, onDelete: () => {}, ...actions,
  });
  return (
    <>
      <aside>{page.sidebar}</aside>
      <main>{page.content}</main>
      <button type="button" onClick={() => setRoute({ kind: "context" })}>away</button>
      <button type="button" onClick={() => setRoute({ kind: "sessions", folder: "all", layout: "list" })}>back</button>
      <button type="button" onClick={() => page.forget(["old"])}>deleted old</button>
    </>
  );
}

// The rows, without each row's "…" (the session menu's mouse trigger).
const rows = () => within(screen.getByRole("list", { name: labels.allSessions })).getAllByRole("button").filter((button) => !button.hasAttribute("aria-haspopup"));
const titles = () => rows().map((row) => row.getAttribute("title"));
const folder = (name: string) => within(screen.getByRole("navigation", { name: labels.sessionsFolders })).getByRole("button", { name: new RegExp(`^${name}`) });
const menuItems = () => within(screen.getByRole("menu", { name: labels.threadMenu })).getAllByRole("menuitem");

describe("All Sessions page", () => {
  beforeEach(() => mocks.listSessions.mockReset());

  it("reads Core's pages to the end and lists sessions older than the live window", async () => {
    const older = Array.from({ length: SESSIONS_PAGE + 2 }, (_, index) => session(`old${index}`, -1000 - index));
    mocks.listSessions.mockImplementation(async (limit: number, offset: number) => older.slice(offset, offset + limit));
    render(<Harness live={[session("live", 10)]} />);
    await waitFor(() => expect(screen.getByText(labels.sessionsCount(SESSIONS_PAGE + 3))).toBeInTheDocument());
    expect(mocks.listSessions.mock.calls).toEqual([[SESSIONS_PAGE, 0], [SESSIONS_PAGE, SESSIONS_PAGE]]);
    expect(titles()[0]).toBe("Goal live");
  });

  it("counts every folder, files sessions by phase and opens a row", async () => {
    const live = [
      session("run", 9, { status: "running" }),
      session("gate", 8, { status: "waiting_gate" }),
      session("new", 7, { status: "created" }),
      session("done", 6),
    ];
    mocks.listSessions.mockResolvedValue(live);
    const onOpenThread = vi.fn();
    const user = userEvent.setup();
    render(<Harness live={live} activeRunIds={new Set(["run"])} onOpenThread={onOpenThread} />);
    await waitFor(() => expect(folder(labels.attentionThreads)).toHaveTextContent("1"));
    expect(folder(labels.sessionsFolderAll)).toHaveTextContent("4");
    expect(folder(labels.archivedThreads)).toHaveTextContent("0");

    await user.click(folder(labels.attentionThreads));
    expect(titles()).toEqual(["Goal gate"]);
    expect(rows()[0]).toHaveAccessibleName(expect.stringContaining(labels.waiting));
    await user.click(rows()[0]);
    expect(onOpenThread).toHaveBeenCalledWith("gate");
  });

  it("shows the board's four columns, a card per session in its phase's column", async () => {
    const live = [session("gate", 8, { status: "failed" }), session("done", 6)];
    mocks.listSessions.mockResolvedValue(live);
    render(<Harness live={live} initial={{ kind: "sessions", folder: "all", layout: "board" }} />);
    await waitFor(() => expect(screen.getByRole("region", { name: `${labels.attentionThreads} (1)` })).toBeInTheDocument());
    const column = (name: string, count: number) => screen.getByRole("region", { name: `${name} (${count})` });
    expect(within(column(labels.attentionThreads, 1)).getByRole("button", { name: /Goal gate/ })).toBeInTheDocument();
    expect(within(column(labels.runningThreads, 0)).getByText(labels.sessionsColumnEmpty)).toBeInTheDocument();
    expect(within(column(labels.sessionsFolderCompleted, 1)).getByRole("button", { name: /Goal done/ })).toBeInTheDocument();
  });

  it("opens the session menu from a right-click, ⇧F10 and the row's …; a running session cannot be archived or deleted", async () => {
    const live = [session("run", 9, { status: "running" }), session("done", 6, { metadata: { ui: { pinned: true } } })];
    mocks.listSessions.mockResolvedValue(live);
    const actions = { onRename: vi.fn(), onPin: vi.fn(), onArchive: vi.fn(), onDelete: vi.fn() };
    const user = userEvent.setup();
    render(<Harness live={live} activeRunIds={new Set(["run"])} actions={actions} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    const [run, done] = rows();

    await user.pointer({ keys: "[MouseRight]", target: done });
    expect(menuItems().map((item) => item.textContent)).toEqual([labels.renameThread, labels.unpinThread, labels.archiveThread, labels.deleteThread]);
    expect(done.closest("li")).toHaveClass("is-menu-open");
    await user.click(screen.getByRole("menuitem", { name: labels.archiveThread }));
    expect(actions.onArchive).toHaveBeenCalledWith("done", true);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();

    run.focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(screen.getByRole("menuitem", { name: labels.archiveThread })).toBeDisabled();
    expect(screen.getByRole("menuitem", { name: labels.deleteThread })).toBeDisabled();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(run).toHaveFocus();

    // The "…" focuses its row first, so the rename dialog gives the focus back to the row.
    await user.click(within(done.closest("li")!).getByRole("button", { name: labels.threadMenu }));
    await user.click(screen.getByRole("menuitem", { name: labels.renameThread }));
    const field = screen.getByRole("textbox", { name: labels.renameThread });
    expect(field).toHaveFocus();
    await user.clear(field);
    await user.type(field, "Ship it{Enter}");
    expect(actions.onRename).toHaveBeenCalledWith("done", "Ship it");
    await waitFor(() => expect(done).toHaveFocus());

    await user.pointer({ keys: "[MouseRight]", target: done });
    await user.click(screen.getByRole("menuitem", { name: labels.deleteThread }));
    expect(actions.onDelete).toHaveBeenCalledWith("done");
  });

  it("sorts by a column whose name is clicked", async () => {
    const live = [session("b", 3, { goal: "beta" }), session("a", 2, { goal: "Alpha" }), session("c", 1, { goal: "gamma" })];
    mocks.listSessions.mockResolvedValue(live);
    const user = userEvent.setup();
    render(<Harness live={live} />);
    await waitFor(() => expect(titles()).toEqual(["beta", "Alpha", "gamma"]));
    const header = (cell: string) => document.querySelector<HTMLButtonElement>(`.sessions-head button.sessions-cell-${cell}`)!;
    await user.click(header("title"));
    expect(titles()).toEqual(["Alpha", "beta", "gamma"]);
    // The page bar's sort control shows the same state.
    expect(document.querySelector(".sessions-sort")).toHaveTextContent(labels.sessionsSortTitle);
    await user.click(header("time"));
    expect(titles()).toEqual(["beta", "Alpha", "gamma"]);
  });

  it("drops a deleted session older than the live window without another read", async () => {
    mocks.listSessions.mockResolvedValue([session("old", 1)]);
    const user = userEvent.setup();
    render(<Harness live={[session("live", 5)]} />);
    await waitFor(() => expect(titles()).toEqual(["Goal live", "Goal old"]));
    await user.click(screen.getByRole("button", { name: "deleted old" }));
    expect(titles()).toEqual(["Goal live"]);
    expect(mocks.listSessions).toHaveBeenCalledTimes(1);
  });

  it("filters as you type, not while an input method composes, and keeps the text over a page visit", async () => {
    const live = [session("a", 3, { goal: "Fix parser" }), session("b", 2, { goal: "Write docs" })];
    mocks.listSessions.mockResolvedValue(live);
    const user = userEvent.setup();
    render(<Harness live={live} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    const field = screen.getByRole("textbox", { name: labels.sessionsSearch });

    act(() => {
      field.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
    });
    await user.type(field, "zz");
    expect(titles()).toHaveLength(2);
    act(() => {
      field.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true }));
    });
    await user.clear(field);
    await user.type(field, "PARSER");
    await waitFor(() => expect(titles()).toEqual(["Fix parser"]));

    await user.click(screen.getByRole("button", { name: "away" }));
    await user.click(screen.getByRole("button", { name: "back" }));
    await waitFor(() => expect(titles()).toEqual(["Fix parser"]));
    expect(screen.getByRole("textbox", { name: labels.sessionsSearch })).toHaveValue("PARSER");

    await user.clear(screen.getByRole("textbox", { name: labels.sessionsSearch }));
    await user.type(screen.getByRole("textbox", { name: labels.sessionsSearch }), "nothing");
    await waitFor(() => expect(screen.getByText(labels.sessionsNoMatch)).toBeInTheDocument());
    // The empty state's button, not the field's own clear button.
    const empty = screen.getByText(labels.sessionsNoMatch).closest<HTMLElement>(".desktop-empty-state")!;
    await user.click(within(empty).getByRole("button", { name: labels.clearFilter }));
    expect(screen.getByRole("textbox", { name: labels.sessionsSearch })).toHaveValue("");
  });

  it("walks rows with the arrow keys and focuses the search for ⌘F", async () => {
    const live = [session("a", 3), session("b", 2), session("c", 1)];
    mocks.listSessions.mockResolvedValue(live);
    const user = userEvent.setup();
    render(<Harness live={live} />);
    await waitFor(() => expect(titles()).toHaveLength(3));
    rows()[0].focus();
    await user.keyboard("{ArrowDown}");
    expect(rows()[1]).toHaveFocus();
    await user.keyboard("{End}");
    expect(rows()[2]).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(rows()[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(rows()[0]).toHaveFocus();

    expect(focusSessionsSearch()).toBe(true);
    expect(screen.getByRole("textbox", { name: labels.sessionsSearch })).toHaveFocus();
  });

  it("drops a session the live window deleted without another read", async () => {
    const live = [session("a", 3), session("b", 2)];
    mocks.listSessions.mockResolvedValue(live);
    const { rerender } = render(<Harness live={live} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    rerender(<Harness live={[live[1]]} />);
    expect(titles()).toEqual(["Goal b"]);
    expect(mocks.listSessions).toHaveBeenCalledTimes(1);
  });

  it("on a failed read, says so, keeps the live sessions and retries", async () => {
    mocks.listSessions.mockRejectedValueOnce(new Error("db locked")).mockResolvedValue([session("old", 1)]);
    const user = userEvent.setup();
    render(<Harness live={[session("live", 5)]} />);
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(labels.sessionsLoadError));
    expect(screen.getByText(labels.sessionsPartial)).toBeInTheDocument();
    expect(titles()).toEqual(["Goal live"]);
    await user.click(screen.getByRole("button", { name: labels.retry }));
    await waitFor(() => expect(titles()).toEqual(["Goal live", "Goal old"]));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("on a failed read with nothing to show, states the failure instead of an empty filter", async () => {
    // DESIGN §3.7: a failed read puts the reason and Retry in the banner; with no live session merged
    // there is nothing to filter, so "no sessions match" (and its Clear filter / Show all buttons) is wrong.
    mocks.listSessions.mockRejectedValueOnce(new Error("db locked"));
    render(<Harness live={[]} />);
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(labels.sessionsLoadError));
    expect(screen.queryByText(labels.sessionsNoMatch)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.clearFilter })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: labels.retry })).toBeInTheDocument();
  });

  it("offers a new session in a project with none", async () => {
    mocks.listSessions.mockResolvedValue([]);
    const onNewTask = vi.fn();
    const user = userEvent.setup();
    render(<Harness live={[]} onNewTask={onNewTask} />);
    await user.click(await screen.findByRole("button", { name: labels.newTask }));
    expect(onNewTask).toHaveBeenCalled();
    expect(screen.getByText(labels.sessionsEmpty)).toBeInTheDocument();
  });

  it("does not read Core while the page is hidden", () => {
    render(<Harness live={[]} initial={{ kind: "context" }} />);
    expect(mocks.listSessions).not.toHaveBeenCalled();
  });
});
