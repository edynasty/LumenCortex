import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubAgent } from "../../lib/hub-types";
import { AgentDetail } from "./AgentDetail";
import type { AgentHub } from "./useAgentHub";

vi.mock("./AgentDebug", () => ({
  AgentPauseBar: () => null, PauseNextToggle: () => null, PausePoints: () => null, useRunDebug: () => undefined,
}));

const labels = copy.en;
const hub = (command = vi.fn()) => ({
  view: { agents: [] }, steers: [], messages: [], output: [], busy: false, notice: "", command,
}) as unknown as AgentHub;
const agent = (overrides: Partial<HubAgent>) => ({ sessionId: "root", state: "failed", live: false, role: "main", revision: 1, ...overrides }) as HubAgent;

// HB-D14 / SR-08 / SR-09: top-level agents navigate to the conversation to continue explicitly under
// current settings (never sending Hub retry); child agents offer no direct Hub retry and explain that
// they must be restarted from the parent session's task (Core HB-RC3-05).
it("navigates a top-level agent to its conversation and blocks direct Hub retry for a child", async () => {
  const user = userEvent.setup();
  const command = vi.fn();
  const onOpenSession = vi.fn();
  const view = render(<AgentDetail agent={agent({})} hub={hub(command)} root="root" labels={labels} onOpenSession={onOpenSession} />);
  expect(screen.queryByRole("button", { name: labels.hubRetry })).toBeNull();
  await user.click(screen.getByRole("button", { name: labels.hubRetryInThread }));
  expect(onOpenSession).toHaveBeenCalledWith("root");
  expect(command).not.toHaveBeenCalled();

  view.rerender(<AgentDetail agent={agent({ sessionId: "child", parentSessionId: "root", role: "worker" })} hub={hub(command)} root="root" labels={labels} onOpenSession={onOpenSession} />);
  expect(screen.queryByRole("button", { name: labels.hubRetry })).toBeNull();
  expect(screen.queryByRole("button", { name: labels.hubRetryInThread })).toBeNull();
  expect(screen.getByText(labels.childRestartHint)).toBeInTheDocument();
  expect(command).not.toHaveBeenCalled();
});
