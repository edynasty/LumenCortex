import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { CommandPalette, type PaletteAction } from "./CommandPalette";

const entries = () => ["Alpha", "Beta", "Gamma"].map((label) => ({ id: label.toLowerCase(), icon: null, label, run: vi.fn() }));

function palette(actions: PaletteAction[]) {
  return <CommandPalette labels={copy.en} groups={[]} actions={actions} onOpenThread={vi.fn()} onClose={vi.fn()} />;
}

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
});
