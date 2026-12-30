import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { UpdateAction, UpdateState } from "../../types";
import { ExecutionTasks } from "../thread/ExecutionTasks";
import { DesktopUpdateProvider, SoftwareUpdate, UpdateBanner } from "./SoftwareUpdate";

const labels = copy.en;
const idle: UpdateState = { phase: "idle", currentVersion: "1.2.0", revision: 0 };
const available: UpdateState = { ...idle, phase: "available", revision: 2, version: "1.3.0", notes: "<b>First</b>\nSecond" };
const ready: UpdateState = { ...available, phase: "ready", revision: 6 };

function native(initial: UpdateState | Promise<UpdateState>) {
  const action = vi.fn<(action: UpdateAction) => Promise<UpdateState>>();
  const listeners = new Map<string, (state: UpdateState) => void>();
  const read = vi.fn(async () => initial);
  vi.stubGlobal("go", { main: { App: { GetUpdateState: read, UpdateAction: action } } });
  vi.stubGlobal("runtime", {
    EventsOn(name: string, listener: (state: UpdateState) => void) {
      listeners.set(name, listener);
      return () => listeners.delete(name);
    },
  });
  return { action, read, emit: (state: UpdateState) => act(() => { listeners.get("desktop:update")?.(state); }) };
}

afterEach(() => { vi.unstubAllGlobals(); });

const panel = <DesktopUpdateProvider><SoftwareUpdate labels={labels} /></DesktopUpdateProvider>;

