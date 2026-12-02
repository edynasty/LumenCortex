import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { threadWorkspaceLabels } from "../../app/presentation-model";
import { copy } from "../../lib/i18n/app-copy";
import type { Session } from "../../types";
import { ThreadOutcome } from "./ThreadOutcome";

describe("SR-08: honest retry semantics and current-settings disclosure", () => {
  it("does not falsely claim in ZH or EN copy that conversation retry preserves original run limits", () => {
    expect(copy.en.hubRetryInThreadHint).not.toMatch(/keeps the run's/i);
    expect(copy["zh-CN"].hubRetryInThreadHint).not.toContain("保留这次运行的步数与工具调用上限");
    expect(copy.en.hubRetryInThreadHint).toMatch(/current/i);
    expect(copy["zh-CN"].hubRetryInThreadHint).toContain("当前");
  });

  it("discloses in ThreadOutcome that continuing uses current settings and requires explicit click", async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const labels = threadWorkspaceLabels(copy.en, "");
    const failedThread: Session = {
      id: "s-root",
      createdAt: "",
      updatedAt: "",
      goal: "g",
      status: "failed",
      kind: "thread",
    };
    render(
      <ThreadOutcome
        session={failedThread}
        messages={[]}
        running={false}
        busy={false}
        settled={false}
        failureHeadline="Provider error"
        labels={labels}
        onRetry={onRetry}
      />,
    );

    // Must disclose that retry continues with current settings (not inheriting original limits).
    expect(screen.getByText(/current conversation run settings/i)).toBeInTheDocument();
    // Must not auto-start without explicit user click.
    expect(onRetry).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.retry }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});
