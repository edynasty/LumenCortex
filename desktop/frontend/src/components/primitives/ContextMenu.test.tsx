import { useState } from "react";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ContextMenu, type ContextMenuItem } from "./ContextMenu";

function items(run: () => void = vi.fn()): ContextMenuItem[] {
  return [
    { id: "close", label: "Close", icon: "close", keys: "⌘W", run },
    { kind: "separator" },
    { id: "pin", label: "Pin", run, disabled: true },
    { id: "rename", label: "Rename", run },
    { id: "all", label: "All tabs", checked: true, run },
  ];
}

function Harness({ run, onClose }: { run: () => void; onClose?: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>Opener</button>
      <ContextMenu
        open={open}
        at={{ x: 10, y: 10 }}
        label="Tab menu"
        items={items(run)}
        onClose={() => {
          onClose?.();
          setOpen(false);
        }}
      />
    </>
  );
}

async function renderOpen(run: () => void = vi.fn(), onClose?: () => void) {
  render(<Harness run={run} onClose={onClose} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Opener" }));
  return user;
}

describe("ContextMenu", () => {
  it("moves focus to the first enabled item on open and back to the opener on close", async () => {
    const user = userEvent.setup();
    render(<Harness run={vi.fn()} />);
    const opener = screen.getByRole("button", { name: "Opener" });
    opener.focus();
    await user.click(opener);
    expect(screen.getByRole("menuitem", { name: /^Close/ })).toHaveFocus();

    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(opener).toHaveFocus();
  });

  it("wraps arrow navigation and skips disabled items and separators", async () => {
    const user = await renderOpen();
    const menu = screen.getByRole("menu", { name: "Tab menu" });
    expect(menu.querySelectorAll('[role="separator"]')[0]).not.toHaveAttribute("tabindex");

    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Rename" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitemradio", { name: "All tabs" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: /^Close/ })).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(screen.getByRole("menuitemradio", { name: "All tabs" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(screen.getByRole("menuitem", { name: /^Close/ })).toHaveFocus();
    await user.keyboard("{End}");
    expect(screen.getByRole("menuitemradio", { name: "All tabs" })).toHaveFocus();
  });

  it("marks a checked item with aria-checked and a check glyph, not a background alone", async () => {
    await renderOpen();
    const all = screen.getByRole("menuitemradio", { name: "All tabs" });
    expect(all).toHaveAttribute("aria-checked", "true");
    expect(all.querySelector(".menu-item-check")).not.toBeNull();
    expect(screen.getByRole("menuitem", { name: "Rename" }).querySelector(".menu-item-check")).toBeNull();
  });

  it("gives on/off items checkbox semantics, focuses them on open and moves between them with the arrows", async () => {
    render(
      <ContextMenu
        open
        at={{ x: 10, y: 10 }}
        label="More"
        items={[
          { id: "terminal", label: "Terminal", checked: true, toggle: true, run: vi.fn() },
          { id: "panel", label: "Activity panel", checked: false, toggle: true, run: vi.fn() },
        ]}
        onClose={vi.fn()}
      />,
    );
    const terminal = screen.getByRole("menuitemcheckbox", { name: "Terminal" });
    expect(terminal).toHaveAttribute("aria-checked", "true");
    expect(screen.getByRole("menuitemcheckbox", { name: "Activity panel" })).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("menuitemcheckbox", { name: "Activity panel" }).querySelector(".menu-item-check")).toBeNull();
    expect(terminal).toHaveFocus();
    await userEvent.setup().keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitemcheckbox", { name: "Activity panel" })).toHaveFocus();
  });

  it("runs the item and closes on Enter", async () => {
    const run = vi.fn();
    const onClose = vi.fn();
    const user = await renderOpen(run, onClose);
    await user.keyboard("{Enter}");
    expect(run).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("runs the item on Space", async () => {
    const run = vi.fn();
    const user = await renderOpen(run);
    await user.keyboard(" ");
    expect(run).toHaveBeenCalledTimes(1);
  });

  it("closes on Escape and on Tab", async () => {
    const user = await renderOpen();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Opener" }));
    await user.keyboard("{Tab}");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("closes on a press outside the menu but not on a press inside it", async () => {
    await renderOpen();
    fireEvent.pointerDown(screen.getByRole("menu", { name: "Tab menu" }));
    expect(screen.getByRole("menu", { name: "Tab menu" })).toBeInTheDocument();
    fireEvent.pointerDown(document.body);
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  });

  // F6 or a shortcut sends the focus elsewhere: the menu closes and does not pull it back to the opener.
  it("closes when the focus moves outside it and leaves the focus there", async () => {
    await renderOpen();
    const elsewhere = document.body.appendChild(document.createElement("button"));
    act(() => elsewhere.focus());
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(elsewhere).toHaveFocus();
    elsewhere.remove();
  });

  it("renders the shortcut hint and the danger modifier", () => {
    render(
      <ContextMenu
        open
        at={{ x: 0, y: 0 }}
        label="Tab menu"
        items={[{ id: "close", label: "Close", keys: "⌘W", danger: true, run: vi.fn() }]}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByRole("menuitem", { name: "Close ⌘W" })).toHaveClass("is-danger");
  });
  it("keeps a menu opened from a control clear of it: flipped, it ends at the control's far edges", () => {
    const size = { width: 300, height: 200 };
    const width = vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(size.width);
    const height = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(size.height);
    const viewport = { w: window.innerWidth, h: window.innerHeight };
    Object.assign(window, { innerWidth: 1000, innerHeight: 540 });
    try {
      // The control spans x 800–950 and y 330–356; the menu goes under it at y 360, which does not fit.
      render(
        <ContextMenu open at={{ x: 800, y: 360, endX: 950, endY: 326 }} label="Step to" items={[{ id: "a", label: "A", run: vi.fn() }]} onClose={vi.fn()} />,
      );
      const menu = screen.getByRole("menu", { name: "Step to" });
      expect(menu.style.left).toBe("650px");
      expect(menu.style.top).toBe("126px");
    } finally {
      Object.assign(window, { innerWidth: viewport.w, innerHeight: viewport.h });
      width.mockRestore();
      height.mockRestore();
    }
  });
});
