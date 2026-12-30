import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceRoute } from "../../app/workspace-route";
import { copy } from "../../lib/i18n/app-copy";
import type { AgentEntry, Session } from "../../types";
import { focusSessionsSearch } from "./SessionsPageBar";
import { sessionViewCopy } from "./session-view-copy";
import { useSessionsPage } from "./useSessionsPage";
import type { UpdateSessions } from "./useSessionsBatch";
import { NoticeToast, type AppNotice } from "../../app/NoticeToast";
import type { SessionMenuActions } from "./useSessionMenu";
import { SESSIONS_PAGE } from "./useAllSessions";

const mocks = vi.hoisted(() => ({ listSessions: vi.fn(), confirmSessionMembership: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;
const at = (minute: number) => new Date(Date.UTC(2026, 10, 1, 0, minute)).toISOString();

/** One Core page holding every row: no page token, so the listing ends here. */
function onePage(sessions: Session[]) {
  return { sessions };
}

function session(id: string, minute: number, overrides: Partial<Session> = {}): Session {
  return { id, createdAt: at(minute), updatedAt: at(minute), status: "completed", goal: `Goal ${id}`, runtime: { kind: "local" }, ...overrides };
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
    route, workspace: "/repo", workspaceGeneration: 9, sessions: live, activeRunIds, agents, labels, locale: "en",
    onSetRoute: setRoute, onOpenThread, onNewTask,
    onRename: () => {}, onPin: () => {}, onArchive: () => {}, onDelete: () => {},
    onUpdateSessions: async () => ({ done: [], failed: [] }), onNotice: () => {}, ...actions,
  });
  return (
    <>
      {page.content}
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
  beforeEach(() => vi.resetAllMocks());

  // Two Core pages means more than SESSIONS_PAGE rows rendered in jsdom: about 1 s alone, past Vitest's
  // 5 s default under the full parallel run (M2-L13). The budgets are explicit rather than shrinking what is proved.
  it("reads Core's pages to the end and lists sessions older than the live window", async () => {
    const older = Array.from({ length: SESSIONS_PAGE + 2 }, (_, index) => session(`old${index}`, -1000 - index));
    // Core's page token is opaque; the next page follows it, and the last page carries none.
    mocks.listSessions.mockImplementation(async (limit: number, token: string) => {
      const offset = token ? Number(token.replace("after-", "")) : 0;
      const end = offset + limit;
      return { sessions: older.slice(offset, end), nextPageToken: end < older.length ? `after-${end}` : undefined };
    });
    render(<Harness live={[session("live", 10)]} />);
    await waitFor(() => expect(screen.getByText(labels.sessionsCount(SESSIONS_PAGE + 3))).toBeInTheDocument(), { timeout: 10_000 });
    expect(mocks.listSessions.mock.calls).toEqual([[SESSIONS_PAGE, ""], [SESSIONS_PAGE, `after-${SESSIONS_PAGE}`]]);
    expect(titles()[0]).toBe("Goal live");
  }, 20_000);

  it("counts every folder, files sessions by phase and opens a row", async () => {
    const live = [
      session("run", 9, { status: "running" }),
      session("gate", 8, { status: "waiting_gate" }),
      session("new", 7, { status: "created" }),
      session("done", 6),
    ];
    mocks.listSessions.mockResolvedValue(onePage(live));
    const onOpenThread = vi.fn();
    const user = userEvent.setup();
    render(<Harness live={live} activeRunIds={new Set(["run"])} onOpenThread={onOpenThread} />);
    await waitFor(() => expect(folder(labels.attentionThreads)).toHaveTextContent("1"));
    expect(folder(labels.sessionsFolderAll)).toHaveTextContent("4");
    // An empty folder says no number.
    expect(folder(labels.archivedThreads)).toHaveTextContent(new RegExp(`^${labels.archivedThreads}$`));

    await user.click(folder(labels.attentionThreads));
    expect(titles()).toEqual(["Goal gate"]);
    expect(rows()[0]).toHaveAccessibleName(expect.stringContaining(labels.waiting));
    await user.click(rows()[0]);
    expect(onOpenThread).toHaveBeenCalledWith("gate");
  });

  it("shows the board's four columns, a card per session in its phase's column", async () => {
    const live = [session("gate", 8, { status: "failed" }), session("done", 6)];
    mocks.listSessions.mockResolvedValue(onePage(live));
    render(<Harness live={live} initial={{ kind: "sessions", folder: "all", layout: "board" }} />);
    await waitFor(() => expect(screen.getByRole("region", { name: `${labels.attentionThreads} (1)` })).toBeInTheDocument());
    const column = (name: string, count: number) => screen.getByRole("region", { name: `${name} (${count})` });
    expect(within(column(labels.attentionThreads, 1)).getByRole("button", { name: /Goal gate/ })).toBeInTheDocument();
    expect(within(column(labels.runningThreads, 0)).getByText(labels.sessionsColumnEmpty)).toBeInTheDocument();
    expect(within(column(labels.sessionsFolderCompleted, 1)).getByRole("button", { name: /Goal done/ })).toBeInTheDocument();
  });

  it("switches layouts from the keyboard, keeping the folder, search and the board card's menu", async () => {
    const live = [session("alpha", 3), session("other", 2), session("alpha run", 1, { status: "running" })];
    mocks.listSessions.mockResolvedValue(onePage(live));
    const user = userEvent.setup();
    render(<Harness live={live} />);
    await user.click(folder(labels.sessionsFolderCompleted));
    const search = screen.getByRole("textbox", { name: labels.sessionsSearch });
    await user.type(search, "alpha");
    screen.getByRole("radio", { name: labels.sessionsList }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("radio", { name: labels.sessionsBoard })).toBeChecked();
    const lane = screen.getByRole("region", { name: `${labels.sessionsFolderCompleted} (1)` });
    const card = within(lane).getByRole("button", { name: /Goal alpha/ });
    card.focus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(menuItems().map((item) => item.textContent)).toContain(labels.renameThread);
    await user.keyboard("{Escape}");
    expect(card).toHaveFocus();
    screen.getByRole("radio", { name: labels.sessionsBoard }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("radio", { name: sessionViewCopy.en.map })).toBeChecked();
    expect(screen.getByRole("button", { name: /Goal alpha/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Goal alpha run/ })).toBeNull();
    await user.keyboard("{ArrowRight}");
    expect(titles()).toEqual(["Goal alpha"]);
    expect(search).toHaveValue("alpha");
    expect(mocks.listSessions).toHaveBeenCalledTimes(1);
  });

  it("shows a matching child's actual ancestry and status, supports folds, menus and opening from the map", async () => {
    const live = [
      session("child", 6, { parentSessionId: "parser", title: "Decode bytes", status: "paused_v2" }),
      session("other", 5, { parentSessionId: "parser" }),
      session("archive", 4, { parentSessionId: "parser", archived: true, title: "Decode archive" }),
      session("parser", 3, { parentSessionId: "root" }), session("root", 2),
      session("detached", 1, { parentSessionId: "missing", title: "Decode orphan" }),
    ];
    mocks.listSessions.mockResolvedValue(onePage(live));
    const onOpenThread = vi.fn();
    const user = userEvent.setup();
    render(<Harness live={live} initial={{ kind: "sessions", folder: "all", layout: "map" }} onOpenThread={onOpenThread} />);
    const child = () => screen.queryByRole("button", { name: /^Decode bytes.*paused_v2/ });
    await user.click(screen.getByRole("button", { name: sessionViewCopy.en.children("Goal parser", 2) }));
    expect(child()).toBeNull();
    await user.type(screen.getByRole("textbox", { name: labels.sessionsSearch }), "decode");
    await waitFor(() => expect(child()).toBeInTheDocument());
    expect(screen.queryByText("Goal other")).toBeNull();
    expect(screen.queryByText("Decode archive")).toBeNull();
    expect(screen.queryByText("Decode orphan")).toBeNull();
    expect(screen.getByText(labels.sessionsCount(1))).toBeInTheDocument();
    const map = screen.getByRole("group", { name: sessionViewCopy.en.map });
    const branch = within(map).getByRole("button", { name: new RegExp(`^${labels.sessionsFolderCompleted}`) });
    await user.click(branch);
    expect(child()).toBeNull();
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(screen.getByRole("button", { name: /^Goal root/ })).toHaveFocus();
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(child()).toHaveFocus();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(menuItems().map((item) => item.textContent)).toContain(labels.pinThread);
    await user.keyboard("{Escape}{Enter}");
    expect(onOpenThread).toHaveBeenCalledWith("child");
  });

  it("pages a long topic branch, focuses the newly revealed session and lets the user reset zoom", async () => {
    const live = Array.from({ length: 8 }, (_, index) => session(`feature ${index}`, 10 - index));
    mocks.listSessions.mockResolvedValue(onePage(live));
    const user = userEvent.setup();
    render(<Harness live={live} initial={{ kind: "sessions", folder: "all", layout: "map" }} />);
    const more = await screen.findByRole("button", { name: labels.sessionsShowMore(2) });
    expect(screen.queryByText("Goal feature 6")).toBeNull();
    await user.click(more);
    expect(screen.getByRole("button", { name: /^Goal feature 6/ })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: sessionViewCopy.en.zoomIn }));
    const reset = screen.getByRole("button", { name: sessionViewCopy.en.actualSize });
    expect(reset).toHaveTextContent("125%");
    await user.click(reset);
    expect(reset).toHaveTextContent("100%");
  });

  it("shows the unknown folder and column only while a session is in a status this build does not know (HB-UNK-01)", async () => {
    const known = [session("done", 6)];
    mocks.listSessions.mockResolvedValue(onePage(known));
    const { unmount } = render(<Harness live={known} initial={{ kind: "sessions", folder: "all", layout: "board" }} />);
    await waitFor(() => expect(screen.getByRole("region", { name: `${labels.sessionsFolderCompleted} (1)` })).toBeInTheDocument());
    expect(screen.queryByRole("region", { name: new RegExp(`^${labels.sessionsFolderUnknown}`) })).toBeNull();
    expect(within(screen.getByRole("navigation", { name: labels.sessionsFolders })).queryByRole("button", { name: new RegExp(`^${labels.sessionsFolderUnknown}`) })).toBeNull();
    unmount();

    const mixed = [session("next", 8, { status: "paused_v2" }), session("done", 6)];
    mocks.listSessions.mockResolvedValue(onePage(mixed));
    render(<Harness live={mixed} initial={{ kind: "sessions", folder: "all", layout: "board" }} />);
    const unknown = await screen.findByRole("region", { name: `${labels.sessionsFolderUnknown} (1)` });
    const card = within(unknown).getByRole("button", { name: /Goal next/ });
    // Core's own word is shown, not "Ended".
    expect(card).toHaveAccessibleName(expect.stringContaining("paused_v2"));
    expect(within(screen.getByRole("region", { name: `${labels.sessionsFolderCompleted} (1)` })).queryByRole("button", { name: /Goal next/ })).toBeNull();
    expect(folder(labels.sessionsFolderUnknown)).toHaveTextContent("1");
  });

  it("opens the session menu from a right-click, ⇧F10 and the row's …; a running session cannot be archived or deleted", async () => {
    const live = [session("run", 9, { status: "running" }), session("done", 6, { pinned: true })];
    mocks.listSessions.mockResolvedValue(onePage(live));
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
    mocks.listSessions.mockResolvedValue(onePage(live));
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
    mocks.listSessions.mockResolvedValue(onePage([session("old", 1)]));
    const user = userEvent.setup();
    render(<Harness live={[session("live", 5)]} />);
    await waitFor(() => expect(titles()).toEqual(["Goal live", "Goal old"]));
    await user.click(screen.getByRole("button", { name: "deleted old" }));
    expect(titles()).toEqual(["Goal live"]);
    expect(mocks.listSessions).toHaveBeenCalledTimes(1);
  });

  it("filters as you type, not while an input method composes, and keeps the text over a page visit", async () => {
    const live = [session("a", 3, { goal: "Fix parser" }), session("b", 2, { goal: "Write docs" })];
    mocks.listSessions.mockResolvedValue(onePage(live));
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
    mocks.listSessions.mockResolvedValue(onePage(live));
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

  it("drops a session that left the live window only after the Host confirms absence", async () => {
    const live = [session("a", 3), session("b", 2)];
    mocks.listSessions.mockResolvedValue(onePage(live));
    const membership = Promise.withResolvers<{ sessionId: string; status: "absent" }[]>();
    mocks.confirmSessionMembership.mockReturnValueOnce(membership.promise);
    const { rerender } = render(<Harness live={live} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    rerender(<Harness live={[live[1]]} />);
    expect(titles()).toEqual(["Goal a", "Goal b"]);
    expect(mocks.confirmSessionMembership).toHaveBeenCalledExactlyOnceWith(9, ["a"]);
    await act(async () => membership.resolve([{ sessionId: "a", status: "absent" }]));
    expect(titles()).toEqual(["Goal b"]);
    expect(mocks.listSessions).toHaveBeenCalledTimes(1);
  });

  it("on a failed read, says so, keeps the live sessions and retries", async () => {
    mocks.listSessions.mockRejectedValueOnce(new Error("db locked")).mockResolvedValue(onePage([session("old", 1)]));
    const user = userEvent.setup();
    render(<Harness live={[session("live", 5)]} />);
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(labels.sessionsLoadError));
    expect(screen.getByText(labels.sessionsPartial)).toBeInTheDocument();
    expect(titles()).toEqual(["Goal live"]);
    await user.click(screen.getByRole("button", { name: labels.retry }));
    await waitFor(() => expect(titles()).toEqual(["Goal live", "Goal old"]));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("on a failed re-read, says the rows are the last read's rather than only the recent sessions", async () => {
    // REVIEW_LEDGER M2A1-IR-O05: the earlier complete read is kept, so "recent sessions only" was untrue.
    mocks.listSessions.mockResolvedValueOnce(onePage([session("old", 1)])).mockRejectedValueOnce(new Error("db locked"));
    const user = userEvent.setup();
    render(<Harness live={[session("live", 5)]} />);
    await waitFor(() => expect(titles()).toEqual(["Goal live", "Goal old"]));
    await user.click(screen.getByRole("button", { name: "away" }));
    await user.click(screen.getByRole("button", { name: "back" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(labels.sessionsLoadError));
    expect(screen.getByText(labels.sessionsStale)).toBeInTheDocument();
    expect(screen.queryByText(labels.sessionsPartial)).not.toBeInTheDocument();
    expect(titles()).toEqual(["Goal live", "Goal old"]);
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
    mocks.listSessions.mockResolvedValue(onePage([]));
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

/*
 * Multi-select and batch actions (DESIGN §3.8) over a fake of Core's UpdateSessionUI that changes the
 * session's ui metadata as Core does, with the app's notice and its Undo on screen.
 */
type Update = { ids: string[]; patch: Record<string, unknown> };

function BatchHarness({ initial, activeRunIds = new Set(), calls, refuse = {} }: {
  initial: Session[];
  activeRunIds?: ReadonlySet<string>;
  calls: Update[];
  refuse?: Record<string, string>;
}) {
  const [route, setRoute] = useState<WorkspaceRoute>({ kind: "sessions", folder: "all", layout: "list" });
  const [live, setLive] = useState(initial);
  const [notice, setNotice] = useState<AppNotice | null>(null);
  const onUpdateSessions: UpdateSessions = async (ids, patch, onProgress) => {
    calls.push({ ids: [...ids], patch: { ...patch } });
    const done: string[] = [];
    const failed: { id: string; error: string }[] = [];
    for (const id of ids) {
      if (refuse[id]) failed.push({ id, error: refuse[id] });
      else {
        done.push(id);
        setLive((current) => current.map((item) => item.id === id
          ? { ...item, ...patch }
          : item));
      }
      onProgress?.(done.length + failed.length);
    }
    return { done, failed };
  };
  const page = useSessionsPage({
    route, workspace: "/repo", sessions: live, activeRunIds, agents, labels, locale: "en",
    onSetRoute: setRoute, onOpenThread: () => {}, onNewTask: () => {},
    onRename: () => {}, onPin: () => {}, onArchive: () => {}, onDelete: () => {},
    onUpdateSessions, onNotice: setNotice,
  });
  return (
    <>
      {page.content}
      <NoticeToast notice={notice} closeLabel={labels.close} onDismiss={() => setNotice(null)} />
    </>
  );
}

const box = (title: string) => screen.getByRole("checkbox", { name: labels.sessionsSelectRow(title) });
const bar = () => screen.queryByRole("group", { name: labels.sessionsBatchBar });
// The rows' boxes that are checked, by session title (the bar's own "Select all" box is not a row's).
const checked = () => screen.getAllByRole("checkbox")
  .filter((item) => item.getAttribute("aria-label") !== labels.sessionsSelectAll && (item as HTMLInputElement).checked)
  .map((item) => item.getAttribute("aria-label")!.replace("Select ", ""));
// What the notice toast says on screen (the page has status regions of its own).
const notice = () => document.querySelector(".notice-toast-text")?.textContent ?? "";

describe("All Sessions multi-select", () => {
  beforeEach(() => vi.resetAllMocks());

  it("archives the selection but the session running here, says so, and Undo restores exactly those (AC-A-07)", async () => {
    const initial = [
      session("a", 5), session("run", 4, { status: "running" }), session("b", 3), session("c", 2), session("d", 1),
    ];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const calls: Update[] = [];
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} activeRunIds={new Set(["run"])} calls={calls} />);
    await waitFor(() => expect(titles()).toHaveLength(5));

    rows()[0].focus();
    await user.keyboard("{Meta>}a{/Meta}");
    expect(within(bar()!).getByText(labels.sessionsSelected(5))).toBeInTheDocument();

    await user.click(within(bar()!).getByRole("button", { name: labels.archiveThread }));
    await waitFor(() => expect(titles()).toEqual(["Goal run"]));
    expect(calls).toEqual([{ ids: ["a", "b", "c", "d"], patch: { archived: true } }]);
    expect(notice()).toBe("Archived 4 sessions, skipped 1 running session");
    // Archiving moved the rows out of the folder: the selection is gone with them, and the bar with it.
    expect(bar()).toBeNull();
    expect(folder(labels.archivedThreads)).toHaveTextContent("4");

    await user.click(screen.getByRole("button", { name: labels.undo }));
    await waitFor(() => expect(titles()).toHaveLength(5));
    expect(calls[1]).toEqual({ ids: ["a", "b", "c", "d"], patch: { archived: false } });
    await waitFor(() => expect(notice()).toBe("Restored 4 sessions"));
    expect(screen.queryByRole("button", { name: labels.undo })).toBeNull();
  });

  it("keeps the selection when archiving changed nothing, because the only row runs here", async () => {
    // DESIGN §3.8 clears the selection after Archive "these rows have left this folder"; a batch Core
    // changed nothing in (the one row runs in this process, so it is skipped) leaves the row where it is.
    const initial = [session("run", 2, { status: "running" }), session("a", 1)];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const calls: Update[] = [];
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} activeRunIds={new Set(["run"])} calls={calls} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    await user.click(folder(labels.runningThreads));
    await user.click(box("Goal run"));
    await user.click(within(bar()!).getByRole("button", { name: labels.archiveThread }));
    await waitFor(() => expect(notice()).toBe("Nothing archived, skipped 1 running session"));
    expect(calls).toEqual([{ ids: [], patch: { archived: true } }]);
    // Nothing moved: the row, its selection and the bar are still there, and no Undo was offered.
    expect(titles()).toEqual(["Goal run"]);
    expect(bar()).not.toBeNull();
    expect(checked()).toEqual(["Goal run"]);
    expect(screen.queryByRole("button", { name: labels.undo })).toBeNull();
  });

  it("names what Core refused, with its reason", async () => {
    const initial = [session("a", 2), session("b", 1)];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const calls: Update[] = [];
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} calls={calls} refuse={{ b: "session is running in another process" }} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    await user.click(box("Goal a"));
    await user.click(box("Goal b"));
    await user.click(within(bar()!).getByRole("button", { name: labels.archiveThread }));
    await waitFor(() => expect(notice()).toBe(
      "Archived 1 session; 1 could not be archived: session is running in another process",
    ));
    expect(titles()).toEqual(["Goal b"]);
  });

  it("⇧-click adds a range, ⌘-click flips a row without opening it, ⇧↓ extends from the focused row", async () => {
    const initial = ["a", "b", "c", "d", "e"].map((id, index) => session(id, 10 - index));
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} calls={[]} />);
    await waitFor(() => expect(titles()).toHaveLength(5));

    await user.click(box("Goal b"));
    await user.keyboard("{Shift>}");
    await user.click(box("Goal d"));
    await user.keyboard("{/Shift}");
    expect(checked()).toEqual(["Goal b", "Goal c", "Goal d"]);
    expect(rows()[1].closest("li")).toHaveClass("is-selected");

    await user.keyboard("{Meta>}");
    await user.click(rows()[2]);
    await user.keyboard("{/Meta}");
    expect(checked()).toEqual(["Goal b", "Goal d"]);

    // From a row other than the last change, ⇧↓ anchors there and keeps what was selected.
    rows()[3].focus();
    await user.keyboard("{Shift>}{ArrowDown}{/Shift}");
    expect(rows()[4]).toHaveFocus();
    expect(checked()).toEqual(["Goal b", "Goal d", "Goal e"]);
    expect(within(bar()!).getByText(labels.sessionsSelected(3))).toBeInTheDocument();
  });

  it("Pin keeps the selection and turns into Unpin; Esc clears it and the focus stays in the list", async () => {
    const initial = [session("a", 2), session("b", 1, { pinned: true })];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const calls: Update[] = [];
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} calls={calls} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    rows()[0].focus();
    await user.keyboard("{Meta>}a{/Meta}");
    await user.click(within(bar()!).getByRole("button", { name: labels.pinThread }));
    await waitFor(() => expect(within(bar()!).getByRole("button", { name: labels.unpinThread })).toBeInTheDocument());
    // Only the session that was not pinned yet goes to Core.
    expect(calls).toEqual([{ ids: ["a"], patch: { pinned: true } }]);
    expect(checked()).toHaveLength(2);

    const clear = within(bar()!).getByRole("button", { name: labels.sessionsBatchClear });
    clear.focus();
    await user.keyboard("{Escape}");
    expect(bar()).toBeNull();
    expect(checked()).toEqual([]);
    expect(document.activeElement).toHaveClass("sessions-row");
  });

  it("a new folder starts with nothing selected; ⌘A in the search field is the field's", async () => {
    const initial = [session("a", 2), session("b", 1, { status: "failed" })];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} calls={[]} />);
    await waitFor(() => expect(titles()).toHaveLength(2));
    await user.click(box("Goal b"));
    await user.click(folder(labels.attentionThreads));
    expect(bar()).toBeNull();
    expect(checked()).toEqual([]);

    const field = screen.getByRole("textbox", { name: labels.sessionsSearch });
    await user.type(field, "goal");
    await user.keyboard("{Meta>}a{/Meta}");
    expect(bar()).toBeNull();
  });

  it("takes ⌘A and Esc when a press left the focus on the list or the bar itself, as WKWebView does", async () => {
    // WebKit on macOS focuses a button or a checkbox on a click only when it has an explicit tabindex;
    // otherwise the nearest focusable ancestor, or the body. The list and the bar are that ancestor
    // (DESIGN §3.8; packaged probe m2-a1b); jsdom's click focuses the control, so the test places the focus.
    const initial = [session("a", 3), session("b", 2), session("c", 1)];
    mocks.listSessions.mockResolvedValue(onePage(initial));
    const user = userEvent.setup();
    render(<BatchHarness initial={initial} calls={[]} />);
    await waitFor(() => expect(titles()).toHaveLength(3));
    const list = document.querySelector<HTMLElement>(".sessions-list")!;
    expect(list.tabIndex).toBe(-1);
    act(() => list.focus());
    expect(list).toHaveFocus();
    await user.keyboard("{Meta>}a{/Meta}");
    expect(checked()).toHaveLength(3);

    const group = bar()!;
    act(() => group.focus());
    expect(group).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(bar()).toBeNull();
    expect(checked()).toEqual([]);
    // The bar went with the focus in it: the focus is back on a row, not on the body.
    expect(document.activeElement).toHaveClass("sessions-row");
  });
});
