import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TabStrip, type TabStripLabels, type TabView } from "./TabStrip";

const labels: TabStripLabels = {
  tabs: "Tabs",
  close: "Close tab",
  closeOthers: "Close other tabs",
  closeToRight: "Close tabs to the right",
  closeAll: "Close all tabs",
  pin: "Pin tab",
  unpin: "Unpin tab",
  pinned: "Pinned",
  reopenClosed: "Reopen closed tab",
  allTabs: "All tabs",
};

const tabs: TabView[] = [
  { id: "t1", title: "New thread", icon: "newThread", pinned: false, closable: false },
  { id: "t2", title: "Fix parser", icon: "discussion", pinned: false, closable: true, status: "Completed" },
  { id: "t3", title: "Source Control", icon: "worktree", pinned: true, closable: true },
  { id: "t4", title: "Migration notes", icon: "discussion", pinned: false, closable: true, running: true, runningMark: <span data-testid="mark" />, attention: "warning", status: "Waiting" },
];

function renderStrip(overrides: Partial<Parameters<typeof TabStrip>[0]> = {}) {
  const callbacks = {
    onActivate: vi.fn(),
    onClose: vi.fn(),
    onCloseOthers: vi.fn(),
    onCloseToRight: vi.fn(),
    onCloseAll: vi.fn(),
    onPin: vi.fn(),
    onUnpin: vi.fn(),
    onReopen: vi.fn(),
  };
  render(
    <TabStrip
      tabs={tabs}
      activeId="t2"
      panelId="workbench-panel"
      canReopen
      labels={labels}
      {...callbacks}
      {...overrides}
    />,
  );
  return callbacks;
}

const tab = (title: string) => screen.getByRole("tab", { name: new RegExp(`^${title}`) });

function middleClick(element: HTMLElement) {
  fireEvent(element, new MouseEvent("auxclick", { bubbles: true, cancelable: true, button: 1 }));
}

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, "scrollWidth");
  Reflect.deleteProperty(HTMLElement.prototype, "clientWidth");
});

describe("TabStrip roles and names", () => {
  it("renders a tablist with roving tab stops and aria-selected", () => {
    renderStrip();
    expect(screen.getByRole("tablist", { name: "Tabs" })).toHaveAttribute("aria-orientation", "horizontal");
    const active = tab("Fix parser");
    expect(active).toHaveAttribute("aria-selected", "true");
    expect(active).toHaveAttribute("tabindex", "0");
    expect(active).toHaveAttribute("aria-controls", "workbench-panel");
    expect(tab("New thread")).toHaveAttribute("tabindex", "-1");
    expect(tab("New thread")).toHaveAttribute("aria-selected", "false");
  });

  it("includes the status and the pinned state in the accessible name, after the title", () => {
    renderStrip();
    expect(tab("Fix parser")).toHaveAccessibleName("Fix parser, Completed");
    expect(tab("Source Control")).toHaveAccessibleName("Source Control, Pinned");
    expect(tab("Migration notes")).toHaveAccessibleName("Migration notes, Waiting");
  });

  it("shows the running mark, the attention dot and the pin glyph", () => {
    const { container } = render(<TabStrip tabs={tabs} activeId="t2" panelId="p" canReopen={false} labels={labels} onActivate={vi.fn()} onClose={vi.fn()} onCloseOthers={vi.fn()} onCloseToRight={vi.fn()} onCloseAll={vi.fn()} onPin={vi.fn()} onUnpin={vi.fn()} onReopen={vi.fn()} />);
    expect(screen.getByTestId("mark")).toBeInTheDocument();
    expect(container.querySelector(".tab-dot.is-warning")).not.toBeNull();
    expect(tab("Source Control").querySelector(".tab-pin")).not.toBeNull();
    expect(tab("Source Control").querySelector(".tab-close")).toBeNull();
  });

  it("shortens a pinned title but keeps the full one in the accessible name", () => {
    renderStrip({ tabs: [{ id: "t1", title: "New thread", icon: "newThread", pinned: false, closable: false }, { id: "t5", title: "Very long pinned thread", icon: "discussion", pinned: true, closable: true }] });
    expect(tab("Very long pinned thread").querySelector(".tab-title")).toHaveTextContent("Very lon…");
    expect(tab("Very long pinned thread")).toHaveAccessibleName("Very long pinned thread, Pinned");
  });
});

describe("TabStrip pointer", () => {
  it("activates on click", async () => {
    const { onActivate } = renderStrip();
    await userEvent.click(tab("New thread"));
    expect(onActivate).toHaveBeenCalledWith("t1");
  });

  it("closes a closable tab on middle click, but not the permanent tab", () => {
    const { onClose } = renderStrip();
    middleClick(tab("Fix parser"));
    expect(onClose).toHaveBeenCalledWith("t2");
    middleClick(tab("New thread"));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes from the close glyph without activating the tab", async () => {
    const { onClose, onActivate } = renderStrip();
    const glyph = tab("Migration notes").querySelector<HTMLElement>(".tab-close")!;
    await userEvent.click(glyph);
    expect(onClose).toHaveBeenCalledWith("t4");
    expect(onActivate).not.toHaveBeenCalled();
  });

  it("opens the tab context menu on right click at the pointer", async () => {
    renderStrip();
    fireEvent.contextMenu(tab("Fix parser"), { clientX: 40, clientY: 50 });
    const menu = screen.getByRole("menu", { name: "Tabs" });
    expect(menu).toBeInTheDocument();
    expect(menu.style.left).toBe("40px");
    expect(menu.style.top).toBe("50px");
  });
});

