import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost, ProgramDebugSession, ProgramDebugState } from "../../../lib/program-debug-types";
import { saveExceptionFilters, toggleBreakpoint } from "../../../lib/program-breakpoints";
import type { Session } from "../../../types";
import { DebugHarness, debugLinks } from "../../../test/debug-harness";
import type { DebugLinks } from "./DebugView";

const mocks = vi.hoisted(() => ({
  host: vi.fn(),
  state: vi.fn(),
  grant: vi.fn(),
  start: vi.fn(),
  breakpoints: vi.fn(),
  controlWait: vi.fn(),
  inspect: vi.fn(),
  filters: vi.fn(),
}));

vi.mock("../../../lib/bridge", () => ({
  bridge: {
    programDebugHost: mocks.host,
    programDebugState: mocks.state,
    programDebugGrant: mocks.grant,
    programDebugStart: mocks.start,
    programDebugBreakpoints: mocks.breakpoints,
    programDebugControlWait: mocks.controlWait,
    programDebugInspect: mocks.inspect,
    programDebugExceptionFilters: mocks.filters,
  },
  onRuntimeEvent: () => () => undefined,
}));

const labels = copy.en;
const ROOT = "/repo";
const lldb = { id: "lldb", language: "c", available: true, version: "lldb-dap 19" };
const dlv = { id: "delve", language: "go", available: false, reason: "dlv not found on PATH" };
const configured: ProgramDebugHost = { environment: false, discover: true, source: "setting", adapters: [lldb, dlv] };
const closedGrant = { enabled: false, allowAttach: false, allowEvaluate: false };
const openGrant = { enabled: true, allowAttach: false, allowEvaluate: false };

function conversation(id: string, runtime: Session["runtime"] = { kind: "local" }): Session {
  return { id, createdAt: "", updatedAt: "", status: "idle", goal: id, runtime };
}

/** A debug session of conversation s1, paused at a breakpoint and controlled by you. */
function paused(id: string): ProgramDebugSession {
  return {
    id, sessionId: "s1", adapterId: "lldb", state: "stopped", owner: "human", epoch: 1, threadId: 1, stopEpoch: 1,
    stopReason: "breakpoint", startedAt: "", deadline: "", droppedOutput: 0,
  };
}

type ViewProps = { chatActive?: string; sessions?: Session[]; links?: DebugLinks };

function view(props: ViewProps = {}) {
  return render(<DebugHarness workspace={ROOT} chatActive={props.chatActive} sessions={props.sessions ?? [conversation("s1")]} links={props.links} />);
}

beforeEach(() => {
  localStorage.clear();
  Object.values(mocks).forEach((mock) => mock.mockReset());
  mocks.host.mockResolvedValue(configured);
  mocks.inspect.mockResolvedValue({ threads: [], truncated: false });
});

