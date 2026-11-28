/*
 * Program debugging's pure rules (module-4-debug DESIGN §3): which conversation hosts the IDE's
 * debugging, where a frame's file is in the checkout, how the argument line splits, which states of
 * Core's debug session still take commands, and what a saved breakpoint's mark says.
 */
import type { SavedBreakpoint } from "../../../lib/program-breakpoints";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import type { Checkout } from "../../../workbench/store/types";
import type { BreakpointAnswer } from "./useProgramDebug";

/**
 * Core's default debug-session limit (internal/debugger Options.MaxSessions). Core counts every
 * conversation's sessions in the project's engine; the view sees only the host's, so reaching it here
 * means the limit is reached, and sessions elsewhere are Core's refusal to say (DESIGN §3.4).
 */
export const MAX_DEBUG_SESSIONS = 4;

/**
 * The conversation program debugging hangs under (DESIGN §3.2, LC-D19): a worktree checkout's own
 * session; for the project checkout, the Agent panel's conversation when it runs there too.
 */
export type DebugHost =
  | { kind: "session"; sessionId: string }
  | { kind: "none"; reason: "noConversation" | "otherCheckout" | "unknown" };

/** `runtimeKind` is the panel conversation's checkout kind, "" when the conversation is not known. */
export function debugHost(checkout: Checkout, chatActive: string, runtimeKind: string): DebugHost {
  if (checkout.key !== "") return checkout.session ? { kind: "session", sessionId: checkout.session } : { kind: "none", reason: "unknown" };
  if (!chatActive) return { kind: "none", reason: "noConversation" };
  if (runtimeKind === "local") return { kind: "session", sessionId: chatActive };
  return { kind: "none", reason: runtimeKind ? "otherCheckout" : "unknown" };
}

/** The absolute directory of the checkout: a worktree's path, else the project's. */
export function checkoutRoot(workspace: string, checkout: Checkout): string {
  return checkout.key || workspace;
}

/**
 * A frame's file as a checkout-relative path, or null when it is outside the checkout or not a file.
 * macOS reports a temporary directory as /var or /private/var, so either spelling matches.
 */
export function inCheckout(root: string, path: string | undefined): string | null {
  if (!root || !path || !path.startsWith("/")) return null;
  const spellings = (value: string) => {
    const trimmed = value.replace(/\/+$/, "");
    return trimmed.startsWith("/private/") ? [trimmed, trimmed.slice("/private".length)] : [trimmed, `/private${trimmed}`];
  };
  for (const base of spellings(root)) {
    if (path.startsWith(`${base}/`)) {
      const rel = path.slice(base.length + 1);
      if (rel && !rel.split("/").some((part) => part === "" || part === "." || part === "..")) return rel;
    }
  }
  return null;
}

/**
 * The program's arguments as a shell would split the line: blanks separate, '…' is literal, "…"
 * keeps \" \\ \$ \` escapes, and a backslash outside quotes takes the next character. Null when a
 * quote is left open.
 */
export function splitArgs(line: string): string[] | null {
  const args: string[] = [];
  let current = "";
  let started = false;
  let quote: "'" | "\"" | null = null;
  for (let index = 0; index < line.length; index++) {
    const char = line[index];
    if (quote === "'") {
      if (char === "'") quote = null;
      else current += char;
    } else if (quote === "\"") {
      if (char === "\"") quote = null;
      else if (char === "\\" && index + 1 < line.length && "\"\\$`".includes(line[index + 1])) current += line[++index];
      else current += char;
    } else if (char === "'" || char === "\"") {
      quote = char;
      started = true;
    } else if (char === "\\" && index + 1 < line.length) {
      current += line[++index];
      started = true;
    } else if (/\s/.test(char)) {
      if (started) args.push(current);
      current = "";
      started = false;
    } else {
      current += char;
      started = true;
    }
  }
  if (quote) return null;
  if (started) args.push(current);
  return args;
}

/** States after which Core takes no more commands for the session (DESIGN §3.7–§3.8). */
const GONE = new Set(["terminated", "stopping", "closed", "lost", "cleanup_failed"]);

export function isGone(session: Pick<ProgramDebugSession, "state">): boolean {
  return GONE.has(session.state);
}

/** Lost or failed cleanup: the session broke rather than ended (DESIGN §3.8). */
export function isBroken(session: Pick<ProgramDebugSession, "state">): boolean {
  return session.state === "lost" || session.state === "cleanup_failed";
}

/**
 * A saved breakpoint against the adapter's answers for its file (DESIGN §3.9). Without a live session
 * there is nothing to verify it against ("set"); a line not answered yet stays "set" rather than
 * flashing hollow for the moment the request takes. `boundLine` is where the adapter put it when that
 * is another line; `message` is the adapter's note, or the error sending the file met.
 */
export type BreakpointStatus = {
  state: "set" | "verified" | "unverified" | "disabled";
  boundLine?: number;
  message?: string;
};

export function breakpointStatus(
  point: SavedBreakpoint,
  answers: readonly BreakpointAnswer[] | { error: string } | undefined,
): BreakpointStatus {
  if (!point.enabled) return { state: "disabled" };
  if (!answers) return { state: "set" };
  if ("error" in answers) return { state: "unverified", message: answers.error };
  const answer = answers.find((item) => item.asked === point.line);
  if (!answer) return { state: "set" };
  if (!answer.verified) return { state: "unverified", ...(answer.message ? { message: answer.message } : {}) };
  return answer.line !== point.line ? { state: "verified", boundLine: answer.line } : { state: "verified" };
}
