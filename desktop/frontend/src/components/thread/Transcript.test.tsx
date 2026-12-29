import { StrictMode } from "react";
import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { threadWorkspaceLabels } from "../../app/presentation-model";
import { useFollowReply } from "../../app/hooks/useLiveReply";
import { copy } from "../../lib/i18n/app-copy";
import type { Message, ReplyNotice } from "../../types";
import { groupEntries } from "./thread-entries";
import { Transcript } from "./Transcript";

const wire = vi.hoisted(() => ({ send: (_notice: unknown) => {} }));
vi.mock("../../lib/bridge", () => ({
  bridge: { watchReplies: async () => undefined },
  onReply: (callback: (notice: unknown) => void) => { wire.send = callback; return () => undefined; },
}));

const labels = threadWorkspaceLabels(copy.en);
const question: Message = { sessionId: "s", seq: 0, role: "user", json: { content: "Why?" } };
const answer: Message = { sessionId: "s", seq: 1, role: "assistant", json: { content: "Because it does." } };
const loadRows = vi.fn();
const send = (notice: Omit<ReplyNotice, "sessionId">) => act(async () => wire.send({ sessionId: "s", ...notice }));

function Thread({ messages }: { messages: Message[] }) {
  useFollowReply({ sessionId: "s", generation: 1, running: true, loadedThrough: messages.at(-1)?.seq ?? -1, loadRows });
  return <Transcript sessionId="s" messages={messages} entries={groupEntries(messages, true)} settledThrough={0} historical={false} labels={labels} />;
}
const drawn = () => screen.getAllByLabelText(labels.roleAssistant);

beforeEach(() => { loadRows.mockClear(); });
afterEach(() => { vi.useRealTimers(); });

it("hands a stored answer over to its row in place: one element, never two and never none", async () => {
  const view = render(<Thread messages={[question]} />);
  await send({ kind: "open" });
  await send({ kind: "append", attempt: 1, text: "Because it does." });
  const [live] = drawn();
  await send({ kind: "stored", attempt: 1, seq: 1 });
  expect(loadRows).toHaveBeenCalled();
  expect(drawn()).toEqual([live]);
  view.rerender(<Thread messages={[question, answer]} />);
  expect(drawn()).toEqual([live]);
  expect(live).toHaveTextContent("Because it does.");
  expect(live).not.toHaveAttribute("aria-busy");
});

it("draws the answer once when its row is loaded before the stream says that it is stored", async () => {
  const view = render(<Thread messages={[question]} />);
  await send({ kind: "open" });
  await send({ kind: "append", attempt: 1, text: "Because it" });
  const [live] = drawn();
  view.rerender(<Thread messages={[question, answer]} />);
  expect(drawn()).toEqual([live]);
  await send({ kind: "stored", attempt: 1, seq: 1 });
  expect(drawn()).toEqual([live]);
});

it("fades a withdrawn answer out before it is gone, also when React renders twice", async () => {
  vi.useFakeTimers();
  render(<StrictMode><Thread messages={[question]} /></StrictMode>);
  await send({ kind: "open" });
  await send({ kind: "append", attempt: 1, text: "Wrong" });
  const [live] = drawn();
  await send({ kind: "reset", attempt: 1 });
  expect(drawn()).toEqual([live]);
  await act(async () => { await vi.advanceTimersByTimeAsync(400); });
  expect(screen.queryByLabelText(labels.roleAssistant)).toBeNull();
});
