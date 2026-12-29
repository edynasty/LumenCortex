import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { PageBar } from "./PageBar";

vi.mock("../../lib/bridge", () => ({ bridge: { evalConfig: vi.fn(() => Promise.resolve({})) } }));

const labels = copy.en;
const session = (overrides: Partial<Session>): Session => ({ id: "s", createdAt: "", updatedAt: "", goal: "g", status: "interrupted", ...overrides });
const bar = (current: Session, parent?: Session, view: "conversation" | "changes" = "conversation") => (
  <PageBar
    route={{ kind: "thread", sessionId: current.id, view }}
    size={{ compact: false, narrow: false }}
    current={current}
    parent={parent}
    runtime={{ kind: "local" }}
    running={current.status === "running"}
    busy={false}
    labels={labels}
    onSetRoute={vi.fn()}
    onCleanupWorktree={vi.fn()}
    onCancelAgent={vi.fn()}
    onStartAgent={vi.fn()}
  />
);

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