describe("Run and Debug", () => {
  it("without a debugger, says so and sends the person to Settings", async () => {
    mocks.host.mockResolvedValue({ environment: false, discover: false, source: "", adapters: [] });
    const to = debugLinks();
    view({ links: to });
    await userEvent.click(await screen.findByRole("button", { name: labels.rdOpenSettings }));
    expect(to.onOpenSettings).toHaveBeenCalled();
    expect(mocks.state).not.toHaveBeenCalled();
  });

  it("with the setting switched on after the project opened, offers to reopen instead of Settings", async () => {
    mocks.host.mockResolvedValue({ environment: false, discover: true, source: "", adapters: [] });
    const to = debugLinks();
    view({ links: to });
    expect(await screen.findByText(labels.rdReopenTitle)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: labels.rdReopen }));
    expect(to.onReopenProject).toHaveBeenCalled();
  });

  // DESIGN §3.2: in the project checkout the host is the Agent panel's conversation, but only one
  // that runs there; a new conversation is created on request, never implicitly.
  it("in the project checkout without a usable conversation, creates one on request and opens it", async () => {
    const to = debugLinks();
    view({ chatActive: "", sessions: [], links: to });
    expect(await screen.findByText(labels.rdNoHostNew)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: labels.rdNewConversation }));
    await waitFor(() => expect(to.onOpenConversation).toHaveBeenCalledWith("new"));
    expect(mocks.state).not.toHaveBeenCalled();
  });

  it("does not host debugging in a conversation that runs in another worktree", async () => {
    view({ sessions: [conversation("s1", { kind: "worktree", branch: "lumencortex/s1" })] });
    expect(await screen.findByText(labels.rdNoHostOther)).toBeInTheDocument();
    expect(mocks.state).not.toHaveBeenCalled();
  });

  // AC-D-04: without the grant there is no launch form at all, only the grant card.
  it("asks for the grant before anything can start, and sends exactly what was ticked", async () => {
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: closedGrant } satisfies ProgramDebugState);
    mocks.grant.mockResolvedValue(undefined);
    view();
    const card = await screen.findByRole("region", { name: labels.rdGrantTitle.replace("{title}", "s1") });
    expect(screen.queryByRole("button", { name: labels.rdStart })).toBeNull();
    await userEvent.click(within(card).getByRole("checkbox", { name: labels.rdGrantAttach }));
    await userEvent.click(within(card).getByRole("button", { name: labels.rdGrantAllow }));
    expect(mocks.grant).toHaveBeenCalledWith("s1", { enabled: true, allowAttach: true, allowEvaluate: false });
  });

  // DESIGN §3.4: Start, then each file's saved breakpoints, then configure with a 2 s wait.
  it("launches, sends the checkout's saved breakpoints file by file, then configures", async () => {
    toggleBreakpoint(ROOT, "src/main.c", 12);
    toggleBreakpoint(ROOT, "src/util.c", 3);
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: openGrant } satisfies ProgramDebugState);
    mocks.start.mockResolvedValue({ id: "d1", epoch: 1 });
    mocks.breakpoints.mockImplementation(async (_target, path: string) => {
      if (path === "src/util.c") throw new Error("adapter refused");
      return { breakpoints: [{ line: 12, verified: true }] };
    });
    mocks.controlWait.mockResolvedValue({ session: { id: "d1" }, stop: { reason: "breakpoint" } });
    view();
    await userEvent.type(await screen.findByRole("textbox", { name: labels.rdProgram }), "build/app");
    await userEvent.type(screen.getByRole("textbox", { name: labels.rdArgs }), "--name 'a b'");
    await userEvent.click(screen.getByRole("button", { name: labels.rdStart }));

    await waitFor(() => expect(mocks.controlWait).toHaveBeenCalled());
    expect(mocks.start).toHaveBeenCalledWith({ sessionId: "s1", adapterId: "lldb", program: "build/app", args: ["--name", "a b"], prepareForAttach: false });
    const target = { sessionId: "s1", debugId: "d1", epoch: 1 };
    expect(mocks.breakpoints).toHaveBeenCalledWith(target, "src/main.c", [{ line: 12 }]);
    expect(mocks.breakpoints).toHaveBeenCalledWith(target, "src/util.c", [{ line: 3 }]);
    expect(mocks.controlWait).toHaveBeenCalledWith({ ...target, action: "configure" }, 2, false, false);
  });

  // DESIGN §3.9: the filters remembered for this debugger go with the launch, before configure, and
  // only those the new session's adapter declared (Core refuses a filter the adapter did not declare).
  it("sends the remembered exception filters the adapter supports before configuring", async () => {
    saveExceptionFilters("lldb", ["cpp_throw", "objc_throw"]);
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: openGrant } satisfies ProgramDebugState);
    mocks.start.mockResolvedValue({ id: "d1", epoch: 1, exceptionFilters: ["cpp_throw", "cpp_catch"] });
    mocks.filters.mockResolvedValue({ selected: ["cpp_throw"], supported: ["cpp_throw", "cpp_catch"] });
    mocks.controlWait.mockResolvedValue({ session: { id: "d1" } });
    view();
    await userEvent.type(await screen.findByRole("textbox", { name: labels.rdProgram }), "build/app");
    await userEvent.click(screen.getByRole("button", { name: labels.rdStart }));

    await waitFor(() => expect(mocks.controlWait).toHaveBeenCalled());
    expect(mocks.filters).toHaveBeenCalledWith({ sessionId: "s1", debugId: "d1", epoch: 1 }, ["cpp_throw"]);
    expect(mocks.filters.mock.invocationCallOrder[0]).toBeLessThan(mocks.controlWait.mock.invocationCallOrder[0]);
  });

  it("a filter ticked on your live session is sent now and remembered for the next one", async () => {
    const live = { ...paused("d1"), exceptionFilters: ["cpp_throw", "cpp_catch"] };
    mocks.state.mockResolvedValue({ adapters: [], sessions: [live], grant: openGrant } satisfies ProgramDebugState);
    mocks.filters.mockResolvedValue({ selected: ["cpp_catch"], supported: ["cpp_throw", "cpp_catch"] });
    const first = view();
    const group = await screen.findByRole("group", { name: labels.rdExceptionFilters });
    await userEvent.click(within(group).getByRole("checkbox", { name: "cpp_catch" }));
    await waitFor(() => expect(mocks.filters).toHaveBeenCalledWith({ sessionId: "s1", debugId: "d1", epoch: live.epoch }, ["cpp_catch"]));
    first.unmount();

    view();
    const again = await screen.findByRole("group", { name: labels.rdExceptionFilters });
    expect(within(again).getByRole("checkbox", { name: "cpp_catch" })).toBeChecked();
    expect(within(again).getByRole("checkbox", { name: "cpp_throw" })).not.toBeChecked();
  });

  it("keeps an unavailable debugger listed with Core's reason and does not start it", async () => {
    mocks.host.mockResolvedValue({ ...configured, adapters: [dlv] });
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: openGrant } satisfies ProgramDebugState);
    view();
    expect(await screen.findByText(dlv.reason)).toBeInTheDocument();
    await userEvent.type(screen.getByRole("textbox", { name: labels.rdProgram }), "build/app");
    expect(screen.getByRole("button", { name: labels.rdStart })).toBeDisabled();
  });

  // A leaf value truncated by the narrow side bar must still be readable: focusable, its full value
  // in the accessible name and the tooltip. A disabled button would offer neither.
  it("keeps a paused program's leaf values focusable and readable in full", async () => {
    const long = `"${"x".repeat(200)}"`;
    mocks.state.mockResolvedValue({ adapters: [], sessions: [paused("d1")], grant: openGrant } satisfies ProgramDebugState);
    mocks.inspect.mockImplementation(async (_target, kind: string) => ({
      threads: [{ id: 1, name: "main" }],
      stackFrames: [{ id: 9, name: "main", line: 3, source: { path: "main.c", outsideCheckout: false } }],
      scopes: [{ name: "Locals", variablesReference: 5 }],
      variables: [{ name: "path", value: long, type: "char *", variablesReference: 0 }],
      truncated: false,
      kind,
    }));
    view();
    const leaf = await screen.findByRole("button", { name: new RegExp(`^path\\s*${long}`) });
    expect(leaf).toBeEnabled();
    expect(leaf).toHaveAttribute("title", `path: char * = ${long}`);
    leaf.focus();
    expect(leaf).toHaveFocus();
  });
});
