import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { CommandPalette, type PaletteAction, type PaletteEntry } from "./CommandPalette";

const mocks = vi.hoisted(() => ({ findFiles: vi.fn() }));

const entries = () => ["Alpha", "Beta", "Gamma"].map((label) => ({ id: label.toLowerCase(), icon: null, label, run: vi.fn() }));

function palette(actions: PaletteAction[], extra: Partial<{ entry: PaletteEntry; recentFiles: string[] | null; onOpenFile: (path: string) => void; onOpenSetting: () => void }> = {}) {
  return (
    <CommandPalette
      entry={extra.entry ?? "commands"}
      labels={copy.en}
      locale="en"
      groups={[]}
      actions={actions}
      recentFiles={extra.recentFiles === undefined ? [] : extra.recentFiles}
      findFiles={mocks.findFiles}
      onOpenThread={vi.fn()}
      onOpenFile={extra.onOpenFile ?? vi.fn()}
      onOpenSetting={extra.onOpenSetting ?? vi.fn()}
      onClose={vi.fn()}
    />
  );
}

const type = (text: string) => fireEvent.change(screen.getByRole("combobox"), { target: { value: text } });
const options = () => screen.queryAllByRole("option").map((option) => option.textContent);

beforeEach(() => {
  localStorage.clear();
  mocks.findFiles.mockReset();
});
afterEach(() => vi.useRealTimers());

