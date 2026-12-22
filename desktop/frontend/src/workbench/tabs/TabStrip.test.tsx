import { useState } from "react";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AllTabsPopover } from "./AllTabsPopover";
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
  allTabsFilter: "Filter tabs",
  allTabsEmpty: "No matching tabs.",
  moveLeft: "Move left",
  moveRight: "Move right",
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

  it("puts the unsaved dot in the close slot (or the pin's place) and names it in the name and tooltip", async () => {
    const settings = { id: "t6", title: "Settings", icon: "settings" as const, closable: true, unsaved: true, status: "Unsaved changes" };
    const { onClose } = renderStrip({ tabs: [tabs[0], { ...settings, pinned: false }, { ...settings, id: "t7", title: "Pinned settings", pinned: true }] });
    const open = tab("Settings");
    expect(open).toHaveAccessibleName("Settings, Unsaved changes");
    expect(open).toHaveAttribute("title", "Settings · Unsaved changes");
    // The dot and the glyph share the slot: CSS shows the glyph on hover or keyboard focus, and the
    // slot still closes the tab.
    const slot = open.querySelector(".tab-close.is-unsaved")!;
    expect(slot.querySelector(".draft-mark")).not.toBeNull();
    await userEvent.click(slot);
    expect(onClose).toHaveBeenCalledWith("t6");
    const pinned = tab("Pinned settings");
    expect(pinned).toHaveAccessibleName("Pinned settings, Unsaved changes, Pinned");
    expect(pinned.querySelector(".tab-pin")).toBeNull();
    expect(pinned.querySelector(".draft-mark")).not.toBeNull();
  });
});

describe("TabStrip pointer", () => {
  it("activates on click", async () => {
    const { onActivate } = renderStrip();
    await userEvent.click(tab("New thread"));
    expect(onActivate).toHaveBeenCalledWith("t1");
  });

  it("activates on the press, before the button comes up, and not on a secondary or ⌃ press", () => {
    const { onActivate } = renderStrip();
    pointer(tab("Source Control"), "pointerdown", 10);
    expect(onActivate).toHaveBeenCalledWith("t3");
    pointer(tab("Migration notes"), "pointerdown", 10, 20, { button: 2 });
    pointer(tab("Migration notes"), "pointerdown", 10, 20, { ctrlKey: true });
    expect(onActivate).toHaveBeenCalledTimes(1);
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

  it("lists every tab in the all-tabs list, filters it by title and activates the chosen one", async () => {
    overflow();
    const { onActivate } = renderStrip();
    await userEvent.click(screen.getByRole("button", { name: "All tabs" }));
    const popover = screen.getByRole("dialog", { name: "All tabs" });
    const field = within(popover).getByRole("combobox", { name: "Filter tabs" });
    expect(field).toHaveFocus();
    expect(within(popover).getAllByRole("option").map((item) => item.textContent)).toEqual([
      "New thread", "Fix parser", "Source ControlPinned", "Migration notes",
    ]);
    expect(within(popover).getByRole("option", { name: "Fix parser" })).toHaveAttribute("aria-current", "page");
    await userEvent.type(field, "MIG");
    expect(within(popover).getAllByRole("option").map((item) => item.textContent)).toEqual(["Migration notes"]);
    await userEvent.keyboard("{Enter}");
    expect(onActivate).toHaveBeenCalledWith("t4");
    expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull();
  });

  it("says when no tab matches, and Escape closes the list and gives the focus back to the button", async () => {
    overflow();
    const { onActivate } = renderStrip();
    const button = screen.getByRole("button", { name: "All tabs" });
    await userEvent.click(button);
    await userEvent.type(screen.getByRole("combobox", { name: "Filter tabs" }), "zzz");
    expect(screen.getByText("No matching tabs.")).toBeInTheDocument();
    await userEvent.keyboard("{Enter}");
    expect(onActivate).not.toHaveBeenCalled();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull();
    // The focus comes back after the list has closed and its light dismiss is gone (S4V-F02).
    await waitFor(() => expect(button).toHaveFocus());
  });

  it("gives the focus back to the button even when the click did not focus it, as in WebKit on macOS", async () => {
    overflow();
    renderStrip();
    const button = screen.getByRole("button", { name: "All tabs" });
    // WebKit does not focus a button on a mouse click: the press reaches it, the focus stays put.
    fireEvent.click(button);
    expect(button).not.toHaveFocus();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull();
    await waitFor(() => expect(button).toHaveFocus());
  });

  // The strip's owner builds a new tab list on every render (WorkspaceTabs maps tabViews each time), and it
  // renders whenever Core reports progress on a run. That must not move the keyboard's row (S4-IR-F01).
  it("keeps the arrowed-to row when the owner re-renders with the same tabs, so Enter opens that tab", async () => {
    overflow();
    const onActivate = vi.fn();
    const props = {
      activeId: "t2", panelId: "workbench-panel", canReopen: true, labels, onActivate, onClose: vi.fn(), onCloseOthers: vi.fn(),
      onCloseToRight: vi.fn(), onCloseAll: vi.fn(), onPin: vi.fn(), onUnpin: vi.fn(), onReopen: vi.fn(),
    };
    const { rerender } = render(<TabStrip tabs={tabs.map((each) => ({ ...each }))} {...props} />);
    await userEvent.click(screen.getByRole("button", { name: "All tabs" }));
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    const popover = screen.getByRole("dialog", { name: "All tabs" });
    expect(within(popover).getByRole("option", { selected: true })).toHaveTextContent("Source Control");
    rerender(<TabStrip tabs={tabs.map((each) => ({ ...each }))} {...props} />);
    expect(within(popover).getByRole("option", { selected: true })).toHaveTextContent("Source Control");
    await userEvent.keyboard("{Enter}");
    expect(onActivate).toHaveBeenCalledWith("t3");
  });

  // F6, or a shortcut that focuses another area, takes the focus out of the list: the list goes with it
  // and the focus stays where it was sent (DESIGN §8.3, S4-IR-O03).
  it("closes when the keyboard focus moves out of it, and leaves the focus where it went", async () => {
    overflow();
    renderStrip();
    const elsewhere = document.body.appendChild(document.createElement("button"));
    await userEvent.click(screen.getByRole("button", { name: "All tabs" }));
    expect(screen.getByRole("combobox", { name: "Filter tabs" })).toHaveFocus();
    act(() => elsewhere.focus());
    expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull();
    expect(elsewhere).toHaveFocus();
    elsewhere.remove();
  });

  // Escape hands the focus back to the button that opened the list, which is outside the list. The light
  // dismiss must be gone by then, or the focus move reads as a second dismissal (S4V-F02).
  it("Escape closes the list once and gives the focus back to the button", async () => {
    const opener = document.body.appendChild(document.createElement("button"));
    opener.textContent = "opener";
    const onClose = vi.fn();
    function Harness() {
      const [open, setOpen] = useState(true);
      return open ? (
        <AllTabsPopover
          at={{ x: 10, y: 10 }}
          tabs={tabs}
          activeId="t2"
          labels={labels}
          onPick={vi.fn()}
          onClose={() => { onClose(); setOpen(false); }}
          returnFocus={() => opener.focus()}
        />
      ) : null;
    }
    render(<Harness />);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "All tabs" })).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(opener).toHaveFocus());
    opener.remove();
  });
});

