import { useState } from "react";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { Drawer } from "./Drawer";

function DrawerHarness() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>Open drawer</button>
      <Drawer
        open={open}
        label="Settings"
        closeLabel="Close settings"
        onOpenChange={setOpen}
      >
        <button type="button">First action</button>
        <button type="button">Last action</button>
      </Drawer>
    </>
  );
}

describe("Drawer", () => {
  it("traps focus, closes on Escape, and restores the opener", async () => {
    const user = userEvent.setup();
    render(<DrawerHarness />);

    const opener = screen.getByRole("button", { name: "Open drawer" });
    await user.click(opener);

    const first = screen.getByRole("button", { name: "First action" });
    const last = screen.getByRole("button", { name: "Last action" });
    expect(first).toHaveFocus();

    await user.tab({ shift: true });
    expect(last).toHaveFocus();

    await user.keyboard("{Escape}");
    expect(opener).toHaveFocus();
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Settings", hidden: true })).not.toBeInTheDocument());
  });

  // M1S3-IR-O5: the narrow-window sidebar keeps what was typed in it. A keepMounted drawer, once shown,
  // stays mounted when closed: hidden (out of layout and of the accessibility tree) and inert.
  it("keeps its contents mounted after the first showing when asked to, hidden and inert while closed", async () => {
    function Kept({ open }: { open: boolean }) {
      return (
        <Drawer open={open} label="Sidebar" closeLabel="Close" keepMounted onOpenChange={() => {}}>
          <input aria-label="Search" />
        </Drawer>
      );
    }
    const { rerender, container } = render(<Kept open={false} />);
    expect(container.querySelector(".drawer")).toBeNull();

    rerender(<Kept open />);
    const input = screen.getByRole("textbox", { name: "Search" });
    await userEvent.setup().type(input, "half typed");

    rerender(<Kept open={false} />);
    await waitFor(() => expect(container.querySelector(".drawer")).toHaveAttribute("hidden"));
    const drawer = container.querySelector(".drawer")!;
    expect(drawer).toHaveAttribute("inert", "");
    expect(container.querySelector(".scrim")).toBeNull();
    expect(screen.queryByRole("dialog", { name: "Sidebar" })).toBeNull();

    await act(async () => rerender(<Kept open />));
    expect(screen.getByRole("dialog", { name: "Sidebar" })).not.toHaveAttribute("hidden");
    expect(screen.getByRole("textbox", { name: "Search" })).toBe(input);
    expect(input).toHaveValue("half typed");
  });
});