describe("TabStrip keyboard", () => {
  it("moves focus to the neighbour and activates it with the arrows, without wrapping", async () => {
    const { onActivate } = renderStrip();
    tab("Fix parser").focus();
    const user = userEvent.setup();
    await user.keyboard("{ArrowRight}");
    expect(onActivate).toHaveBeenLastCalledWith("t3");
    expect(tab("Source Control")).toHaveFocus();

    tab("Migration notes").focus();
    await user.keyboard("{ArrowRight}");
    expect(onActivate).toHaveBeenCalledTimes(1);
  });

  it("goes to the first and last tab with Home and End", async () => {
    const { onActivate } = renderStrip();
    tab("Fix parser").focus();
    const user = userEvent.setup();
    await user.keyboard("{Home}");
    expect(onActivate).toHaveBeenLastCalledWith("t1");
    await user.keyboard("{End}");
    expect(onActivate).toHaveBeenLastCalledWith("t4");
  });

  it("closes only closable tabs with Delete", async () => {
    const { onClose } = renderStrip();
    tab("New thread").focus();
    const user = userEvent.setup();
    await user.keyboard("{Delete}");
    expect(onClose).not.toHaveBeenCalled();
    tab("Fix parser").focus();
    await user.keyboard("{Delete}");
    expect(onClose).toHaveBeenCalledWith("t2");
  });

  it("opens the context menu with Shift+F10 under the tab", async () => {
    renderStrip();
    tab("Fix parser").focus();
    const user = userEvent.setup();
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(screen.getByRole("menu", { name: "Tabs" })).toBeInTheDocument();
  });
});

describe("TabStrip context menu", () => {
  it("lists the actions that apply to a closable thread tab, in order", async () => {
    renderStrip();
    fireEvent.contextMenu(tab("Fix parser"), { clientX: 0, clientY: 0 });
    const menu = screen.getByRole("menu", { name: "Tabs" });
    const names = within(menu).getAllByRole("menuitem").map((item) => item.textContent);
    expect(names).toEqual(["Close tab", "Close other tabs", "Close tabs to the right", "Close all tabs", "Pin tab", "Reopen closed tab"]);
    expect(within(menu).getAllByRole("separator")).toHaveLength(2);
  });

  it("omits Close and Pin for the permanent tab and Reopen when there is nothing to reopen", () => {
    renderStrip({ canReopen: false });
    fireEvent.contextMenu(tab("New thread"), { clientX: 0, clientY: 0 });
    const menu = screen.getByRole("menu", { name: "Tabs" });
    const names = within(menu).getAllByRole("menuitem").map((item) => item.textContent);
    expect(names).toEqual(["Close other tabs", "Close tabs to the right", "Close all tabs"]);
    expect(within(menu).queryByRole("menuitem", { name: "Reopen closed tab" })).toBeNull();
  });

  it("offers Unpin for a pinned tab and passes the tab id to the callback", async () => {
    const { onUnpin } = renderStrip();
    fireEvent.contextMenu(tab("Source Control"), { clientX: 0, clientY: 0 });
    await userEvent.click(screen.getByRole("menuitem", { name: "Unpin tab" }));
    expect(onUnpin).toHaveBeenCalledWith("t3");
  });

  it("passes the right id to Close others and Close to the right", async () => {
    const { onCloseOthers, onCloseToRight } = renderStrip();
    fireEvent.contextMenu(tab("Source Control"), { clientX: 0, clientY: 0 });
    await userEvent.click(screen.getByRole("menuitem", { name: "Close tabs to the right" }));
    expect(onCloseToRight).toHaveBeenCalledWith("t3");
    fireEvent.contextMenu(tab("Source Control"), { clientX: 0, clientY: 0 });
    await userEvent.click(screen.getByRole("menuitem", { name: "Close other tabs" }));
    expect(onCloseOthers).toHaveBeenCalledWith("t3");
  });
});

describe("TabStrip overflow", () => {
  function overflow() {
    Object.defineProperty(HTMLElement.prototype, "scrollWidth", { configurable: true, get: () => 900 });
    Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get: () => 300 });
  }

  it("shows the all-tabs button only while the list overflows", () => {
    renderStrip();
    expect(screen.queryByRole("button", { name: "All tabs" })).toBeNull();
  });

  it("lists every tab in the all-tabs menu and activates the chosen one", async () => {
    overflow();
    const { onActivate } = renderStrip();
    await userEvent.click(screen.getByRole("button", { name: "All tabs" }));
    const menu = screen.getByRole("menu", { name: "All tabs" });
    expect(within(menu).getAllByRole("menuitemradio").map((item) => item.textContent)).toEqual([
      "New thread", "Fix parser", "Source Control", "Migration notes",
    ]);
    expect(within(menu).getByRole("menuitemradio", { name: "Fix parser" })).toHaveAttribute("aria-checked", "true");
    await userEvent.click(within(menu).getByRole("menuitemradio", { name: "Migration notes" }));
    expect(onActivate).toHaveBeenCalledWith("t4");
  });
});
