import { act, render, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubAgent } from "../../lib/hub-types";
import type { Session } from "../../types";
import { AgentDetail } from "../../components/timeline/AgentDetail";
import type { AgentHub } from "../../components/timeline/useAgentHub";
import { ThreadComposer } from "../../components/thread/ThreadComposer";
import { useAgentActions } from "./useAgentActions";

const mocks = vi.hoisted(() => ({
  startAgent: vi.fn(),
  continueAgent: vi.fn(),
  cancelSubtree: vi.fn(),
  approveWorkflowGate: vi.fn(),
  createSessionWithRuntime: vi.fn(),
  updateSessionUI: vi.fn(),
  state: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));
vi.mock("../../components/timeline/AgentDebug", () => ({
  AgentPauseBar: () => null,
  PauseNextToggle: () => null,
  PausePoints: () => null,
  useRunDebug: () => undefined,
}));

const labels = copy.en;
const childSession: Session = {
  id: "child-1",
  createdAt: "",
  updatedAt: "",
  status: "failed",
  kind: "child",
  parentSessionId: "root-1",
  goal: "child work",
};
const rootSession: Session = {
  id: "root-1",
  createdAt: "",
  updatedAt: "",
  status: "failed",
  kind: "thread",
  goal: "root work",
};

describe("SR-09: unified child execution entry guards across UI and actions", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.state.mockResolvedValue({ workspace: "/repo", sessions: [rootSession, childSession], activeRuns: [] });
    mocks.cancelSubtree.mockResolvedValue({ requested: ["child-1"], elsewhere: [], changed: [], unknown: [], truncated: false });
  });

  // SR-09 (1): Timeline AgentDetail must NOT offer Hub Retry for a child agent; shows childRestartHint instead.
  it("AgentDetail blocks Hub Retry for child agents and preserves Cancel and Open Session", async () => {
    const user = userEvent.setup();
    const command = vi.fn();
    const onOpenSession = vi.fn();
    const hub = {
      view: { agents: [] }, steers: [], messages: [], output: [], busy: false, notice: "", command,
    } as unknown as AgentHub;
    const childAgent = {
      sessionId: "child-1", parentSessionId: "root-1", state: "failed", live: false, role: "worker", revision: 2,
    } as HubAgent;

    render(<AgentDetail agent={childAgent} hub={hub} root="root-1" labels={labels} onOpenSession={onOpenSession} />);
    expect(screen.queryByRole("button", { name: labels.hubRetry })).toBeNull();
    expect(screen.getByText(labels.childRestartHint)).toBeInTheDocument();
    // Open session still works.
    await user.click(screen.getByRole("button", { name: labels.tlOpenSession }));
    expect(onOpenSession).toHaveBeenCalledWith("child-1");
    expect(command).not.toHaveBeenCalled();
  });

  // SR-09 (2): ThreadComposer in readOnlyHint mode (used for child sessions) hides follow-up input/submit,
  // displays childRestartHint, and still offers Stop when running.
  it("ThreadComposer blocks follow-up input for child sessions while preserving Stop when running", async () => {
    const user = userEvent.setup();
    const onCancel = vi.fn();
    const onSubmit = vi.fn();
    render(
      <ThreadComposer
        runtime={{ kind: "local" }}
        copy={{ ...labels, noModels: "" }}
        projectName="repo"
        projectPath="/repo"
        modelRef=""
        models={[]}
        recentModelRefs={[]}
        onOpenSettings={vi.fn()}
        effortOptions={[]}
        agent={{ value: "agent", agents: [], locked: true, onChange: vi.fn() } as any}
        policy="workspace"
        contextPaths={[]}
        goal=""
        running={true}
        busy={false}
        textareaRef={{ current: null }}
        readOnlyHint={labels.childRestartHint}
        onGoalChange={vi.fn()}
        onModelChange={vi.fn()}
        onPolicyChange={vi.fn()}
        onEffortChange={vi.fn()}
        onPickContextFiles={vi.fn()}
        onPickContextFolder={vi.fn()}
        onRemoveContextPath={vi.fn()}
        onCancel={onCancel}
        onSubmit={onSubmit}
      />,
    );

    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.getByText(labels.childRestartHint)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: labels.stop }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  // SR-09 (3): useAgentActions blocks startAgent, submitTask, retryCurrent, and sendReviewInstruction on
  // a child session without calling bridge.startAgent / bridge.continueAgent, while preserving cancelAgent.
  it("useAgentActions blocks ordinary Start, Continue, Retry, and Review on child sessions while keeping Stop", async () => {
    const setError = vi.fn();
    const { result } = renderHook(() => useAgentActions({
      selectedSessionId: childSession.id,
      currentSession: childSession,
      running: false,
      busy: false,
      workspace: "/repo",
      goal: "try continuing child",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: "/repo", checkoutKey: "", id: childSession.id },
      quoteCopy: { header: "", truncated: "", otherCheckout: "", blocked: "" },
      clearQuotes: vi.fn(),
      runtimeKind: "local",
      getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
      setWorkspaceState: vi.fn(),
      onCreated: vi.fn(),
      onReviewSent: vi.fn(),
      setGoal: vi.fn(),
      clearContextPaths: vi.fn(),
      setRuntimeKind: vi.fn(),
      setBusy: vi.fn(),
      setError,
      stopCopy: { elsewhere: "", changed: "", unknown: "", truncated: "", none: "" },
      onNotice: vi.fn(),
      refreshCurrent: vi.fn().mockResolvedValue(undefined),
      resetSessionRuntime: vi.fn(),
      workflowSummary: null,
      replaceWorkflowSummary: vi.fn(),
    }));

    await act(async () => { await result.current.startAgent(childSession.id); });
    await act(async () => { await result.current.submitTask({ preventDefault: vi.fn() } as unknown as React.FormEvent<HTMLFormElement>); });
    await act(async () => { await result.current.retryCurrent(); });
    await act(async () => { await result.current.sendReviewInstruction("a.ts", "fix it"); });

    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect(setError).toHaveBeenCalled();

    // Stop / CancelSubtree remains allowed on child sessions.
    await act(async () => { await result.current.cancelAgent(); });
    expect(mocks.cancelSubtree).toHaveBeenCalledWith(childSession.id);
  });
});