describe("TabStrip close width lock", () => {
  // Tabs size to their titles: the closed tab is wider than the one after it.
  const four: TabView[] = [
    { id: "home", title: "New thread", icon: "newThread", pinned: false, closable: false },
    { id: "a", title: "Alpha", icon: "discussion", pinned: false, closable: true },
    { id: "b", title: "Bravo", icon: "discussion", pinned: false, closable: true },
    { id: "c", title: "Charlie", icon: "discussion", pinned: false, closable: true },
  ];
  const widths: Record<string, number> = { "New thread": 120, Alpha: 140, Bravo: 90, Charlie: 200 };
  const rect = (width: number) => ({ left: 0, top: 0, width, height: 28, right: width, bottom: 28, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;

  function setup() {
    const onClose = vi.fn();
    const props = { activeId: "a", panelId: "workbench-panel", canReopen: false, labels, onActivate: vi.fn(), onClose, onCloseOthers: vi.fn(), onCloseToRight: vi.fn(), onCloseAll: vi.fn(), onReopen: vi.fn() };
    const view = render(<TabStrip tabs={four} {...props} />);
    // A rendered width is the inline one while a lock holds it, else the tab's title width.
    const sized = (element: HTMLElement, natural: number) => () => rect(element.style.width ? Number.parseFloat(element.style.width) : natural);
    const measure = () => {
      const list = screen.getByRole("tablist");
      list.getBoundingClientRect = sized(list, 600);
      for (const title of Object.keys(widths)) {
        const element = screen.queryByRole("tab", { name: new RegExp(`^${title}`) });
        if (element) element.getBoundingClientRect = sized(element, widths[title]);
      }
    };
    measure();
    const show = (tabs: TabView[]) => {
      view.rerender(<TabStrip tabs={tabs} {...props} />);
      measure();
    };
    return { onClose, show, strip: view.container.querySelector(".tabstrip")! };
  }

  const closeGlyph = (title: string) => tab(title).querySelector<HTMLElement>(".tab-close")!;

  it("a tab closed with the pointer leaves the next one's × under it; leaving the strip lets go", async () => {
    const { onClose, show, strip } = setup();
    fireEvent.click(closeGlyph("Alpha"));
    expect(onClose).toHaveBeenCalledWith("a");
    show(four.filter((view) => view.id !== "a"));
    // The tabs after the closed one take its width; the one before it and the list keep theirs, held
    // inline: in a strip narrower than its titles the freed space would otherwise widen them.
    expect(tab("Bravo").style.width).toBe("140px");
    expect(tab("Charlie").style.width).toBe("140px");
    expect(tab("New thread").style.width).toBe("120px");
    expect(screen.getByRole("tablist").style.width).toBe("600px");

    // A second close in a row: still the same width under the pointer.
    fireEvent.click(closeGlyph("Bravo"));
    show(four.filter((view) => view.id === "home" || view.id === "c"));
    expect(tab("Charlie").style.width).toBe("140px");

    // Leaving the strip eases Charlie back to its title width, then drops the inline width.
    pointer(strip, "pointerout", 900, 200, { relatedTarget: document.body });
    expect(screen.getByRole("tablist")).toHaveClass("is-unlocking");
    expect(tab("Charlie").style.width).toBe("200px");
    await waitFor(() => expect(tab("Charlie").style.width).toBe(""));
    expect(screen.getByRole("tablist").style.width).toBe("");
    expect(screen.getByRole("tablist")).not.toHaveClass("is-unlocking");
  });

  it("a close from the keyboard, or a new tab, does not leave widths locked", async () => {
    const { show } = setup();
    fireEvent.click(closeGlyph("Alpha"));
    show(four.filter((view) => view.id !== "a"));
    expect(tab("Bravo").style.width).toBe("140px");
    show([...four.filter((view) => view.id !== "a"), { id: "d", title: "Delta", icon: "discussion", pinned: false, closable: true }]);
    expect(tab("Bravo").style.width).toBe("");

    tab("Bravo").focus();
    await userEvent.keyboard("{Delete}");
    show(four.filter((view) => view.id === "home" || view.id === "c"));
    expect(tab("Charlie").style.width).toBe("");
  });
});

// A pointer event as WKWebView sends it; jsdom has no PointerEvent, and React reads pointerId and
// isPrimary off the event.
function pointer(target: Element, type: string, x: number, y = 20, init: MouseEventInit = {}) {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0, ...init });
  Object.defineProperty(event, "pointerId", { value: 1 });
  Object.defineProperty(event, "isPrimary", { value: true });
  fireEvent(target, event);
}

