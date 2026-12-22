import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { summarizePulse, type ModePulse, type PulseItem } from "../pulse/focus-pulse";
import type { WorkbenchMode } from "../store/types";
import { ModeSwitch, type ModeSwitchLabels, type ModeSwitchProps } from "./ModeSwitch";

const labels: ModeSwitchLabels = {
  group: "Workspace",
  agents: "Agents",
  ide: "IDE",
  pulse: (pulse) => `${pulse.total} waiting`,
  views: { agents: "Agents View", ide: "IDE View" },
};

const waiting = (...ids: string[]): ModePulse | null =>
  summarizePulse(ids.map((id): PulseItem => ({ id, kind: id.startsWith("f") ? "failed" : "approval", mode: "agents", title: id })), "agents");

function renderSwitch(mode: WorkbenchMode, extra: Partial<ModeSwitchProps> = {}) {
  const onChange = vi.fn();
  const view = render(<ModeSwitch mode={mode} labels={labels} onChange={onChange} {...extra} />);
  return { onChange, ...view };
}

afterEach(() => vi.useRealTimers());

describe("ModeSwitch", () => {
  it("is a radio group with the current mode checked and the only tab stop", () => {
    renderSwitch("agents");
    expect(screen.getByRole("radiogroup", { name: "Workspace" })).toBeInTheDocument();
    const agents = screen.getByRole("radio", { name: "Agents" });
    const ide = screen.getByRole("radio", { name: "IDE" });
    expect(agents).toHaveAttribute("aria-checked", "true");
    expect(agents).toHaveAttribute("tabindex", "0");
    expect(ide).toHaveAttribute("aria-checked", "false");
    expect(ide).toHaveAttribute("tabindex", "-1");
  });

  it("switches with one click, and a click on the current mode does nothing", async () => {
    const { onChange } = renderSwitch("agents");
    await userEvent.click(screen.getByRole("radio", { name: "Agents" }));
    expect(onChange).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("radio", { name: "IDE" }));
    expect(onChange).toHaveBeenCalledWith("ide");
  });

  it("chooses with the arrows, Home and End, without wrapping, and moves focus along", async () => {
    const { onChange, rerender } = renderSwitch("agents");
    screen.getByRole("radio", { name: "Agents" }).focus();
    const user = userEvent.setup();
    await user.keyboard("{ArrowLeft}");
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenLastCalledWith("ide");
    expect(screen.getByRole("radio", { name: "IDE" })).toHaveFocus();
    rerender(<ModeSwitch mode="ide" labels={labels} onChange={onChange} />);
    await user.keyboard("{Home}");
    expect(onChange).toHaveBeenLastCalledWith("agents");
  });

  it("shows only the other mode's pulse, as a count, and says what is waiting", () => {
    const pulse = waiting("a1", "f1");
    const { rerender, onChange } = renderSwitch("ide", { pulse: { agents: pulse } });
    const agents = screen.getByRole("radio", { name: "Agents, 2 waiting" });
    expect(agents).toHaveTextContent("2");
    expect(agents.querySelector(".mode-pulse")).toHaveClass("is-approval");
    // In the Agents workspace its own waiting items are on screen; the segment stays quiet.
    rerender(<ModeSwitch mode="agents" labels={labels} onChange={onChange} pulse={{ agents: pulse }} />);
    expect(screen.getByRole("radio", { name: "Agents" }).querySelector(".mode-pulse")).toBeNull();
  });

  it("opens the waiting list from the badge, a button of its own after the radio group", async () => {
    const onOpenPulse = vi.fn();
    const pulse = waiting("a1", "f1");
    const props = { pulse: { agents: pulse }, onOpenPulse, labels: { ...labels, pulseOpen: (name: string) => `${name}: open inbox` } };
    const { rerender, onChange } = renderSwitch("ide", props);
    const badge = screen.getByRole("button", { name: "Agents: open inbox" });
    // Not inside the radio group: a radio cannot hold a button, and a click on a segment only switches.
    expect(screen.getByRole("radiogroup").contains(badge)).toBe(false);
    expect(badge).toHaveAttribute("aria-haspopup", "dialog");
    expect(badge).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(badge);
    expect(onOpenPulse).toHaveBeenCalledWith("agents", badge);
    expect(onChange).not.toHaveBeenCalled();
    rerender(<ModeSwitch mode="ide" onChange={onChange} {...props} pulseOpen="agents" />);
    expect(screen.getByRole("button", { name: "Agents: open inbox" })).toHaveAttribute("aria-expanded", "true");
    // In the mode it belongs to there is no badge, so no button either.
    rerender(<ModeSwitch mode="agents" onChange={onChange} {...props} />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("has no badge button without somewhere to open, or with nothing waiting", () => {
    const { rerender, onChange } = renderSwitch("ide", { pulse: { agents: waiting("a1") } });
    expect(screen.queryByRole("button")).toBeNull();
    rerender(<ModeSwitch mode="ide" labels={labels} onChange={onChange} onOpenPulse={vi.fn()} pulse={{ agents: null }} />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("keeps names when only icons show, and carries the shortcuts", () => {
    renderSwitch("agents", { compact: true, shortcuts: { ide: "⌃⌘2" }, keyshortcuts: { ide: "Control+Meta+2" } });
    const ide = screen.getByRole("radio", { name: "IDE" });
    expect(ide).toHaveAttribute("aria-keyshortcuts", "Control+Meta+2");
    expect(ide).toHaveAttribute("title", "IDE ⌃⌘2");
    expect(ide.querySelector(".mode-seg-label")).toBeNull();
  });

  it("marks a new arrival once, not the first value and not a shrinking set", () => {
    vi.useFakeTimers();
    const onChange = vi.fn();
    const view = (pulse: ModePulse | null) => <ModeSwitch mode="ide" labels={labels} onChange={onChange} pulse={{ agents: pulse }} />;
    const { rerender } = render(view(waiting("a1")));
    const badge = () => document.querySelector(".mode-pulse");
    expect(badge()).not.toHaveClass("is-fresh");
    rerender(view(waiting("a1", "a2")));
    expect(badge()).toHaveClass("is-fresh");
    act(() => vi.advanceTimersByTime(500));
    expect(badge()).not.toHaveClass("is-fresh");
    rerender(view(waiting("a2")));
    expect(badge()).not.toHaveClass("is-fresh");
  });

  it("speaks a switch made elsewhere once, and leaves one made on the switch to the radio", () => {
    vi.useFakeTimers();
    const onChange = vi.fn();
    const outside = document.body.appendChild(document.createElement("button"));
    const view = (mode: WorkbenchMode) => <ModeSwitch mode={mode} labels={labels} onChange={onChange} />;
    const { rerender } = render(view("agents"));
    const region = screen.getByRole("status");
    // The workspace the window opens on is not news.
    expect(region).toHaveTextContent(/^$/);
    // ⌃⌘2 with the caret in the workspace: the region names the one coming forward.
    outside.focus();
    rerender(view("ide"));
    expect(region).toHaveTextContent(/^IDE View$/);
    // Back on the switch itself, before that text has cleared: the radio's change of state says it,
    // and the region empties, so naming the IDE again straight after is still a change of text.
    screen.getByRole("radio", { name: "Agents" }).focus();
    rerender(view("agents"));
    expect(region).toHaveTextContent(/^$/);
    outside.focus();
    rerender(view("ide"));
    expect(region).toHaveTextContent(/^IDE View$/);
    act(() => vi.advanceTimersByTime(4000));
    expect(region).toHaveTextContent(/^$/);
    expect(region.closest('[role="radiogroup"]')).toBeNull();
    outside.remove();
  });

  // An item handled while the arrival mark is still on must not leave the mark on for good: the badge
  // would then replay the arrival every time it is shown again (each switch back to the other mode).
  it("clears the arrival mark even when the set shrinks or changes while it is on", () => {
    vi.useFakeTimers();
    const onChange = vi.fn();
    const view = (pulse: ModePulse | null, mode: WorkbenchMode = "ide") => <ModeSwitch mode={mode} labels={labels} onChange={onChange} pulse={{ agents: pulse }} />;
    const { rerender } = render(view(waiting("a1")));
    const badge = () => document.querySelector(".mode-pulse");
    rerender(view(waiting("a1", "a2")));
    expect(badge()).toHaveClass("is-fresh");
    act(() => vi.advanceTimersByTime(100));
    rerender(view(waiting("a2")));
    act(() => vi.advanceTimersByTime(500));
    expect(badge()).not.toHaveClass("is-fresh");

    rerender(view(waiting("a2", "a3")));
    expect(badge()).toHaveClass("is-fresh");
    act(() => vi.advanceTimersByTime(100));
    rerender(view(waiting("a2", "f1")));
    act(() => vi.advanceTimersByTime(500));
    expect(badge()).not.toHaveClass("is-fresh");
  });

  // A switch shows the other segment's badge again; nothing arrived, so nothing is marked.
  it("does not mark an arrival when a switch brings the badge back with the same waiting set", () => {
    const onChange = vi.fn();
    const view = (mode: WorkbenchMode) => <ModeSwitch mode={mode} labels={labels} onChange={onChange} pulse={{ agents: waiting("a1", "f1") }} />;
    const { rerender } = render(view("ide"));
    const badge = () => document.querySelector(".mode-pulse");
    expect(badge()).not.toHaveClass("is-fresh");
    rerender(view("agents"));
    expect(badge()).toBeNull();
    rerender(view("ide"));
    expect(badge()).not.toHaveClass("is-fresh");
  });
});
