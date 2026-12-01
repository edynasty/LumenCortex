/*
 * Resolves the IDE's tether (docs/desktop-2.0/module-3-ide/DESIGN.md §4.4): the session it follows or
 * is pinned to becomes a checkout through one GetSessionRuntime read, a local SQLite read that never
 * polls. It runs when the intent changes, when a project is loaded, and when the window regains focus
 * (a branch may have been switched outside). A failed read leaves the checkout in front as it is and
 * says why; the screen never names one checkout while the IDE works on another.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { sessionUI } from "../../lib/session-ui";
import type { CheckoutSegmentProps } from "../../components/ide/CheckoutSegment";
import type { Session, SessionRuntime } from "../../types";
import { activeTab } from "../../workbench/store/reducer";
import { workbench } from "../../workbench/store/store";
import { PROJECT_CHECKOUT, type Checkout, type Tether, type WorkbenchState } from "../../workbench/store/types";

/** Most open sessions the checkout menu reads. */
export const CHOICES_MAX = 16;

export function tetherIntent(tether: Tether): string {
  return tether.pinned ?? tether.followed;
}

/**
 * A session's checkout: its worktree, or the project checkout for a local session. A borrower reaches
 * the worktree through its owner, so Core never refuses a Git write as a borrower's.
 */
export function checkoutOf(sessionId: string, runtime: SessionRuntime): Checkout {
  if (runtime.kind === "worktree" && runtime.path) return { key: runtime.path, session: runtime.owner || sessionId, branch: runtime.branch ?? "" };
  return { ...PROJECT_CHECKOUT };
}

export type TetherResolution = {
  /** Why the intent's checkout could not be read; "" when the checkout in front is the intent's. */
  error: string;
  /** Reads the intent again (the Explorer's Retry). */
  retry: () => void;
};

export function useTether(workspace: string, intent: string): TetherResolution {
  const [error, setError] = useState("");
  // An answer for an earlier intent or project, or older than the newest request, is dropped.
  const latest = useRef(0);

  const resolve = useCallback(async () => {
    const request = ++latest.current;
    // The store's intent, not the render's: a project loaded in this commit is already in the store.
    const wanted = tetherIntent(workbench.getState().ide.tether);
    if (wanted === "") {
      setError("");
      workbench.dispatch({ type: "ideCheckout", checkout: PROJECT_CHECKOUT });
      return;
    }
    try {
      const runtime = await bridge.sessionRuntime(wanted);
      if (request !== latest.current) return;
      workbench.dispatch({ type: "ideCheckout", checkout: checkoutOf(wanted, runtime) });
      setError("");
    } catch (err) {
      if (request !== latest.current) return;
      setError(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    if (!workspace) {
      latest.current += 1;
      setError("");
      return;
    }
    void resolve();
  }, [workspace, intent, resolve]);

  useEffect(() => {
    if (!workspace) return;
    const onFocus = () => void resolve();
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [workspace, resolve]);

  return { error, retry: () => void resolve() };
}

/**
 * The sessions the checkout menu offers, each once: the Agents session tabs (in tab order), then the
 * Agent panel's conversations, the one in front first; at most CHOICES_MAX.
 */
export function openSessions(state: WorkbenchState): string[] {
  const front = activeTab(state.agents).ref;
  const ids = [
    ...(front.kind === "session" ? [front.key] : []),
    ...(state.ide.chat.active ? [state.ide.chat.active] : []),
    ...state.agents.tabs.flatMap((tab) => (tab.ref.kind === "session" ? [tab.ref.key] : [])),
    ...state.ide.chat.sessions,
  ];
  return [...new Set(ids)].slice(0, CHOICES_MAX);
}

/**
 * The IDE's checkout as the command center and the status bar show it, with the menu's choices: the
 * open sessions, named by their titles (module-3-ide §4.7).
 */
export function checkoutSegmentProps(
  workspace: string,
  ide: { checkout: Checkout; tether: { error: string }; pin: (pinned: string | null) => void },
  state: WorkbenchState,
  sessions: readonly Session[],
): CheckoutSegmentProps {
  return {
    workspace,
    checkout: ide.checkout,
    tether: state.ide.tether,
    error: ide.tether.error,
    sessionIds: openSessions(state),
    sessionTitle: (sessionId) => {
      const session = sessions.find((candidate) => candidate.id === sessionId);
      return session ? sessionUI(session).title : sessionId.slice(0, 8);
    },
    onPin: ide.pin,
  };
}

/** One worktree the menu offers: pinning `session` brings `checkout` to the front. */
export type CheckoutChoice = { session: string; checkout: Checkout };

/**
 * The distinct worktrees of `sessions`, read once each when the menu opens. A session whose read fails,
 * or that works in the project checkout, is not listed (the project checkout always is).
 */
export async function loadCheckoutChoices(sessions: string[]): Promise<CheckoutChoice[]> {
  const read = await Promise.all(sessions.map(async (session) => {
    try {
      return { session, checkout: checkoutOf(session, await bridge.sessionRuntime(session)) };
    } catch {
      return null;
    }
  }));
  const choices: CheckoutChoice[] = [];
  for (const choice of read) {
    if (choice && choice.checkout.key !== "" && !choices.some((each) => each.checkout.key === choice.checkout.key)) choices.push(choice);
  }
  return choices;
}
