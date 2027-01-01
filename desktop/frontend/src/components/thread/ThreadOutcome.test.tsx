import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { threadWorkspaceLabels } from "../../app/presentation-model";
import { copy } from "../../lib/i18n/app-copy";
import { kindLabel, sessionCause } from "../../lib/session-status";
import type { Message, Session } from "../../types";
import { threadOutcome } from "./thread-outcome";
import { ThreadOutcome } from "./ThreadOutcome";

const labels = threadWorkspaceLabels(copy.en);
const REPLY = "Done.\n\n```go\nfunc a() {}\n```\n\n```ts\nconst b = 1;\n```";

const user = (seq: number, content: string): Message => ({ sessionId: "s", seq, role: "user", json: { content } });
const reply = (seq: number, content: string): Message => ({ sessionId: "s", seq, role: "assistant", json: { content } });
const toolCall = (seq: number): Message => ({ sessionId: "s", seq, role: "assistant", json: { tool_calls: [{ id: "c" }] } });
const session = (overrides: Partial<Session> = {}): Session => ({
  id: "s", createdAt: "", updatedAt: "", goal: "g", status: "completed", final: REPLY, ...overrides,
});

describe("threadOutcome (CP-F01)", () => {
  it("does not print a final answer that is the reply on screen, whitespace and line endings aside", () => {
    const messages = [user(1, "go"), toolCall(2), reply(3, `\n${REPLY.replace(/\n/g, "\r\n")}  `)];
    expect(threadOutcome(session(), messages, false)).toEqual({ kind: "tail", copy: REPLY });
  });

  it("does not replay an earlier run's answer once a later run is going, failed or was cancelled", () => {
    const messages = [user(1, "first"), reply(2, REPLY), user(3, "second"), reply(4, "Partial work")];
    expect(threadOutcome(session({ status: "running" }), messages, true)).toEqual({ kind: "none" });
    expect(threadOutcome(session({ status: "failed" }), messages, false)).toEqual({ kind: "none" });
    expect(threadOutcome(session({ status: "cancelled" }), messages, false)).toEqual({ kind: "none" });
    expect(threadOutcome(session({ status: "interrupted" }), messages, false)).toEqual({ kind: "none" });
  });

  it("shows the answer once when no reply on screen carries it: a summary of its own, or outside the loaded window", () => {
    expect(threadOutcome(session({ final: "Summary: two files changed." }), [user(1, "go"), reply(2, REPLY)], false))
      .toEqual({ kind: "block", text: "Summary: two files changed." });
    expect(threadOutcome(session(), [user(1, "earlier"), reply(2, "earlier reply")], false)).toEqual({ kind: "block", text: REPLY });
  });

  it("says nothing without a final answer", () => {
    expect(threadOutcome(session({ final: undefined }), [reply(1, "x")], false)).toEqual({ kind: "none" });
    expect(threadOutcome(session({ final: "  " }), [reply(1, "x")], false)).toEqual({ kind: "none" });
  });
});

