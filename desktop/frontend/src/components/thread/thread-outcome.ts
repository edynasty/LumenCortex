/*
 * What the foot of a transcript says about the run's final answer (CP-F01, INN-06).
 *
 * Core's contract (Core 6180347, internal/agent/loop.go `finish`, internal/session/start.go): every
 * Start or Continue clears `final` and sets the session running; a run that completes writes `final`
 * from the content of its closing assistant message, which it appended before finishing and after
 * which nothing is appended. Messages carry no run id, so the run is identified by position: with
 * the latest window loaded, the completed run's closing reply is the transcript's last message.
 *
 * - none:  no final answer; a run in progress or one that did not complete (a `final` seen then is
 *          stale state, not this run's); or a window of older history, where the latest run is not
 *          on screen and an answer printed under old messages would read as theirs;
 * - tail:  the transcript's last message is an assistant reply with exactly the final text: it is
 *          the answer, already on screen; a one-line delivery tail carries the actions instead;
 * - block: anything else (the closing reply not loaded yet, or a final text that differs from it),
 *          so the answer is shown once. An equal text earlier in the transcript is another run's
 *          reply and never stands in for this run's.
 */
import type { Message, Session } from "../../types";
import { messagePayload } from "./thread-entries";

export type ThreadOutcomeView =
  | { kind: "none" }
  /** `copy` is the final answer the tail's Copy hands out. */
  | { kind: "tail"; copy: string }
  | { kind: "block"; text: string };

function normal(text: string): string {
  return text.replace(/\r\n?/g, "\n").trim();
}

/** The text of an assistant reply; tool-call turns without text say nothing. */
function replyText(message: Message | undefined): string {
  if (!message || message.role !== "assistant") return "";
  const content = messagePayload(message.json).content;
  return typeof content === "string" ? normal(content) : "";
}

export function threadOutcome(
  session: Pick<Session, "status" | "final">,
  messages: readonly Message[],
  running: boolean,
  historical = false,
): ThreadOutcomeView {
  const final = normal(session.final ?? "");
  if (!final || running || session.status !== "completed" || historical) return { kind: "none" };
  if (replyText(messages.at(-1)) === final) return { kind: "tail", copy: session.final ?? "" };
  return { kind: "block", text: session.final ?? "" };
}
