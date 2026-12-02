/*
 * CP-F01 behaviour at the transcript level: the replies as MessageItem draws them, then the foot
 * ThreadOutcome adds, counted by what a reader sees. Only props every ThreadOutcome since 1.x takes
 * are relied on (plus `messages` / `historical`, ignored by versions without them), so the same file
 * runs against earlier implementations as a behaviour red.
 */
import { render } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { threadWorkspaceLabels } from "../../app/presentation-model";
import { copy } from "../../lib/i18n/app-copy";
import type { Message, Session } from "../../types";
import { MessageItem } from "./MessageItem";
import { ThreadOutcome } from "./ThreadOutcome";

const labels = threadWorkspaceLabels(copy.en, "");
const FIRST = "First run answer ALPHA-7.\n\n```go\nfunc alpha() {}\n```";
const SECOND = "Second run answer BRAVO-9.";

const user = (seq: number, content: string): Message => ({ sessionId: "s", seq, role: "user", json: { content } });
const reply = (seq: number, content: string): Message => ({ sessionId: "s", seq, role: "assistant", json: { content } });
const toolCall = (seq: number): Message => ({ sessionId: "s", seq, role: "assistant", json: { tool_calls: [{ id: `c${seq}` }] } });
const session = (overrides: Partial<Session>): Session => ({ id: "s", createdAt: "", updatedAt: "", goal: "g", status: "completed", ...overrides });

function transcript(state: Partial<Session>, messages: Message[], options: { running?: boolean; historical?: boolean } = {}) {
  const props = {
    session: session(state), messages, historical: options.historical ?? false, running: options.running ?? false,
    busy: false, settled: true, failureHeadline: "", labels, onRetry: vi.fn(),
  };
  return render(
    <div>
      {messages.map((message) => <MessageItem key={message.seq} message={message} labels={labels} />)}
      <ThreadOutcome {...props} />
    </div>,
  ).container;
}

const count = (container: HTMLElement, marker: string) => (container.textContent ?? "").split(marker).length - 1;

describe("final answer in the transcript (CP-F01 behaviour)", () => {
  it("prints a completed run's answer once, with its code block once", () => {
    const view = transcript({ final: FIRST }, [user(1, "go"), toolCall(2), reply(3, FIRST)]);
    expect(count(view, "ALPHA-7")).toBe(1);
    expect(view.querySelectorAll("pre")).toHaveLength(1);
    expect(view.querySelector(".result-block")).toBeNull();
  });

  it("keeps the earlier run's reply in history and prints the later run's answer once", () => {
    const view = transcript({ final: SECOND }, [user(1, "first"), reply(2, FIRST), user(3, "second"), reply(4, SECOND)]);
    expect(count(view, "ALPHA-7")).toBe(1);
    expect(count(view, "BRAVO-9")).toBe(1);
  });

  it("does not replay the earlier run's answer while a new run is going, with a stale final still in state", () => {
    const view = transcript({ status: "running", final: FIRST }, [user(1, "first"), reply(2, FIRST), user(3, "second")], { running: true });
    expect(count(view, "ALPHA-7")).toBe(1);
    expect(view.querySelector(".result-block, .delivery-tail")).toBeNull();
  });

  it("does not let an equal reply from an earlier run stand in for this run's answer that is not loaded yet", () => {
    // Run 2 completed with the same text as run 1; its closing reply has not reached this window yet.
    const view = transcript({ final: FIRST }, [user(1, "first"), reply(2, FIRST), user(3, "again"), toolCall(4)]);
    expect(view.querySelectorAll(".result-block")).toHaveLength(1);
    expect(count(view, "ALPHA-7")).toBe(2); // run 1's reply in history, run 2's answer once
  });

  it("prints no answer under a window of older history", () => {
    const view = transcript({ final: SECOND }, [user(1, "first"), reply(2, FIRST)], { historical: true });
    expect(count(view, "BRAVO-9")).toBe(0);
    expect(count(view, "ALPHA-7")).toBe(1);
  });
});
