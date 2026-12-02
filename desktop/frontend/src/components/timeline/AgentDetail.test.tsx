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

// HB-D14: Core's Hub retry does not carry a Host Start's limits, so a top-level agent is retried from its
// conversation; a child keeps the Hub's retry.
it("retries a top-level agent from its conversation, and a child through the Hub", async () => {
  const user = userEvent.setup();
  const command = vi.fn();
  const onOpenSession = vi.fn();
  const view = render(<AgentDetail agent={agent({})} hub={hub(command)} root="root" labels={labels} onOpenSession={onOpenSession} />);
  expect(screen.queryByRole("button", { name: labels.hubRetry })).toBeNull();
  await user.click(screen.getByRole("button", { name: labels.hubRetryInThread }));
  expect(onOpenSession).toHaveBeenCalledWith("root");
  expect(command).not.toHaveBeenCalled();

  view.rerender(<AgentDetail agent={agent({ sessionId: "child", parentSessionId: "root", role: "worker" })} hub={hub(command)} root="root" labels={labels} onOpenSession={onOpenSession} />);
  await user.click(screen.getByRole("button", { name: labels.hubRetry }));
  expect(command).toHaveBeenCalledWith("child", "retry");
});
