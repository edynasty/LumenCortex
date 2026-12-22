import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import { copy } from "../lib/i18n/app-copy";
import type { Session } from "../types";
import { TitleModeSwitch } from "./TitleModeSwitch";

const labels = copy.en;
const at = "2026-11-01T00:00:00Z";
const session = (id: string): Session => ({ id, createdAt: at, updatedAt: at, status: "waiting_gate", goal: id });

const attention: SidebarGroup = {
  key: "attention",
  label: labels.attentionThreads,
  sessions: [{
    session: session("s1"),
    runtime: { kind: "local", path: "/repo" },
    title: "Waiting task",
    active: false,
    pinned: false,
    archived: false,
    statusLabel: labels.waiting,
  }],
};

/** A stand-in inbox: it holds the focus in a row, as the real list does, and closes on the badge. */
function Harness({ closed }: { closed: () => void }) {
  return (
    <TitleModeSwitch
      mode="ide"
      compact={false}
      labels={labels}
      attention={attention}
      renderInbox={(request) => (
        <div role="dialog" aria-label={labels.attentionThreads}>
          <button type="button" autoFocus onClick={request.onClose}>a row</button>
        </div>
      )}
    />
  );
}

describe("TitleModeSwitch", () => {
  it("hands the focus back to the badge when the badge itself closes the list", async () => {
    // WebKit does not focus a button it clicks, so the close must put the focus back: the row the list
    // held is removed with it (DESIGN §5: closing gives the focus back to the badge).
    document.body.innerHTML = "";
    const { container } = render(<Harness closed={vi.fn()} />, { container: document.body });
    const badge = container.querySelector<HTMLElement>(".mode-pulse-hit")!;
    expect(badge).not.toBeNull();
    fireEvent.click(badge);
    await waitFor(() => expect(screen.getByRole("dialog", { name: labels.attentionThreads })).toBeTruthy());
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "a row" }));

    fireEvent.click(badge);
    await waitFor(() => expect(screen.queryByRole("dialog", { name: labels.attentionThreads })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(badge));
  });
});
