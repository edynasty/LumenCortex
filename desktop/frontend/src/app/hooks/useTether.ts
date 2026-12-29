/*
 * Resolves the IDE's tether (docs/desktop-2.0/module-3-ide/DESIGN.md §4.4): the session it follows or
 * is pinned to becomes a checkout through the Host's worktree inspection. It never polls. It runs
 * when the intent changes, when a project is loaded, and when the window regains focus
 * (a branch may have been switched outside). A failed read leaves the checkout in front as it is and
 * says why; the screen never names one checkout while the IDE works on another.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { sessionUI } from "../../lib/session-ui";
import type { CheckoutSegmentProps } from "../../components/ide/CheckoutSegment";
import type { Session } from "../../types";
import { inspectedCheckout } from "../../lib/checkout-identity";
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
export async function readSessionCheckout(sessionId: string, unavailable: string): Promise<Checkout> {
  const inspection = await bridge.inspectSessionWorktree(sessionId);
  if (inspection.runtimeKind === "local" && !inspection.incomplete) return PROJECT_CHECKOUT;
  const checkout = await inspectedCheckout(inspection);
  if (checkout.role !== "owner" || !checkout.checkoutIdentity) throw new Error(unavailable);
  return { key: checkout.checkoutIdentity, session: checkout.sessionId, branch: checkout.branch ?? "" };
}

export type TetherResolution = {
  /** Why the intent's checkout could not be read; "" when the checkout in front is the intent's. */
  error: string;
  /** Reads the intent again (the Explorer's Retry). */
  retry: () => void;
};

export function useTether(workspace: string, intent: string, unavailable: string): TetherResolution {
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
      const checkout = await readSessionCheckout(wanted, unavailable);
      if (request !== latest.current) return;
      workbench.dispatch({ type: "ideCheckout", checkout });
      setError("");
    } catch (err) {
      if (request !== latest.current) return;
      setError(err instanceof Error ? err.message : String(err));
    }
  }, [unavailable]);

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
  place: CheckoutSegmentProps["place"],
  ide: { checkout: Checkout; tether: { error: string }; pin: (pinned: string | null) => void },
  state: WorkbenchState,
  sessions: readonly Session[],
): CheckoutSegmentProps {
  return {
    place,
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
      return { session, checkout: await readSessionCheckout(session, "") };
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
