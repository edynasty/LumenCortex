import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { useRef, useState, type ComponentProps } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { TerminalOutput } from "../../lib/bridge";

// xterm draws to a canvas jsdom does not have. The stand-in keeps what the panel relies on, per instance:
// one data listener (what the person types), focus, disposal, the host it opened in, and a size the fit
// addon sets from `size` (so a refit after a resize has something new to tell Core).
type FakeTerminal = { type: (data: string) => void; focused: number; disposed: boolean; host: HTMLElement | null; data: Uint8Array[] };
const terminals = vi.hoisted(() => [] as FakeTerminal[]);
const commands = vi.hoisted(() => vi.fn<(terminal: FakeTerminal, action: string) => void>());
// Runs when a view opens its xterm: between the panel's mount and the focus it then carries out.
const opened = vi.hoisted(() => ({ hook: undefined as (() => void) | undefined }));
const size = vi.hoisted(() => ({ cols: 80, rows: 24 }));
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    options: Record<string, unknown> = {};
    private listener: (data: string) => void = () => undefined;
    private fake: FakeTerminal = { type: (data) => this.listener(data), focused: 0, disposed: false, host: null, data: [] };
    constructor() {
      terminals.push(this.fake);
    }
    loadAddon(addon: { activate: (terminal: unknown) => void }) {
      addon.activate(this);
    }
    open(host: HTMLElement) {
      this.fake.host = host;
      opened.hook?.();
    }
    reset() {}
    scrollToTop() { commands(this.fake, "top"); }
    scrollToBottom() { commands(this.fake, "bottom"); }
    clear() { commands(this.fake, "clear"); }
    selectAll() { commands(this.fake, "select"); }
    write(data: Uint8Array | string, callback?: () => void) {
      if (typeof data !== "string") this.fake.data.push(data);
      callback?.();
    }
    dispose() {
      this.fake.disposed = true;
    }
    focus() {
      this.fake.focused += 1;
    }
    onData(listener: (data: string) => void) {
      this.listener = listener;
      return { dispose: () => undefined };
    }
  },
}));
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    private terminal: { cols: number; rows: number } | null = null;
    activate(terminal: { cols: number; rows: number }) {
      this.terminal = terminal;
    }
    fit() {
      if (!this.terminal) return;
      this.terminal.cols = size.cols;
      this.terminal.rows = size.rows;
    }
  },
}));
vi.mock("@xterm/xterm/css/xterm.css", () => ({}));
const mocks = vi.hoisted(() => ({
  terminalWrite: vi.fn(),
  terminalClose: vi.fn(),
  terminalResize: vi.fn(),
  list: vi.fn(),
  attach: vi.fn(),
  detach: vi.fn(),
  output: [] as ((event: TerminalOutput & { observer?: string; outputGap?: boolean; nextOffset?: string }) => void)[],
  exit: [] as ((event: { id: string; code: number }) => void)[],
}));
vi.mock("../../lib/bridge", () => ({
  bridge: {
    terminalWrite: mocks.terminalWrite, terminalClose: mocks.terminalClose, terminalResize: mocks.terminalResize,
    managedTerminals: mocks.list, attachManagedTerminal: mocks.attach, detachManagedTerminal: mocks.detach,
  },
  onManagedTerminalOutput: (listener: typeof mocks.output[number]) => {
    mocks.output.push(listener);
    return () => mocks.output.splice(mocks.output.indexOf(listener), 1);
  },
  onManagedTerminalExit: (listener: typeof mocks.exit[number]) => {
    mocks.exit.push(listener);
    return () => mocks.exit.splice(mocks.exit.indexOf(listener), 1);
  },
  onTerminalOutput: (listener: (event: { id: string; data: string }) => void) => {
    mocks.output.push(listener);
    return () => mocks.output.splice(mocks.output.indexOf(listener), 1);
  },
  onTerminalExit: (listener: (event: { id: string; code: number }) => void) => {
    mocks.exit.push(listener);
    return () => mocks.exit.splice(mocks.exit.indexOf(listener), 1);
  },
}));

import TerminalPanel from "../inspector/TerminalPanel";
import TerminalDock from "./TerminalDock";
import { HarnessTerminalContext, loginCommand, useHarnessTerminal } from "./harness-login";
import { useTerminalFocusGuard } from "./useTerminalInstances";