describe("ThreadOutcome (INN-06)", () => {
  const base = { running: false, busy: false, settled: true, failureHeadline: "", labels, onRetry: vi.fn() };

  it("renders a one-line delivery tail instead of a second copy of the reply and its code blocks", async () => {
    const onOpenChanges = vi.fn();
    const onOpenInIde = vi.fn();
    const onOpenChecks = vi.fn();
    const { container } = render(
      <ThreadOutcome {...base} session={session()} messages={[user(1, "go"), reply(2, REPLY)]} checks={{ satisfied: 2, required: 3 }}
        onOpenChanges={onOpenChanges} onOpenInIde={onOpenInIde} onOpenChecks={onOpenChecks} />,
    );
    expect(container.querySelector(".result-block")).toBeNull();
    expect(container.querySelector("pre, code")).toBeNull();
    const tail = screen.getByRole("group", { name: "Run completed" });
    expect(tail).toHaveTextContent("Checks 2/3");
    await userEvent.click(screen.getByRole("button", { name: /Changes and delivery checklist/ }));
    await userEvent.click(screen.getByRole("button", { name: /Review in IDE/ }));
    await userEvent.click(screen.getByRole("button", { name: /Checks 2\/3/ }));
    expect([onOpenChanges, onOpenInIde, onOpenChecks].map((spy) => spy.mock.calls.length)).toEqual([1, 1, 1]);
    expect(screen.getByRole("button", { name: "Copy final answer" })).toBeInTheDocument();
  });

  it("prints the answer once, with the same actions, when it is not on screen", () => {
    const { container } = render(
      <ThreadOutcome {...base} session={session({ final: "Summary: two files changed." })} messages={[reply(1, REPLY)]} onOpenChanges={vi.fn()} />,
    );
    expect(container.querySelectorAll(".result-block")).toHaveLength(1);
    expect(screen.getByText("Summary: two files changed.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Changes and delivery checklist/ })).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Run completed" })).toBeNull();
  });

  it("puts review readiness with the last reply's actions and never below older history", () => {
    const props = { ...base, settled: false, session: session(), messages: [reply(1, REPLY)], reviewLabel: copy.en.taskReadyForReview };
    const { rerender } = render(<ThreadOutcome {...props} />);
    expect(screen.getByRole("group", { name: labels.outcomeDone })).toHaveTextContent(copy.en.taskReadyForReview);
    rerender(<ThreadOutcome {...props} historical />);
    expect(screen.queryByText(copy.en.taskReadyForReview)).toBeNull();
  });

  it.each(["zh-CN", "en"] as const)("shows the step limit cause and interruption guidance in %s", (locale) => {
    const words = copy[locale];
    const stopped = session({ status: "interrupted", cause: { kind: "max_steps" } });
    const headline = kindLabel(words, sessionCause(stopped)?.kind ?? "");
    render(<ThreadOutcome {...base} labels={threadWorkspaceLabels(words)} session={stopped} messages={[]} failureHeadline={headline} />);
    expect(screen.getByRole("heading", { name: words.kindMaxSteps })).toBeInTheDocument();
    expect(screen.getByText(words.signalInterrupted)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: words.retry })).toBeEnabled();
  });

  it("keeps the interruption explanation without a cause and offers no native retry for external sessions", () => {
    render(<ThreadOutcome {...base} session={session({ status: "interrupted", harness: "external" })} messages={[]} />);
    expect(screen.getByRole("heading", { name: labels.signalInterrupted })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.retry })).toBeNull();
  });

  it("keeps the failure block and shows no earlier answer after a failed follow-up", () => {
    const { container } = render(
      <ThreadOutcome {...base} failureHeadline="Provider error" session={session({ status: "failed" })}
        messages={[user(1, "first"), reply(2, REPLY), user(3, "second")]} />,
    );
    expect(container.querySelector(".failure-block")).not.toBeNull();
    expect(container.querySelector(".result-block, .delivery-tail")).toBeNull();
  });

  // HB-D08: Core refuses a plain Start of a child (HB-RC3-05); the page offers no Retry that it would refuse.
  it.each([
    ["failed", { parentSessionId: "root" }],
    ["interrupted", { parentSessionId: "root" }],
    ["failed", { kind: "child" }],
  ] as const)("offers no Retry for a %s child, and says where it is started again", (status, identity) => {
    const onRetry = vi.fn();
    render(<ThreadOutcome {...base} onRetry={onRetry} failureHeadline="x" session={session({ status, ...identity })} messages={[]} />);
    expect(screen.queryByRole("button", { name: labels.retry })).toBeNull();
    expect(screen.getByText(labels.childRestartHint)).toBeInTheDocument();
  });

  it.each(["failed", "interrupted"])("keeps Retry for a %s top-level thread", (status) => {
    render(<ThreadOutcome {...base} failureHeadline="x" session={session({ status, kind: "thread" })} messages={[]} />);
    expect(screen.getByRole("button", { name: labels.retry })).toBeInTheDocument();
  });
});