describe("Desktop software updates", () => {
  it("does not invent an installed version or offer actions without the native bridge", () => {
    render(panel);
    expect(screen.getByText(labels.updateDesktopOnly)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("subscribes before the read and ignores late or duplicate revisions, including command receipts", async () => {
    const user = userEvent.setup();
    const read = Promise.withResolvers<UpdateState>();
    const receipt = Promise.withResolvers<UpdateState>();
    const { emit, action } = native(read.promise);
    action.mockReturnValueOnce(receipt.promise);
    render(panel);
    emit(available);
    await act(async () => read.resolve(idle));
    expect(screen.getByText("Current version: 1.2.0")).toBeVisible();
    expect(screen.getByText("Version 1.3.0 is available")).toBeVisible();
    expect(screen.getByText("<b>First</b> Second")).toBeVisible();
    await user.click(screen.getByRole("button", { name: labels.updateDownload }));
    expect(action).toHaveBeenCalledWith("download");
    const start: UpdateState = { ...available, phase: "downloading", revision: 3 };
    emit(start);
    expect(screen.getByRole("progressbar")).not.toHaveAttribute("value");
    emit({ ...start, revision: 4, total: 2048, downloaded: 1024 });
    await act(async () => receipt.resolve(start));
    emit({ ...start, revision: 4, total: 2048, downloaded: 0 });
    expect(screen.getByRole("progressbar")).toHaveAttribute("value", "50");
    expect(screen.getByText("50% · 1.0 KB / 2.0 KB")).toBeVisible();
    emit({ ...available, phase: "verifying", revision: 5 });
    expect(screen.getByText(labels.updateVerifying)).toBeVisible();
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    emit(ready);
    expect(screen.getByRole("button", { name: labels.updateInstall })).toBeEnabled();
  });

  it("only reports an up-to-date result after a completed check and cancels through the backend", async () => {
    const user = userEvent.setup();
    const { emit, action } = native(idle);
    action.mockResolvedValueOnce({ ...idle, revision: 1, phase: "checking" })
      .mockResolvedValueOnce({ ...available, phase: "downloading", revision: 4 })
      .mockResolvedValueOnce({ ...available, revision: 5 });
    render(panel);
    await user.click(await screen.findByRole("button", { name: labels.updateCheck }));
    expect(screen.getByText(labels.updateChecking)).toBeVisible();
    expect(screen.queryByText(labels.updateLatest)).toBeNull();
    emit({ ...idle, revision: 2, checked: true });
    expect(screen.getByText(labels.updateLatest)).toBeVisible();
    emit({ ...available, revision: 3 });
    await user.click(screen.getByRole("button", { name: labels.updateDownload }));
    await user.click(screen.getByRole("button", { name: labels.updateCancelDownload }));
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.getByRole("button", { name: labels.updateDownload })).toBeEnabled();
    expect(action.mock.calls.flat()).toEqual(["check", "download", "cancel"]);
  });

  it("awaits the activity probe, lets the user decline, and blocks new tasks only after confirmation", async () => {
    const user = userEvent.setup();
    const { emit, action } = native(ready);
    const active = { ...ready, revision: 7, active: 2, needsConfirmation: true };
    const declined = { ...ready, revision: 8 };
    action.mockResolvedValueOnce(ready).mockResolvedValueOnce(declined).mockResolvedValueOnce(declined)
      .mockResolvedValueOnce({ ...ready, phase: "draining", revision: 10, active: 2 });
    render(
      <DesktopUpdateProvider>
        <SoftwareUpdate labels={labels} />
        <ExecutionTasks tasks={[{ id: "job", objective: "Review", state: "proposed" }]} nodes={[]} results={new Map()}
          pending={{}} notice={null} labels={labels} parentBusy={false} onStart={vi.fn()} onStop={vi.fn()} onOpen={vi.fn()} />
      </DesktopUpdateProvider>,
    );
    const start = screen.getByRole("button", { name: labels.taskStart });
    await user.dblClick(await screen.findByRole("button", { name: labels.updateInstall }));
    expect(action.mock.calls.flat()).toEqual(["install"]);
    expect(screen.getByText(labels.updateProbe)).toBeVisible();
    emit(active);
    expect(screen.getByRole("group")).toHaveAccessibleName(/Active tasks: 2/);
    await user.click(screen.getByRole("button", { name: labels.cancel }));
    expect(screen.queryByRole("group")).toBeNull();
    await user.click(screen.getByRole("button", { name: labels.updateInstall }));
    emit({ ...active, revision: 9 });
    expect(start).toBeEnabled();
    expect(action.mock.calls.flat()).toEqual(["install", "cancel", "install"]);
    await user.click(screen.getByRole("button", { name: labels.updateConfirm }));
    expect(action).toHaveBeenLastCalledWith("confirm");
    expect(start).toBeDisabled();
    emit({ ...ready, phase: "draining", revision: 11, active: 1 });
    expect(screen.getByText(/Remaining: 1/)).toBeVisible();
    emit({ ...ready, phase: "applying", revision: 12 });
    expect(screen.getByText(labels.updateApplying)).toBeVisible();
    expect(start).toBeDisabled();
    emit({ ...ready, phase: "error", revision: 13, error: "apply" });
    expect(screen.getByRole("alert")).toHaveTextContent(labels.updateErrors.apply);
    expect(start).toBeEnabled();
  });

  it("localizes failures, never exposes raw errors and retries with a fresh check rather than an install", async () => {
    const user = userEvent.setup();
    const zh = copy["zh-CN"];
    const { action } = native({ ...available, phase: "error", error: "signature" });
    action.mockRejectedValueOnce(new Error("private/path")).mockResolvedValueOnce({ ...idle, revision: 3, checked: true });
    render(<DesktopUpdateProvider><SoftwareUpdate labels={zh} /></DesktopUpdateProvider>);
    expect(await screen.findByRole("alert")).toHaveTextContent(zh.updateErrors.signature);
    await user.click(screen.getByRole("button", { name: zh.retry }));
    expect(screen.getByRole("alert")).toHaveTextContent(zh.updateErrors.unknown);
    expect(screen.queryByText(/private/)).toBeNull();
    await user.click(screen.getByRole("button", { name: zh.retry }));
    expect(screen.getByText(zh.updateLatest)).toBeVisible();
    expect(screen.queryByText(zh.updateNotes)).toBeNull();
    expect(action.mock.calls.flat()).toEqual(["check", "check"]);
  });

  it.each([[available, labels.updateDownload, "download"], [ready, labels.updateInstall, "install"]] as const)(
    "restores a valid action after a rejected command in %o", async (initial, label, command) => {
      const user = userEvent.setup();
      const { action, read } = native(initial);
      action.mockRejectedValueOnce(new Error("rejected")).mockResolvedValueOnce({ ...initial, phase: "draining", revision: 8 });
      render(panel);
      await user.click(await screen.findByRole("button", { name: label }));
      expect(read).toHaveBeenCalledTimes(2);
      await user.click(screen.getByRole("button", { name: label }));
      expect(action.mock.calls.flat()).toEqual([command, command]);
    },
  );

  it("reconciles a lost download receipt without resending it", async () => {
    const user = userEvent.setup();
    const { action, read } = native(available);
    action.mockRejectedValueOnce(new Error("lost response"));
    render(panel);
    const start = await screen.findByRole("button", { name: labels.updateDownload });
    read.mockResolvedValueOnce({ ...available, phase: "downloading", downloaded: 20, total: 50, revision: 4 });
    await user.click(start);
    expect(screen.getByRole("progressbar")).toHaveAttribute("value", "40");
    expect(screen.getByRole("button", { name: labels.updateCancelDownload })).toBeEnabled();
    expect(action).toHaveBeenCalledOnce();
  });

  it("keeps automatic checks quiet and dismisses the banner without dismissing a later release", async () => {
    const user = userEvent.setup();
    const { emit, action } = native(idle);
    const open = vi.fn();
    render(<DesktopUpdateProvider><UpdateBanner labels={labels} hidden={false} onOpen={open} /></DesktopUpdateProvider>);
    emit({ ...idle, phase: "checking", revision: 1 });
    expect(screen.queryByRole("status")).toBeNull();
    emit(available);
    await user.click(screen.getByRole("button", { name: labels.updateDismiss }));
    expect(screen.queryByRole("status")).toBeNull();
    emit({ ...available, revision: 3, version: "1.3.1" });
    expect(screen.getByRole("status")).toHaveTextContent("1.3.1");
    await user.click(screen.getByRole("button", { name: labels.updateDetails }));
    expect(open).toHaveBeenCalledOnce();
    expect(action).not.toHaveBeenCalled();
  });
});