const labels = copy.en;
const trusted = { trusted: true, trusting: false, onTrust: async () => "" };
const project = { key: "", name: "Project checkout", path: "/repo" };

/** Starts that answer term-1, term-2, … in order. */
function counter() {
  let next = 0;
  return vi.fn(async () => `term-${(next += 1)}`);
}

function panel(start: (cols: number, rows: number) => Promise<string>, workspace = "/repo", workspaceGeneration?: number) {
  return (
    <TerminalPanel
      workspace={workspace}
      workspaceGeneration={workspaceGeneration}
      workspaceOpen
      checkout={project}
      start={start}
      trust={trusted}
      visible
      focusRequest={0}
      onClose={() => undefined}
      labels={labels}
    />
  );
}

function LoginDock({ start, digest = "v1", generation = 6, allowed = true, loaded = true }: {
  start: () => Promise<string>; digest?: string; generation?: number; allowed?: boolean; loaded?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const terminal = useHarnessTerminal("/repo", generation, allowed, digest, () => setOpen(true), vi.fn());
  const command = loginCommand({ id: "omp", label: "OMP", loginCommand: "omp login" })!;
  return <HarnessTerminalContext.Provider value={terminal}>
    <button onClick={() => terminal.open(command)}>Login</button>
    {open && loaded && <TerminalDock {...panel(start, "/repo", generation).props} />}
  </HarnessTerminalContext.Provider>;
}

const addButton = () => screen.getByRole("button", { name: new RegExp(`^${labels.terminalAdd}`) });
const tabs = () => within(screen.getByRole("tablist", { name: labels.terminalTabs })).getAllByRole("tab");
const tabName = (ordinal: number) => fill(labels.terminalTabLabel, { ordinal, checkout: project.name });
const hosts = () => [...document.querySelectorAll<HTMLElement>(".terminal-host")];

async function add(times = 1) {
  for (let index = 0; index < times; index += 1) await act(async () => addButton().click());
}

describe("TerminalPanel with several terminals", () => {
  beforeEach(() => {
    vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
    // jsdom lays nothing out; a host is as wide as a shown element would be, and 0 inside a hidden one.
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.closest("[hidden]") ? 0 : 640;
    });
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) {
      return this.closest("[hidden]") ? 0 : 240;
    });
    terminals.length = 0;
    commands.mockClear();
    mocks.output.length = 0;
    mocks.exit.length = 0;
    size.cols = 80;
    size.rows = 24;
    for (const mock of [mocks.terminalWrite, mocks.terminalClose, mocks.terminalResize, mocks.attach, mocks.detach]) mock.mockReset().mockResolvedValue(undefined);
    mocks.list.mockReset();
    opened.hook = undefined;
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it.each([["omp", "omp login"], ["agy", "agy acp --login"], ["my-acp", "my-agent auth --interactive"]] as const)("writes %s login once to a fresh shell, not the restored process", async (id, command) => {
    mocks.list.mockResolvedValue([{ id: "restore-me", cwdKind: "workspace", cols: 80, rows: 24 }]);
    const start = counter();
    const request = { login: loginCommand({ id, label: id, loginCommand: command })!, isCurrent: () => true };
    const value = { request, open: vi.fn(), consume: vi.fn() };
    const dock = <HarnessTerminalContext.Provider value={value}><TerminalDock {...panel(start, "/repo", 6).props} /></HarnessTerminalContext.Provider>;
    const view = render(dock);
    await act(async () => undefined);
    view.rerender(dock);
    expect(start).toHaveBeenCalledTimes(1);
    expect(mocks.terminalWrite).toHaveBeenCalledExactlyOnceWith("term-1", command + "\r");
    expect(value.consume).toHaveBeenCalledExactlyOnceWith(request, false);
  });
  it.each([
    { digest: "v2" }, { generation: 7 }, { allowed: false },
  ])("drops a click when its scope changes before the terminal loads: %j", async (change) => {
    const start = counter();
    mocks.list.mockResolvedValue([{ id: "existing", cwdKind: "workspace" }]);
    const view = render(<LoginDock start={start} loaded={false} />);
    fireEvent.click(screen.getByText("Login"));
    view.rerender(<LoginDock start={start} loaded={false} {...change} />);
    await act(async () => view.rerender(<LoginDock start={start} />));
    expect(mocks.attach).toHaveBeenCalledTimes(1);
    expect(start).not.toHaveBeenCalled();
    expect(mocks.terminalWrite).not.toHaveBeenCalled();
  });

  it("invalidates a login during inventory and accepts only a fresh click for the new revision", async () => {
    const inventory = Promise.withResolvers<{ id: string; cwdKind: string }[]>();
    mocks.list.mockReturnValue(inventory.promise);
    const start = counter();
    const view = render(<LoginDock start={start} />);
    fireEvent.click(screen.getByText("Login"));
    expect(mocks.list).toHaveBeenCalledTimes(1);
    view.rerender(<LoginDock start={start} digest="v2" />);
    await act(async () => inventory.resolve([{ id: "existing", cwdKind: "workspace" }]));
    expect(start).not.toHaveBeenCalled();
    expect(mocks.terminalWrite).not.toHaveBeenCalled();
    await act(async () => { fireEvent.click(screen.getByText("Login")); });
    expect(mocks.terminalWrite).toHaveBeenCalledExactlyOnceWith("term-1", "omp login\r");
  });

  it.each([true, false])("checks the registry again when a slow shell starts (managed: %s)", async (managed) => {
    mocks.list.mockResolvedValue(managed ? [] : undefined);
    const shell = Promise.withResolvers<string>();
    const start = vi.fn(() => shell.promise);
    const view = render(<LoginDock start={start} />);
    await act(async () => { fireEvent.click(screen.getByText("Login")); });
    expect(start).toHaveBeenCalledTimes(1);
    view.rerender(<LoginDock start={start} digest="v2" />);
    view.rerender(<LoginDock start={start} />);
    await act(async () => shell.resolve("new-shell"));
    await act(async () => terminals[0].type("manual input"));
    expect(mocks.terminalWrite).toHaveBeenCalledExactlyOnceWith("new-shell", "manual input");
  });

  it("reattaches the listed terminal, shows an output gap, and resumes only the consumed offset", async () => {
    mocks.list.mockResolvedValue([{ id: "managed-ref-6", cwdKind: "workspace", cols: 80, rows: 24 }]);
    const start = counter();
    const dock = <TerminalDock {...panel(start, "/repo", 6).props} />;
    const view = render(dock);
    await act(async () => undefined);
    expect(start).not.toHaveBeenCalled();
    const [id, observer] = mocks.attach.mock.calls[0];
    expect(mocks.attach.mock.calls).toEqual([[id, observer, "0", 6]]);
    expect(id).toBe("managed-ref-6");

    await act(async () => mocks.output[0]({ id, observer: "stale-view", data: "", outputGap: true, nextOffset: "400" }));
    expect(screen.queryByText(labels.terminalOutputOmitted)).not.toBeInTheDocument();
    await act(async () => {
      mocks.output[0]({ id, observer, data: "", outputGap: true, nextOffset: "32" });
      mocks.output[0]({ id, observer, data: btoa("marker"), nextOffset: "38" });
    });
    expect(screen.getByRole("status")).toHaveTextContent(labels.terminalOutputOmitted);
    expect(screen.getByText(labels.terminalOutputOmitted)).toBeVisible();
    expect(terminals[0].data).toEqual([Uint8Array.from([109, 97, 114, 107, 101, 114])]);
    view.unmount();
    expect(mocks.detach).toHaveBeenCalledWith(id, observer);
    expect(mocks.terminalClose).not.toHaveBeenCalled();

    render(dock);
    await act(async () => undefined);
    const [, reattached] = mocks.attach.mock.calls[1];
    expect(reattached).not.toBe(observer);
    expect(mocks.attach.mock.calls[1]).toEqual([id, reattached, "38", 6]);
    expect(start).not.toHaveBeenCalled();
    await act(async () => screen.getByRole("button", { name: /^Kill / }).click());
    expect(mocks.terminalClose).toHaveBeenCalledExactlyOnceWith(id);
    expect(mocks.detach).toHaveBeenCalledWith(id, reattached);
  });

  it("surfaces an unknown write answer and never sends the input again", async () => {
    mocks.list.mockResolvedValue([{ id: "managed-input", cwdKind: "workspace", cols: 80, rows: 24 }]);
    mocks.terminalWrite.mockRejectedValueOnce(new Error("OUTCOME_UNKNOWN"));
    render(<TerminalDock {...panel(counter(), "/repo", 7).props} />);
    await act(async () => undefined);
    await act(async () => terminals[0].type("enter once"));
    expect(screen.getByRole("alert")).toHaveTextContent("OUTCOME_UNKNOWN");
    await act(async () => screen.getByRole("button", { name: labels.terminalAttach }).click());
    expect(mocks.attach).toHaveBeenCalledTimes(2);
    expect(mocks.terminalWrite).toHaveBeenCalledExactlyOnceWith("managed-input", "enter once");
  });
  it("keeps keystrokes typed before the view is attached and sends them in order once it is", async () => {
    mocks.list.mockResolvedValue([{ id: "managed-early", cwdKind: "workspace", cols: 80, rows: 24 }]);
    const attached = Promise.withResolvers<void>();
    mocks.attach.mockReturnValueOnce(attached.promise);
    render(<TerminalDock {...panel(counter(), "/repo", 8).props} />);
    await act(async () => undefined);
    expect(mocks.attach).toHaveBeenCalledTimes(1);
    await act(async () => {
      terminals[0].type("t");
      terminals[0].type("ouch");
    });
    expect(mocks.terminalWrite).not.toHaveBeenCalled();
    await act(async () => attached.resolve());
    expect(mocks.terminalWrite.mock.calls).toEqual([["managed-early", "t"], ["managed-early", "ouch"]]);
  });
  describe("in a project that is not trusted", () => {
    const refusal = "WORKSPACE_UNTRUSTED: ";
    const trustButton = () => screen.getByRole("button", { name: labels.mcpTrustWorkspace });
    /** App's part: trusting asks Core, then the new config says so. `answers` are Core's, "" for trusted. */
    function Project({ start, answers, generation }: { start: () => Promise<string>; answers: Promise<string>[]; generation: number }) {
      const [trust, setTrust] = useState({ trusted: false, trusting: false });
      const onTrust = async () => {
        setTrust({ trusted: false, trusting: true });
        const failure = await answers.shift()!;
        setTrust({ trusted: !failure, trusting: false });
        return failure;
      };
      return <>
        <button type="button" onClick={() => void onTrust()}>trust elsewhere</button>
        <TerminalDock {...panel(start, "/repo", generation).props} trust={{ ...trust, onTrust }} />
      </>;
    }
    beforeEach(() => mocks.list.mockResolvedValue([]));

    it("explains the refusal without Core's code, and starts the terminal in place once trusted there", async () => {
      const start = vi.fn<() => Promise<string>>().mockRejectedValueOnce(refusal).mockResolvedValue("managed-trusted");
      const answer = Promise.withResolvers<string>();
      render(<Project start={start} answers={[answer.promise]} generation={20} />);
      await act(async () => undefined);
      expect(screen.getByText(labels.terminalUntrusted)).toBeVisible();
      expect(document.body).not.toHaveTextContent("WORKSPACE_UNTRUSTED");
      expect(hosts()[0]).not.toBeVisible();

      await act(async () => terminals[0].type("typed at the refused shell"));
      trustButton().focus();
      await act(async () => trustButton().click());
      expect(screen.getByRole("button", { name: labels.mcpTrusting })).toBeDisabled();
      expect(start).toHaveBeenCalledTimes(1);
      await act(async () => answer.resolve(""));
      expect(start).toHaveBeenCalledTimes(2);
      expect(mocks.attach.mock.calls.map(([id]) => id)).toEqual(["managed-trusted"]);
      expect(mocks.terminalWrite).not.toHaveBeenCalled();
      await act(async () => terminals[0].type("typed at the shell"));
      expect(mocks.terminalWrite.mock.calls).toEqual([["managed-trusted", "typed at the shell"]]);
      expect(screen.queryByText(labels.terminalUntrusted)).not.toBeInTheDocument();
      expect(hosts()[0]).toBeVisible();
      expect(terminals).toHaveLength(1);
      expect(terminals[0].focused).toBe(1);
    });

    it("says why trusting failed, starts nothing, and can be asked again", async () => {
      const start = vi.fn<() => Promise<string>>().mockRejectedValueOnce(refusal).mockResolvedValue("managed-retry");
      render(<Project start={start} answers={[Promise.resolve("PRECONDITION_FAILED: changed"), Promise.resolve("")]} generation={21} />);
      await act(async () => undefined);
      await act(async () => trustButton().click());
      expect(screen.getByRole("alert")).toHaveTextContent(fill(labels.terminalTrustFailed, { reason: labels.hostErrors.PRECONDITION_FAILED }));
      expect(start).toHaveBeenCalledTimes(1);
      await act(async () => trustButton().click());
      expect(start).toHaveBeenCalledTimes(2);
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    });

    it("starts every refused tab when the project is trusted elsewhere, and takes no focus", async () => {
      const start = vi.fn<() => Promise<string>>().mockRejectedValueOnce(refusal).mockRejectedValueOnce(refusal)
        .mockResolvedValueOnce("managed-a").mockResolvedValueOnce("managed-b");
      render(<Project start={start} answers={[Promise.resolve("")]} generation={22} />);
      await act(async () => undefined);
      await act(async () => addButton().click());
      const focused = terminals.map((terminal) => terminal.focused);
      await act(async () => screen.getByRole("button", { name: "trust elsewhere" }).click());
      expect(mocks.attach.mock.calls.map(([id]) => id).sort()).toEqual(["managed-a", "managed-b"]);
      expect(terminals.map((terminal) => terminal.focused)).toEqual(focused);
    });

    it("reattaches a running terminal it may not observe, without starting another", async () => {
      mocks.list.mockResolvedValue([{ id: "managed-running", cwdKind: "workspace", cols: 80, rows: 24 }]);
      mocks.attach.mockRejectedValueOnce(refusal);
      const start = vi.fn<() => Promise<string>>();
      render(<Project start={start} answers={[Promise.resolve("")]} generation={23} />);
      await act(async () => undefined);
      expect(screen.queryByRole("button", { name: labels.terminalAttach })).not.toBeInTheDocument();
      await act(async () => terminals[0].type("typed at the notice"));
      await act(async () => trustButton().click());
      expect(mocks.terminalWrite).not.toHaveBeenCalled();
      expect(mocks.attach.mock.calls.map(([id]) => id)).toEqual(["managed-running", "managed-running"]);
      expect(start).not.toHaveBeenCalled();
      expect(screen.queryByText(labels.terminalUntrusted)).not.toBeInTheDocument();
    });

    it("stops taking input once a running terminal refuses it, and runs none of it after the trust", async () => {
      mocks.list.mockResolvedValue([{ id: "managed-revoked", cwdKind: "workspace", cols: 80, rows: 24 }]);
      render(<Project start={vi.fn()} answers={[Promise.resolve("")]} generation={24} />);
      await act(async () => undefined);
      mocks.terminalWrite.mockRejectedValueOnce(refusal);
      await act(async () => terminals[0].type("refused"));
      expect(screen.getByText(labels.terminalUntrusted)).toBeVisible();
      await act(async () => terminals[0].type("typed at the notice"));
      await act(async () => trustButton().click());
      expect(mocks.attach).toHaveBeenCalledTimes(2);
      expect(mocks.terminalWrite.mock.calls).toEqual([["managed-revoked", "refused"]]);
    });
  });
  describe("a focus request from outside the panel (it opened)", () => {
    // The panel's owner as WorkspacePanel keeps it: the guard re-read on each request, voided by a press outside.
    function Owner({ request, ...props }: ComponentProps<typeof TerminalDock> & { request: number }) {
      const container = useRef<HTMLDivElement>(null);
      const focusGuard = useTerminalFocusGuard(request, container);
      return <div ref={container}><TerminalDock {...props} focusRequest={request} focusGuard={focusGuard} /></div>;
    }
    let elsewhere: HTMLButtonElement;
    beforeEach(() => {
      elsewhere = document.body.appendChild(document.createElement("button"));
    });
    afterEach(() => elsewhere.remove());
    const owner = (generation: number, request: number) => <Owner {...panel(counter(), "/repo", generation).props} request={request} />;

    it("takes the keyboard when focus stayed where it was asked from", async () => {
      mocks.list.mockResolvedValue(null);
      render(owner(9, 1));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(1);
    });
    it("is dropped when focus moved while the terminal list was loading (window 1)", async () => {
      const listed = Promise.withResolvers<null>();
      mocks.list.mockReturnValueOnce(listed.promise);
      const view = render(owner(10, 1));
      await act(async () => undefined);
      act(() => elsewhere.focus());
      await act(async () => listed.resolve(null));
      expect(terminals[0].focused).toBe(0);
      expect(document.activeElement).toBe(elsewhere);
      view.rerender(owner(10, 2));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(1);
    });
    it("is dropped when focus moves after the list arrived but before the view takes the keyboard (window 2)", async () => {
      mocks.list.mockResolvedValue(null);
      opened.hook = () => elsewhere.focus();
      const view = render(owner(11, 1));
      await act(async () => undefined);
      expect(terminals).toHaveLength(1);
      expect(terminals[0].focused).toBe(0);
      expect(document.activeElement).toBe(elsewhere);
      // The panel opened again: a new request takes the keyboard.
      view.rerender(owner(11, 2));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(1);
    });
    it("is dropped after a press outside the panel, even with focus left where it was", async () => {
      mocks.list.mockResolvedValue(null);
      opened.hook = () => fireEvent.pointerDown(elsewhere);
      const view = render(owner(12, 1));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(0);
      view.rerender(owner(12, 2));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(1);
    });
    it("never holds back what the person does inside the panel: a new tab and a chosen tab take the keyboard", async () => {
      mocks.list.mockResolvedValue(null);
      opened.hook = () => fireEvent.pointerDown(elsewhere);
      render(owner(13, 1));
      await act(async () => undefined);
      expect(terminals[0].focused).toBe(0);
      opened.hook = undefined;
      fireEvent.pointerDown(addButton());
      await add();
      expect(terminals[1].focused).toBe(1);
      fireEvent.pointerDown(tabs()[0]);
      await act(async () => tabs()[0].click());
      expect(terminals[0].focused).toBe(1);
    });
  });
  it("adds terminals in the IDE's checkout as tabs, and the new one takes the keyboard", async () => {
    const start = counter();
    render(panel(start));
    await act(async () => undefined);
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1)]);
    expect(tabs()[0]).toHaveAttribute("aria-selected", "true");

    await add(2);
    expect(start).toHaveBeenCalledTimes(3);
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1), tabName(2), tabName(3)]);
    expect(tabs().map((tab) => tab.getAttribute("aria-selected"))).toEqual(["false", "false", "true"]);
    expect(terminals[2].focused).toBe(1);

    terminals[1].type("ls");
    expect(mocks.terminalWrite).toHaveBeenLastCalledWith("term-2", "ls");
  });

  it("switching tabs keeps every other shell mounted, focuses the one shown and refits only it", async () => {
    render(panel(counter()));
    await act(async () => undefined);
    await add(2);
    mocks.terminalResize.mockClear();
    size.cols = 120;

    await act(async () => tabs()[0].click());
    expect(terminals.map((terminal) => terminal.disposed)).toEqual([false, false, false]);
    expect(hosts()).toHaveLength(3);
    expect(terminals.map((terminal) => Boolean(terminal.host) && !terminal.host!.closest("[hidden]"))).toEqual([true, false, false]);
    expect(terminals[0].focused).toBe(1);
    expect(mocks.terminalResize.mock.calls).toEqual([["term-1", 120, 24]]);

    // Arrow keys move along the tabs, as in any tab list: the keyboard stays in the list to go on.
    const focusedBefore = terminals[1].focused;
    await act(async () => fireEvent.keyDown(tabs()[0], { key: "ArrowRight" }));
    expect(tabs()[1].getAttribute("aria-selected")).toBe("true");
    expect(tabs()[1]).toHaveFocus();
    expect(terminals[1].focused).toBe(focusedBefore);
    expect(terminals[1].host!.closest("[hidden]")).toBeNull();
  });

  it("allows eight terminals: the add button is then disabled and says why", async () => {
    const start = counter();
    render(panel(start));
    await act(async () => undefined);
    await add(7);

    expect(start).toHaveBeenCalledTimes(8);
    expect(tabs()).toHaveLength(8);
    expect(addButton()).toBeDisabled();
    expect(addButton()).toHaveAccessibleName(fill(labels.terminalAddLimit, { max: 8 }));
    await act(async () => fireEvent.click(addButton()));
    expect(start).toHaveBeenCalledTimes(8);
  });

  it("shows Core refusing another shell as that tab's error, leaving the others running", async () => {
    const start = vi.fn().mockResolvedValueOnce("term-1").mockRejectedValueOnce(new Error("too many terminals"));
    render(panel(start));
    await act(async () => undefined);
    await add();

    expect(screen.getByText(`${labels.terminalFailed}: too many terminals`)).toBeVisible();
    await act(async () => tabs()[0].click());
    expect(screen.queryByText(`${labels.terminalFailed}: too many terminals`)).not.toBeVisible();
    terminals[0].type("pwd");
    expect(mocks.terminalWrite).toHaveBeenLastCalledWith("term-1", "pwd");
  });

  it("closing a tab ends its shell and hands the keyboard to its neighbour", async () => {
    render(panel(counter()));
    await act(async () => undefined);
    await add(2);
    await act(async () => tabs()[1].click());
    const focused = terminals[2].focused;

    await act(async () => screen.getByRole("button", { name: fill(labels.terminalTabClose, { name: tabName(2) }) }).click());
    expect(mocks.terminalClose.mock.calls).toEqual([["term-2"]]);
    expect(terminals[1].disposed).toBe(true);
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1), tabName(3)]);
    expect(tabs()[1].getAttribute("aria-selected")).toBe("true");
    expect(terminals[2].focused).toBe(focused + 1);

    // The remaining tab stays visible and the next one added takes the free number.
    await act(async () => screen.getByRole("button", { name: fill(labels.terminalTabClose, { name: tabName(3) }) }).click());
    expect(mocks.terminalClose).toHaveBeenLastCalledWith("term-3");
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1)]);
    expect(terminals[0].focused).toBe(1);
    await add();
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1), tabName(2)]);
  });

  it("gives keyboard users a route from xterm to the tab and from the last closed tab back to Add", async () => {
    const start = counter();
    render(panel(start));
    await act(async () => undefined);
    fireEvent.keyDown(hosts()[0], { key: "F10", altKey: true });
    expect(tabs()[0]).toHaveFocus();
    fireEvent.keyDown(tabs()[0], { key: "Delete" });
    expect(mocks.terminalClose).toHaveBeenCalledExactlyOnceWith("term-1");
    expect(addButton()).toHaveFocus();
    expect(screen.getByRole("status")).toHaveTextContent("No open terminals");
    expect(screen.queryByRole("button", { name: "Terminal actions" })).toBeNull();
    expect(start).toHaveBeenCalledTimes(1);
    await add();
    expect(start).toHaveBeenCalledTimes(2);
    expect(tabs()[0]).toHaveTextContent(tabName(1));
    expect(terminals[1].focused).toBe(1);
  });

  it.each([true, false])("targets just the active display without writing or replacing shells (managed: %s)", async (managed) => {
    mocks.list.mockResolvedValue(managed ? [] : undefined);
    const start = counter();
    render(<TerminalDock {...panel(start, "/repo", 10).props} />);
    await act(async () => undefined);
    await add();
    fireEvent.click(screen.getByRole("button", { name: "Scroll to top" }));
    fireEvent.click(screen.getByRole("button", { name: "Scroll to bottom" }));
    fireEvent.click(screen.getByRole("button", { name: "Switch terminal" }));
    expect(screen.getByRole("menuitemradio", { checked: true })).toHaveTextContent(tabName(2));
    fireEvent.click(screen.getByRole("menuitemradio", { checked: false }));
    expect(tabs()[0]).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("button", { name: "Clear terminal scrollback" }));
    fireEvent.click(screen.getByRole("button", { name: "Terminal actions" }));
    if (managed) expect(screen.queryByRole("menuitem", { name: /^Restart terminal/ })).toBeNull();
    fireEvent.click(screen.getByRole("menuitem", { name: "Select all terminal output" }));
    expect(commands.mock.calls).toEqual([
      [terminals[1], "top"], [terminals[1], "bottom"], [terminals[0], "clear"], [terminals[0], "select"],
    ]);
    expect(start).toHaveBeenCalledTimes(2);
    expect(mocks.terminalClose).not.toHaveBeenCalled();
    expect(mocks.terminalWrite).not.toHaveBeenCalled();
  });

  it("does not take the keyboard from a composer when a managed close completes late", async () => {
    const closing = Promise.withResolvers<void>();
    mocks.list.mockResolvedValue([{ id: "managed-slow", cwdKind: "workspace" }]);
    mocks.terminalClose.mockReturnValueOnce(closing.promise);
    render(<><textarea aria-label="Draft" /><TerminalDock {...panel(counter(), "/repo", 3).props} /></>);
    await act(async () => undefined);
    tabs()[0].focus();
    fireEvent.keyDown(tabs()[0], { key: "Delete" });
    const draft = screen.getByRole("textbox", { name: "Draft" });
    draft.focus();
    await act(async () => closing.resolve());
    expect(screen.getByRole("status")).toHaveTextContent("No open terminals");
    expect(draft).toHaveFocus();
  });

  it("keeps the tab and shows the refusal when its managed shell cannot be closed", async () => {
    mocks.list.mockResolvedValue([{ id: "managed-busy", cwdKind: "workspace" }]);
    mocks.terminalClose.mockRejectedValueOnce(new Error("Could not stop shell"));
    render(<TerminalDock {...panel(counter(), "/repo", 3).props} />);
    await act(async () => undefined);
    await act(async () => fireEvent.keyDown(tabs()[0], { key: "Delete" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Could not stop shell");
    expect(terminals[0].disposed).toBe(false);
    expect(tabs()[0]).toHaveAttribute("aria-selected", "true");
    expect(mocks.terminalClose).toHaveBeenCalledExactlyOnceWith("managed-busy");
  });
  it("a shell that exits marks only its own tab", async () => {
    render(panel(counter()));
    await act(async () => undefined);
    await add();

    await act(async () => mocks.exit.forEach((listener) => listener({ id: "term-1", code: 3 })));
    expect(tabs()[0]).toHaveTextContent(labels.terminalTabExited);
    expect(tabs()[1]).not.toHaveTextContent(labels.terminalTabExited);
    expect(screen.getByText(fill(labels.terminalExited, { code: 3 }))).not.toBeVisible();

    terminals[0].type("x");
    terminals[1].type("y");
    expect(mocks.terminalWrite.mock.calls).toEqual([["term-2", "y"]]);
    await act(async () => tabs()[0].click());
    expect(screen.getByText(fill(labels.terminalExited, { code: 3 }))).toBeVisible();
  });

  it("another workspace drops every shell of the old one, and closes one that started too late", async () => {
    const late = Promise.withResolvers<string>();
    let next = 0;
    const start = vi.fn((): Promise<string> => {
      next += 1;
      if (next === 3) return late.promise;
      return Promise.resolve(`term-${next}`);
    });
    const view = render(panel(start));
    await act(async () => undefined);
    await add(2);
    expect(start).toHaveBeenCalledTimes(3);

    view.rerender(panel(start, "/other"));
    await act(async () => undefined);
    expect(terminals.slice(0, 3).map((terminal) => terminal.disposed)).toEqual([true, true, true]);
    expect(start).toHaveBeenCalledTimes(4);
    expect(tabs().map((tab) => tab.textContent)).toEqual([tabName(1)]);
    expect(hosts()).toHaveLength(1);

    mocks.terminalClose.mockClear();
    mocks.terminalWrite.mockClear();
    mocks.terminalResize.mockClear();
    await act(async () => late.resolve("term-late"));
    expect(mocks.terminalClose.mock.calls).toEqual([["term-late"]]);
    terminals[3].type("echo");
    expect(mocks.terminalWrite.mock.calls).toEqual([["term-4", "echo"]]);
    expect(mocks.terminalResize).not.toHaveBeenCalled();
  });

  // Reopening the same path installs a new Host generation, whose switch has closed the old shells.
  it("a new workspace generation of the same path drops the old shells too, and closes a late one", async () => {
    const late = Promise.withResolvers<string>();
    let next = 0;
    const start = vi.fn((): Promise<string> => {
      next += 1;
      if (next === 2) return late.promise;
      return Promise.resolve(`term-${next}`);
    });
    const view = render(panel(start, "/repo", 1));
    await act(async () => undefined);
    await add();
    terminals[0].type("old");
    mocks.terminalWrite.mockClear();

    view.rerender(panel(start, "/repo", 2));
    await act(async () => undefined);
    expect(terminals.slice(0, 2).map((terminal) => terminal.disposed)).toEqual([true, true]);
    expect(start).toHaveBeenCalledTimes(3);
    expect(hosts()).toHaveLength(1);

    mocks.terminalClose.mockClear();
    mocks.terminalResize.mockClear();
    await act(async () => late.resolve("term-late"));
    expect(mocks.terminalClose.mock.calls).toEqual([["term-late"]]);
    terminals[2].type("new");
    expect(mocks.terminalWrite.mock.calls).toEqual([["term-3", "new"]]);
    expect(mocks.terminalResize).not.toHaveBeenCalled();

    // The same generation again is no switch: the shell lives on.
    view.rerender(panel(start, "/repo", 2));
    await act(async () => undefined);
    expect(start).toHaveBeenCalledTimes(3);
    expect(terminals[2].disposed).toBe(false);
  });
});
