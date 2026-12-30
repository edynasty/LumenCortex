import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { PageBar } from "./PageBar";

vi.mock("../../lib/bridge", () => ({ bridge: { evalConfig: vi.fn(() => Promise.resolve({})) } }));

const labels = copy.en;
const session = (overrides: Partial<Session>): Session => ({ id: "s", createdAt: "", updatedAt: "", goal: "g", status: "interrupted", ...overrides });
const bar = (current: Session, parent?: Session, view: "conversation" | "changes" = "conversation", onSetRoute = vi.fn()) => (
  <PageBar
    route={{ kind: "thread", sessionId: current.id, view }}
    size={{ compact: false, narrow: false }}
    current={current}
    parent={parent}
    runtime={{ kind: "local" }}
    running={current.status === "running"}
    busy={false}
    labels={labels}
    onSetRoute={onSetRoute}
    onCleanupWorktree={vi.fn()}
    onCancelAgent={vi.fn()}
    onStartAgent={vi.fn()}
  />
);

it("hands off only the selected thread's editable goal, not the answer or session context", () => {
  const open = vi.fn();
  const view = render(bar(session({ goal: "Refine the project plan", final: "private answer", title: "private title" }), undefined, "conversation", open));
  fireEvent.click(screen.getByRole("button", { name: labels.toMuseGoal }));
  expect(open).toHaveBeenCalledWith({ kind: "muse", initialObjective: "Refine the project plan" });
  view.rerender(bar(session({ kind: "child" })));
  expect(screen.queryByRole("button", { name: labels.toMuseGoal })).toBeNull();
});

it("leaves Stop and the fixed environment to the composer only while it is visible", () => {
  const current = session({ status: "running" });
  const view = render(bar(current));
  expect(screen.queryByRole("button", { name: labels.stop })).toBeNull();
  expect(screen.queryByText(labels.localRuntime)).toBeNull();
  view.rerender(bar(current, undefined, "changes"));
  expect(screen.getByRole("button", { name: labels.stop })).toBeEnabled();
  expect(screen.getByText(labels.localRuntime)).toBeVisible();
});

// HB-D08: Core refuses a plain Start of a child (HB-RC3-05); the page bar offers none.
it.each([
  ["interrupted", labels.resume],
  ["created", labels.start],
])("offers %s Start/Resume for a top-level thread and none for a child", (status, name) => {
  const view = render(bar(session({ status, kind: "thread" })));
  expect(screen.getByRole("button", { name })).toBeInTheDocument();
  const root = session({ id: "root", status: "running" });
  view.rerender(bar(session({ status, parentSessionId: "root" }), root));
  expect(screen.queryByRole("button", { name })).toBeNull();
  view.rerender(bar(session({ status, kind: "child" })));
  expect(screen.queryByRole("button", { name })).toBeNull();
});