describe("CommandPalette", () => {
  it("Enter runs the first match when rows are laid out under a still pointer", () => {
    const actions = entries();
    render(palette(actions));
    const gamma = screen.getByRole("option", { name: "Gamma" });
    // A row that appears under a resting pointer gets an enter and, in WebKit, a move at the same spot.
    fireEvent.mouseMove(gamma, { clientX: 40, clientY: 90 });
    fireEvent.mouseEnter(gamma);
    fireEvent.mouseMove(gamma, { clientX: 40, clientY: 90 });
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    expect(actions[0].run).toHaveBeenCalledTimes(1);
    expect(actions[2].run).not.toHaveBeenCalled();
  });

  it("a pointer that moves over a row picks it", () => {
    const actions = entries();
    render(palette(actions));
    const gamma = screen.getByRole("option", { name: "Gamma" });
    fireEvent.mouseMove(gamma, { clientX: 40, clientY: 90 });
    fireEvent.mouseMove(gamma, { clientX: 44, clientY: 92 });
    expect(gamma).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    expect(actions[2].run).toHaveBeenCalledTimes(1);
  });

  it("Enter still runs a row after the list shrinks under the cursor", () => {
    const actions = entries();
    const { rerender } = render(palette(actions));
    const input = screen.getByRole("combobox");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(screen.getByRole("option", { name: "Gamma" })).toHaveAttribute("aria-selected", "true");
    // The entries are props: threads finish, tabs close, while the palette is open.
    rerender(palette([actions[0]]));
    expect(screen.getByRole("option", { name: "Alpha" })).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(actions[0].run).toHaveBeenCalledTimes(1);
  });

  it("Enter does nothing while an input method is composing", () => {
    const actions = entries();
    render(palette(actions));
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter", keyCode: 229 });
    expect(actions[0].run).not.toHaveBeenCalled();
  });

  it("finds a command by its title in the other language, and puts a title that starts with the query first", () => {
    const panel: PaletteAction = { id: "panel", icon: null, label: "Panel layout", titles: ["panel layout", "面板布局"], run: vi.fn() };
    const reset: PaletteAction = { id: "reset", icon: null, label: "Reset Layout", titles: ["reset layout", "重置布局"], run: vi.fn() };
    const grid: PaletteAction = { id: "grid", icon: null, label: "Layout grid", titles: ["layout grid", "布局网格"], run: vi.fn() };
    render(palette([panel, reset, grid]));
    // Settings answer queries too (their own test below); only the commands are compared here.
    const commands = () => within(screen.getByRole("group", { name: "Commands" })).getAllByRole("option").map((option) => option.textContent);
    type("重置");
    expect(commands()).toEqual(["Reset Layout"]);
    type("布局");
    expect(commands()).toEqual(["Layout grid", "Panel layout", "Reset Layout"]);
    type("layout");
    expect(commands()).toEqual(["Layout grid", "Panel layout", "Reset Layout"]);
  });

  it("a query finds settings by name with their pane, and opens the registry entry; `>` keeps commands only", () => {
    const onOpenSetting = vi.fn();
    render(palette(entries(), { onOpenSetting }));
    type("language");
    const settings = screen.getByRole("group", { name: "Settings" });
    const row = within(settings).getByRole("option", { name: /^Language/ });
    expect(row).toHaveTextContent("General");
    fireEvent.click(row);
    expect(onOpenSetting).toHaveBeenCalledWith(expect.objectContaining({ id: "general.language", pane: "general" }));

    type(">language");
    expect(screen.queryByRole("group", { name: "Settings" })).toBeNull();
    expect(screen.getByText("No matches.")).toBeInTheDocument();
  });

  it("the commands run from it come first, most recent first, the next time it opens", () => {
    const actions = entries();
    const first = render(palette(actions));
    fireEvent.click(screen.getByRole("option", { name: "Gamma" }));
    first.unmount();
    const second = render(palette(actions));
    fireEvent.click(screen.getByRole("option", { name: "Beta" }));
    second.unmount();
    render(palette(actions));
    const recent = screen.getByRole("group", { name: "Recently used" });
    expect(within(recent).getAllByRole("option").map((option) => option.textContent)).toEqual(["Beta", "Gamma"]);
    expect(within(screen.getByRole("group", { name: "Commands" })).getAllByRole("option").map((option) => option.textContent)).toEqual(["Alpha"]);
  });

  it("Go to File shows only the answer to the latest query, and `>` turns it into the command palette", async () => {
    vi.useFakeTimers();
    const answers: ((paths: string[]) => void)[] = [];
    mocks.findFiles.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<{ paths: string[]; truncated: boolean }>();
      answers.push((paths) => resolve({ paths, truncated: false }));
      return promise;
    });
    const onOpenFile = vi.fn();
    render(palette(entries(), { entry: "files", recentFiles: ["src/recent.ts"], onOpenFile }));
    expect(screen.getByRole("dialog", { name: "Go to File" })).toBeInTheDocument();
    expect(options()).toEqual(["recent.tssrc"]);

    type("ma");
    await act(async () => vi.advanceTimersByTime(130));
    type("main");
    await act(async () => vi.advanceTimersByTime(130));
    expect(answers).toHaveLength(2);
    // The answer to "main" arrives first; the late answer to "ma" must not replace it.
    await act(async () => answers[1](["cmd/main.go"]));
    await act(async () => answers[0](["cmd/main.go", "lib/map.go"]));
    expect(options()).toEqual(["main.gocmd"]);
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    expect(onOpenFile).toHaveBeenCalledWith("cmd/main.go");
  });

  // Enter while the answer to the query on screen is still out acts on that answer, not on the rows left
  // from the query it replaced (DESIGN §8.2, S4-IR-O01).
  it("Enter before the latest answer arrives opens that answer's first file, not a row of the old one", async () => {
    vi.useFakeTimers();
    const answers: ((paths: string[]) => void)[] = [];
    mocks.findFiles.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<{ paths: string[]; truncated: boolean }>();
      answers.push((paths) => resolve({ paths, truncated: false }));
      return promise;
    });
    const onOpenFile = vi.fn();
    render(palette(entries(), { entry: "files", recentFiles: [], onOpenFile }));
    type("foo");
    await act(async () => vi.advanceTimersByTime(130));
    await act(async () => answers[0](["src/foo.ts"]));
    expect(options()).toEqual(["foo.tssrc"]);

    type("bar");
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    expect(onOpenFile).not.toHaveBeenCalled();
    await act(async () => vi.advanceTimersByTime(130));
    await act(async () => answers[1](["lib/bar.go", "src/bar.ts"]));
    expect(onOpenFile).toHaveBeenCalledTimes(1);
    expect(onOpenFile).toHaveBeenCalledWith("lib/bar.go");
  });

  it("an Enter left waiting is dropped when the query changes again or the search fails", async () => {
    vi.useFakeTimers();
    const answers: { resolve: (paths: string[]) => void; reject: (error: Error) => void }[] = [];
    mocks.findFiles.mockImplementation(() => {
      const { promise, resolve, reject } = Promise.withResolvers<{ paths: string[]; truncated: boolean }>();
      answers.push({ resolve: (paths) => resolve({ paths, truncated: false }), reject });
      return promise;
    });
    const onOpenFile = vi.fn();
    render(palette(entries(), { entry: "files", recentFiles: [], onOpenFile }));
    type("bar");
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    type("baz");
    await act(async () => vi.advanceTimersByTime(130));
    await act(async () => answers[0].resolve(["src/baz.ts"]));
    expect(onOpenFile).not.toHaveBeenCalled();

    type("qux");
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    await act(async () => vi.advanceTimersByTime(130));
    await act(async () => answers[1].reject(new Error("index unavailable")));
    expect(onOpenFile).not.toHaveBeenCalled();
  });

  // DESIGN §8.2: a query change before the answer arrives voids the Enter. Typing a letter and deleting it
  // again is still a change; the pending Enter must not run on the answer to text it no longer stands for.
  it("an Enter left waiting is dropped when the query changes at all, even back to the same text", async () => {
    vi.useFakeTimers();
    const answers: ((paths: string[]) => void)[] = [];
    mocks.findFiles.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<{ paths: string[]; truncated: boolean }>();
      answers.push((paths) => resolve({ paths, truncated: false }));
      return promise;
    });
    const onOpenFile = vi.fn();
    render(palette(entries(), { entry: "files", recentFiles: [], onOpenFile }));
    type("foo");
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    type("bar");
    type("foo");
    await act(async () => vi.advanceTimersByTime(130));
    await act(async () => answers[0](["src/foo.ts"]));
    expect(onOpenFile).not.toHaveBeenCalled();
  });

  it("does not claim that no file matches when the file inventory is incomplete", async () => {
    mocks.findFiles.mockResolvedValue({ paths: [], truncated: true });
    render(palette([], { entry: "files" }));
    type("foo");
    expect(await screen.findByText(copy.en.ideQuickOpenTruncated)).toBeInTheDocument();
    expect(screen.queryByText(copy.en.ideQuickOpenEmpty)).not.toBeInTheDocument();
  });

  it("typing `>` in Go to File lists the commands", () => {
    render(palette(entries(), { entry: "files", recentFiles: [] }));
    type(">");
    expect(screen.getByRole("dialog", { name: "Command palette" })).toBeInTheDocument();
    expect(options()).toEqual(["Alpha", "Beta", "Gamma"]);
  });

  it("without a project `/` explains that files need one instead of searching", () => {
    render(palette(entries(), { recentFiles: null }));
    type("/main");
    expect(screen.getByText("Open a project to find files.")).toBeInTheDocument();
    expect(mocks.findFiles).not.toHaveBeenCalled();
  });

  it("Escape gives the focus back to what had it before the palette opened", () => {
    const host = (open: boolean) => <><button type="button">opener</button>{open && palette(entries())}</>;
    const { rerender } = render(host(false));
    const opener = screen.getByRole("button", { name: "opener" });
    opener.focus();
    rerender(host(true));
    expect(screen.getByRole("combobox")).toHaveFocus();
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Escape" });
    rerender(host(false));
    expect(opener).toHaveFocus();
  });

  // DESIGN §8.2: a query with no prefix lists every matching command; only threads and settings stop at 8.
  // A short query matches most commands (one letter, 14-24 of the real ones), so a cap hid the rest (S4-IR-F02).
  it("a query with no prefix lists every matching command, not the first eight", () => {
    const many: PaletteAction[] = Array.from({ length: 12 }, (_, i) => ({ id: `toggle-${i}`, icon: null, label: `Toggle part ${i + 1}`, run: vi.fn() }));
    render(palette(many));
    type("toggle");
    expect(within(screen.getByRole("group", { name: "Commands" })).getAllByRole("option")).toHaveLength(12);
  });
});