describe("TabStrip reordering", () => {
  // The store's order: the permanent tab, the pinned tabs, the rest. Each tab is 100 wide with a 4px gap.
  const ordered: TabView[] = [
    { id: "home", title: "New thread", icon: "newThread", pinned: false, closable: false },
    { id: "p", title: "Pinned notes", icon: "discussion", pinned: true, closable: true },
    { id: "a", title: "Alpha", icon: "discussion", pinned: false, closable: true },
    { id: "b", title: "Bravo", icon: "discussion", pinned: false, closable: true },
    { id: "c", title: "Charlie", icon: "discussion", pinned: false, closable: true },
  ];
  let captured: Element | null = null;

  function setup(overrides: Partial<Parameters<typeof TabStrip>[0]> = {}) {
    const onMove = vi.fn();
    const callbacks = renderStrip({ tabs: ordered, activeId: "a", onMove, ...overrides });
    const rect = (left: number, top: number, width: number, height: number) =>
      ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;
    screen.getByRole("tablist").getBoundingClientRect = () => rect(0, 0, 600, 40);
    ordered.forEach((view, i) => {
      tab(view.title).getBoundingClientRect = () => rect(i * 104, 6, 100, 28);
    });
    return { ...callbacks, onMove };
  }

  beforeEach(() => {
    Element.prototype.setPointerCapture = function setPointerCapture(this: Element) { captured = this; };
    Element.prototype.releasePointerCapture = function releasePointerCapture() { captured = null; };
    Element.prototype.hasPointerCapture = function hasPointerCapture(this: Element) { return captured === this; };
  });
  afterEach(() => {
    captured = null;
  });

  it("drags a tab past a neighbour's centre and lands it there, marking the place while it moves", () => {
    const { onMove } = setup();
    const alpha = tab("Alpha");
    pointer(alpha, "pointerdown", 258);
    expect(captured).toBe(alpha);
    pointer(alpha, "pointermove", 263);
    pointer(alpha, "pointermove", 420);
    expect(alpha).toHaveClass("is-dragging");
    expect(alpha.style.transform).toBe("translateX(162px)");
    const drop = document.querySelector<HTMLElement>(".tab-drop")!;
    expect(drop.hidden).toBe(false);
    expect(drop.style.transform).toBe("translateX(414px)");
    pointer(alpha, "pointerup", 420);
    expect(onMove).toHaveBeenCalledWith("a", 3);
    expect(alpha.style.transform).toBe("");
    expect(drop.hidden).toBe(true);
    expect(captured).toBeNull();
  });

  // In the window the list is content-sized: its right edge is the last tab's right edge (the drag
  // reserve sits to the right of the strip, not inside the list). A release after the last tab must
  // still reach the end of the strip's own order.
  it("reaches the last place when the strip is exactly as wide as its tabs", () => {
    const { onMove } = setup();
    screen.getByRole("tablist").getBoundingClientRect = () => ({
      left: 0, top: 0, width: 516, height: 40, right: 516, bottom: 40, x: 0, y: 0, toJSON: () => ({}),
    }) as DOMRect;
    const alpha = tab("Alpha");
    pointer(alpha, "pointerdown", 258);
    pointer(alpha, "pointermove", 600);
    expect(alpha.style.transform).toBe("translateX(208px)");
    expect(document.querySelector<HTMLElement>(".tab-drop")!.hidden).toBe(false);
    pointer(alpha, "pointerup", 600);
    expect(onMove).toHaveBeenCalledWith("a", 4);
  });

  it("treats a press that travels 4px or less as a click", () => {
    const { onMove, onActivate } = setup();
    pointer(tab("Charlie"), "pointerdown", 466);
    pointer(tab("Charlie"), "pointermove", 470);
    pointer(tab("Charlie"), "pointerup", 470);
    expect(onActivate).toHaveBeenCalledWith("c");
    expect(onMove).not.toHaveBeenCalled();
    expect(tab("Charlie")).not.toHaveClass("is-dragging");
  });

  it("keeps pinned tabs ahead of the rest and the permanent tab in place", () => {
    const { onMove } = setup();
    const pinned = tab("Pinned notes");
    pointer(pinned, "pointerdown", 154);
    pointer(pinned, "pointermove", 520);
    expect(document.querySelector<HTMLElement>(".tab-drop")!.hidden).toBe(true);
    pointer(pinned, "pointerup", 520);
    pointer(tab("New thread"), "pointerdown", 50);
    pointer(tab("New thread"), "pointermove", 400);
    pointer(tab("New thread"), "pointerup", 400);
    expect(onMove).not.toHaveBeenCalled();
  });

  it("puts the tab back on Escape, and on a release well below the strip", () => {
    const { onMove } = setup();
    const alpha = tab("Alpha");
    pointer(alpha, "pointerdown", 258);
    pointer(alpha, "pointermove", 420);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(alpha.style.transform).toBe("");
    expect(alpha).not.toHaveClass("is-dragging");
    pointer(alpha, "pointerup", 420);
    pointer(alpha, "pointerdown", 258);
    pointer(alpha, "pointermove", 420, 20);
    pointer(alpha, "pointermove", 420, 90);
    expect(document.querySelector<HTMLElement>(".tab-drop")!.hidden).toBe(true);
    pointer(alpha, "pointerup", 420, 90);
    expect(onMove).not.toHaveBeenCalled();
  });

  it("moves the focused tab with ⌥⇧← and ⌥⇧→ within its group, and offers the same in the menu", async () => {
    const { onMove } = setup();
    tab("Alpha").focus();
    const user = userEvent.setup();
    await user.keyboard("{Alt>}{Shift>}{ArrowLeft}{/Shift}{/Alt}");
    expect(onMove).not.toHaveBeenCalled();
    await user.keyboard("{Alt>}{Shift>}{ArrowRight}{/Shift}{/Alt}");
    expect(onMove).toHaveBeenCalledWith("a", 3);

    fireEvent.contextMenu(tab("Bravo"), { clientX: 0, clientY: 0 });
    const menu = screen.getByRole("menu", { name: "Tabs" });
    expect(within(menu).getByRole("menuitem", { name: /Move left/ })).toHaveTextContent("⌥⇧←");
    await userEvent.click(within(menu).getByRole("menuitem", { name: /Move right/ }));
    expect(onMove).toHaveBeenLastCalledWith("b", 4);
    fireEvent.contextMenu(tab("Alpha"), { clientX: 0, clientY: 0 });
    expect(screen.queryByRole("menuitem", { name: /Move left/ })).toBeNull();
  });
});
