import { render, renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { buildSidebarGroups } from "../../app/presentation-model";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { HomeSections, useHomeSections } from "./HomeSections";

const labels = copy.en;
const at = (minute: number) => new Date(Date.UTC(2026, 10, 1, 0, minute)).toISOString();

function session(id: string, minute: number, overrides: Partial<Session> = {}): Session {
  return { id, createdAt: at(minute), updatedAt: at(minute), status: "completed", goal: `Goal ${id}`, ...overrides };
}

const sessions = [
  session("parent", 9, { status: "running", metadata: { ui: { title: "Parent task" } } }),
  session("gate", 2, { status: "waiting_gate" }),
  session("fail", 5, { status: "failed", error: { kind: "provider", message: "Provider authentication failed" } }),
  session("done", 8, { final: "## Added the migration notes" }),
  session("stuck-child", 6, { status: "waiting_gate", metadata: { subagent: { parentSessionId: "parent" } } }),
  session("running-child", 7, { status: "running", metadata: { subagent: { parentSessionId: "parent" } } }),
  session("old", 10, { status: "failed", metadata: { ui: { archived: true } } }),
];
const activeRunIds = new Set(["parent", "running-child"]);

function renderHome(onOpen = vi.fn(), onShowFolder = vi.fn()) {
  const { result } = renderHook(() => useHomeSections(sessions, activeRunIds));
  render(<HomeSections model={result.current!} workspace="/repo" labels={labels} locale="en" onOpen={onOpen} onShowFolder={onShowFolder} />);
  return { onOpen, onShowFolder };
}

const section = (name: string) => screen.getByRole("region", { name: new RegExp(`^${name}`) });
const rowsIn = (name: string) => within(section(name)).getAllByRole("listitem").map((item) => within(item).getByRole("button"));

describe("Home sections", () => {
  it("lists what needs you as the sidebar's Needs you group does, then what to continue", () => {
    renderHome();
    const sidebar = buildSidebarGroups({ sessions, activeRunIds, workspace: "/repo", labels }).find((group) => group.key === "attention");
    const needsYou = rowsIn(labels.attentionThreads).map((row) => row.getAttribute("title"));
    expect(new Set(needsYou)).toEqual(new Set(sidebar?.sessions.map((thread) => thread.title)));
    expect(within(section(labels.attentionThreads)).getByRole("heading").textContent).toBe(`${labels.attentionThreads}3`);
    // The inbox's order (waiting for approval before failed, newest first within one), as the sidebar
    // lists them (CP-F12); the child names its parent; the failure says why.
    expect(needsYou).toEqual(["Goal stuck-child", "Goal gate", "Goal fail"]);
    expect(needsYou).toEqual(sidebar?.sessions.map((thread) => thread.title));
    expect(rowsIn(labels.attentionThreads)[0].getAttribute("aria-label")).toContain(labels.sessionsInParent("Parent task"));
    expect(rowsIn(labels.attentionThreads)[2].getAttribute("aria-label")).toContain("Provider authentication failed");
    // Top-level only, the running parent included; the archive and running children stay out.
    expect(rowsIn(labels.homeContinue).map((row) => row.getAttribute("title"))).toEqual(["Parent task", "Goal done"]);
    expect(rowsIn(labels.homeContinue)[1].getAttribute("aria-label")).toContain("Added the migration notes");
  });

  it("opens a session from its whole row and a folder from each section's All", async () => {
    const user = userEvent.setup();
    const { onOpen, onShowFolder } = renderHome();
    await user.click(rowsIn(labels.attentionThreads)[1]);
    expect(onOpen).toHaveBeenLastCalledWith("gate");
    await user.click(within(section(labels.attentionThreads)).getByRole("button", { name: labels.homeSeeAllIn(labels.attentionThreads) }));
    expect(onShowFolder).toHaveBeenLastCalledWith("attention");
    await user.click(within(section(labels.homeContinue)).getByRole("button", { name: labels.homeSeeAllIn(labels.homeContinue) }));
    expect(onShowFolder).toHaveBeenLastCalledWith("all");
  });

  it("moves between rows with the arrow keys, within a section", async () => {
    const user = userEvent.setup();
    renderHome();
    const rows = rowsIn(labels.attentionThreads);
    rows[0].focus();
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(rows[1]);
    await user.keyboard("{End}");
    expect(document.activeElement).toBe(rows[2]);
  });

  it("has nothing to show for a new project, so the composer stays centred", () => {
    const { result } = renderHook(() => useHomeSections([], new Set()));
    expect(result.current).toBeNull();
  });
});
