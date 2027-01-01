import { act, render, screen, waitFor } from "@testing-library/react";
import { invalidateSession } from "../../lib/session-invalidation";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent, TaskStateInfo } from "../../types";
import { TaskStatePanel } from "./TaskStatePanel";

const mocks = vi.hoisted(() => ({
  taskState: vi.fn(),
  setTaskBrief: vi.fn(),
  editTaskReference: vi.fn(),
  editTaskNote: vi.fn(),
  resolveThread: vi.fn(),
  resetContext: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

function info(patch: Partial<TaskStateInfo["state"]> = {}, rest: Partial<TaskStateInfo> = {}): TaskStateInfo {
  return {
    sessionId: "s1",
    version: 3,
    pendingEdits: 0,
    state: { brief: "Fix the window", resolution: { state: "open" }, windowStartSeq: 0, ...patch },
    obligations: [],
    readyForReview: false,
    ...rest,
  };
}

function event(seq: number, type: string, sessionId = "s1"): RuntimeEvent {
  return { seq, at: "2026-10-17T00:00:00Z", type, sessionId };
}

describe("TaskStatePanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
  });

  it("distinguishes unavailable evidence from withheld task state and disables edits to withheld references", async () => {
    mocks.taskState.mockResolvedValueOnce(info({ references: [{ id: "hidden", targetWithheld: true }] }, { evidenceUnavailable: true, notesTruncated: true }));
    const { rerender } = render(<TaskStatePanel sessionId="s1" running={false} events={[]} labels={labels} />);
    expect(await screen.findByText(labels.taskStatePartial)).toBeInTheDocument();
    expect(screen.getByText(labels.taskEvidenceUnavailable)).toBeInTheDocument();
    expect(screen.getByText(labels.taskReferenceWithheld)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.taskReferenceRemove })).not.toBeInTheDocument();
    mocks.taskState.mockResolvedValueOnce(info({}, { withdrawn: true }));
    rerender(<TaskStatePanel sessionId="s2" running={false} events={[]} labels={labels} />);
    expect(await screen.findByRole("status")).toHaveTextContent(labels.taskStateWithdrawn);
    expect(screen.queryByRole("textbox", { name: labels.taskBrief })).not.toBeInTheDocument();
  });
  it("shows Core's view, sets the resolution as the user, and hides obligations once resolved", async () => {
    const obligations: TaskStateInfo["obligations"] = ["work_units", "pending_application"];
    mocks.taskState.mockResolvedValue(info({}, { obligations }));
    mocks.resolveThread.mockResolvedValue(info({ resolution: { state: "done", by: "user", actor: "desktop-user" } }, { obligations }));
    render(<TaskStatePanel sessionId="s1" running={false} events={[]} labels={labels} />);

    expect(await screen.findByText(labels.taskObligationWorkUnits)).toBeTruthy();
    expect(screen.getByText(labels.taskObligationPendingApplication)).toBeTruthy();
    expect(screen.getByRole("radio", { name: labels.taskResolutionOpen }).getAttribute("aria-checked")).toBe("true");

    await userEvent.click(screen.getByRole("radio", { name: labels.taskResolutionDone }));
    expect(mocks.resolveThread).toHaveBeenCalledWith("s1", "done");
    await waitFor(() => expect(screen.getByRole("radio", { name: labels.taskResolutionDone }).getAttribute("aria-checked")).toBe("true"));
    expect(screen.getByText(labels.taskResolvedByUser)).toBeTruthy();
    expect(screen.queryByText(labels.taskObligationWorkUnits)).toBeNull();
  });

  it("saves only a changed brief, trimmed, and shows that it applies at the next step", async () => {
    mocks.taskState.mockResolvedValue(info());
    mocks.setTaskBrief.mockResolvedValue(info({ brief: "Keep the API" }, { pendingEdits: 1 }));
    render(<TaskStatePanel sessionId="s1" running events={[]} labels={labels} />);

    const field = await screen.findByRole("textbox", { name: labels.taskBrief });
    await waitFor(() => expect((field as HTMLTextAreaElement).value).toBe("Fix the window"));
    const save = screen.getByRole("button", { name: labels.taskBriefSave });
    expect((save as HTMLButtonElement).disabled).toBe(true);

    await userEvent.clear(field);
    await userEvent.type(field, "  Keep the API  ");
    await userEvent.click(save);
    expect(mocks.setTaskBrief).toHaveBeenCalledWith("s1", "Keep the API");
    expect(await screen.findByText(labels.taskPendingEdits.replace("{count}", "1"))).toBeTruthy();
  });

  it("adds a path and excludes a suggested reference", async () => {
    const suggested = { id: "ref_1", kind: "path", target: "internal/window/window.go", state: "suggested", by: "agent", at: "" };
    mocks.taskState.mockResolvedValue(info({ references: [suggested] }));
    mocks.editTaskReference.mockImplementation(async (_id: string, edit: { target: string; state: string }) =>
      info({ references: [{ ...suggested, target: edit.target, state: edit.state }] }),
    );
    render(<TaskStatePanel sessionId="s1" running={false} events={[]} labels={labels} />);

    expect(await screen.findByText(labels.taskReferenceSuggested)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: labels.taskReferenceExclude }));
    expect(mocks.editTaskReference).toHaveBeenCalledWith("s1", { kind: "path", target: "internal/window/window.go", state: "excluded" });

    await userEvent.type(screen.getByRole("textbox", { name: labels.taskReferenceAdd }), " cmd/main.go ");
    await userEvent.click(screen.getByRole("button", { name: labels.taskReferenceAdd }));
    expect(mocks.editTaskReference).toHaveBeenLastCalledWith("s1", { kind: "path", target: "cmd/main.go", state: "included" });
  });

  it("lists notes newest first, removes one, refuses an over-long add and adds a trimmed note", async () => {
    const notes = [
      { id: "n1", text: "Releases cut from rel-<version>.", by: "agent", at: "", cites: [{ path: "docs/release.md", blob: "b" }] },
      { id: "u1a", text: "Ship behind the beta flag.", by: "user", at: "" },
    ];
    mocks.taskState.mockResolvedValue(info({ notes }));
    mocks.editTaskNote.mockResolvedValue(info({ notes }));
    render(<TaskStatePanel sessionId="s1" running={false} events={[]} labels={labels} />);

    const first = await screen.findByText("Ship behind the beta flag.");
    const second = screen.getByText("Releases cut from rel-<version>.");
    expect(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText("release.md")).toBeTruthy();

    await userEvent.click(screen.getAllByRole("button", { name: labels.taskNoteRemove })[1]);
    expect(mocks.editTaskNote).toHaveBeenCalledWith("s1", { id: "n1", remove: true });

    const field = screen.getByRole("textbox", { name: labels.taskNoteAdd });
    const add = screen.getByRole("button", { name: labels.taskNoteAdd });
    await userEvent.click(field);
    await userEvent.paste("界".repeat(171));
    expect((add as HTMLButtonElement).disabled).toBe(true);
    await userEvent.clear(field);
    await userEvent.type(field, "  Keep the v1 API  ");
    await userEvent.click(add);
    expect(mocks.editTaskNote).toHaveBeenLastCalledWith("s1", { text: "Keep the v1 API" });
  });

  it("disables reset while running and presents a held run as running elsewhere", async () => {
    mocks.taskState.mockResolvedValue(info());
    mocks.resetContext.mockRejectedValue("run is active in another process or engine");
    const { rerender } = render(<TaskStatePanel pane="window" sessionId="s1" running events={[]} labels={labels} />);

    const reset = await screen.findByRole("button", { name: labels.taskResetContext });
    await waitFor(() => expect(mocks.taskState).toHaveBeenCalled());
    expect((reset as HTMLButtonElement).disabled).toBe(true);

    rerender(<TaskStatePanel pane="window" sessionId="s1" running={false} events={[]} labels={labels} />);
    await waitFor(() => expect((reset as HTMLButtonElement).disabled).toBe(false));
    await userEvent.click(reset);
    expect((await screen.findByRole("alert")).textContent).toBe(labels.runningElsewhereError);
  });

  it("withdraws the review hint as soon as a follow-up starts, even before the durable row changes", async () => {
    mocks.taskState.mockResolvedValue(info({}, { readyForReview: true }));
    const panel = (status: string, running = false) => (
      <TaskStatePanel sessionId="s1" running={running} events={[]} labels={labels} sessionStatus={status} />
    );
    const { rerender } = render(panel("completed"));
    expect(await screen.findByText(labels.taskReadyForReview)).toBeInTheDocument();
    rerender(panel("completed", true));
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
    for (const status of ["running", "interrupted", "failed", "waiting_gate", "created", "unknown"]) {
      rerender(panel(status));
      expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
    }
  });

  it("withdraws stale readiness after a discarded page and ignores an earlier in-flight read", async () => {
    const open = info({}, { readyForReview: true });
    const slow = Promise.withResolvers<TaskStateInfo>();
    mocks.taskState.mockResolvedValueOnce(open).mockReturnValueOnce(slow.promise)
      .mockResolvedValueOnce(info({ resolution: { state: "done" } }));
    render(<TaskStatePanel sessionId="s1" running={false} events={[]} labels={labels} sessionStatus="completed" />);
    expect(await screen.findByText(labels.taskReadyForReview)).toBeVisible();
    act(() => invalidateSession("s1"));
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
    await act(async () => invalidateSession("s1"));
    await act(async () => slow.resolve(open));
    expect(screen.queryByText(labels.taskReadyForReview)).toBeNull();
  });

  it("re-reads on this session's Task State events only", async () => {
    mocks.taskState.mockResolvedValue(info());
    const history = [event(1, "task_state.changed")];
    const { rerender } = render(<TaskStatePanel sessionId="s1" running events={history} labels={labels} />);
    await waitFor(() => expect(mocks.taskState).toHaveBeenCalledTimes(1));

    rerender(<TaskStatePanel sessionId="s1" running events={[...history, event(2, "tool.output"), event(3, "task_state.changed", "s2")]} labels={labels} />);
    rerender(<TaskStatePanel sessionId="s1" running events={[...history, event(2, "tool.output"), event(3, "task_state.changed", "s2"), event(4, "task_state.edits_applied")]} labels={labels} />);
    await waitFor(() => expect(mocks.taskState).toHaveBeenCalledTimes(2));
    const settled = Promise.withResolvers<void>();
    setTimeout(settled.resolve, 20);
    await settled.promise;
    expect(mocks.taskState).toHaveBeenCalledTimes(2);
  });
});
