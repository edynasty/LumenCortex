/*
 * What the foot of a transcript says about the run's final answer (CP-F01, INN-06). Core writes
 * `session.final` only when a run completes, from the run's last reply; a later run that fails, is
 * cancelled or is still going leaves the earlier text in place. So the transcript itself decides:
 *
 * - none:  no final answer, a run in progress, or a run that did not complete (its final answer is
 *          an earlier run's, and the failure block or Retry says how this one ended);
 * - tail:  the final answer is a reply already on screen; it is not printed again, a one-line
 *          delivery tail carries the actions instead;
 * - block: the final answer is not among the replies on screen (a summary of its own, or a reply
 *          outside the loaded window), so it is shown once.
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
function replyText(message: Message): string {
  if (message.role !== "assistant") return "";
  const content = messagePayload(message.json).content;
  return typeof content === "string" ? normal(content) : "";
}

export function threadOutcome(session: Pick<Session, "status" | "final">, messages: readonly Message[], running: boolean): ThreadOutcomeView {
  const final = normal(session.final ?? "");
  if (!final || running || session.status !== "completed") return { kind: "none" };
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    if (replyText(messages[index]) === final) return { kind: "tail", copy: session.final ?? "" };
  }
  return { kind: "block", text: session.final ?? "" };
}
