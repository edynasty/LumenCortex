/*
 * Agents -> IDE (CP-F09, INN-02): open a session's checkout in the IDE, and a file of it at a line,
 * from wherever the Agents workspace names one (the delivery tail's Review in IDE, a quote chip, a
 * context source). The Agents tab and its run are left as they are; only the IDE moves.
 *
 *  - The checkout is Core's answer for the session (GetSessionRuntime), or, for a quote, the checkout
 *    key it was read in, matched against the checkouts of the open sessions. Names never decide.
 *  - The file is read through that checkout's Core call first: a path Core does not read there (not
 *    found, protected, not a regular file, a missing worktree) is reported and nothing opens. A quote
 *    whose file revision has moved opens the file without moving to the quoted lines, and says so.
 *  - A user pin on another checkout is not overridden silently: the switch is asked first, naming both.
 *    While the IDE follows the thread in front no pin is set for that thread's own checkout.
 *  - Another checkout's editors only come forward once the tether has resolved to it (ideCheckout), so
 *    the file opens among that checkout's editors, never into the one being put away.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { checkoutEndpoint, checkoutName } from "../../components/ide/checkout-endpoint";
import type { FileReadProblem } from "../../types";
import { fileRef, linePosition } from "../../workbench/ide/resources";
import { workbench } from "../../workbench/store/store";
import { PROJECT_CHECKOUT, type Checkout } from "../../workbench/store/types";
import type { AppNotice } from "../NoticeToast";
import { showIde } from "./useIdeController";
import { readSessionCheckout, loadCheckoutChoices, openSessions } from "./useTether";

export type IdeTarget = {
  /** The session whose checkout holds it: its worktree, else the project checkout. */
  session?: string;
  /** The checkout's identity, when only that is known (a quote's): "" = the project checkout. */
  checkoutKey?: string;
  /** Checkout-relative path; without one the checkout alone comes forward. */
  path?: string;
  /** 1-based line to reveal. */
  line?: number;
  /** The file revision the caller showed; a different one on disk opens the file without the line. */
  revision?: string;
};

/** A switch away from the user's pin, waiting for the answer. */
export type IdeSwitchAsk = { from: string; to: string; confirm: () => void };

export type NavigateLabels = Pick<
  AppCopy,
  | "scmCheckout" | "worktreeRuntime" | "ideNavNoCheckout" | "ideNavUnreadable" | "ideNavChanged" | "ideNavFailed"
  | "ideFileNotFound" | "ideFileTooLarge" | "ideFileNotRegular" | "ideFileRefused"
  | "ideFileWorktreeMissing" | "ideFileWorktreeNotReady" | "ideFileWorktreeUnavailable"
>;

export function problemText(problem: FileReadProblem, labels: NavigateLabels): string {
  switch (problem) {
    case "not_found": return labels.ideFileNotFound;
    case "too_large": return labels.ideFileTooLarge;
    case "not_regular": return labels.ideFileNotRegular;
    case "refused": return labels.ideFileRefused;
    case "worktree_missing": return labels.ideFileWorktreeMissing;
    case "worktree_not_ready": return labels.ideFileWorktreeNotReady;
    case "worktree_unavailable": return labels.ideFileWorktreeUnavailable;
    default: return String(problem);
  }
}

/** The pin that brings `checkout` forward: "" for the project checkout, else the session it is reached through. */
export function pinFor(checkout: Checkout): string {
  return checkout.key === "" ? "" : checkout.session;
}

type Pending = { key: string; path?: string; line?: number };

type Input = {
  workspace: string;
  /** The IDE's checkout in front (Core's answer) and the tether's last error. */
  checkout: Checkout;
  tetherError: string;
  labels: NavigateLabels;
  onError: (message: string) => void;
  onNotice: (notice: AppNotice) => void;
};

export function useIdeNavigate({ workspace, checkout, tetherError, labels, onError, onNotice }: Input) {
  const [ask, setAsk] = useState<IdeSwitchAsk | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const request = useRef(0);
  const current = useRef(checkout);
  current.current = checkout;

  // A project change drops whatever was on its way to the previous one.
  useEffect(() => {
    request.current += 1;
    setPending(null);
    setAsk(null);
  }, [workspace]);

  const open = useCallback((path: string | undefined, line?: number) => {
    showIde();
    if (path) workbench.dispatch({ type: "ideOpen", ref: fileRef(path), preview: false, position: linePosition(line) });
  }, []);

  // The tether has brought the target forward: its file opens among its own editors.
  useEffect(() => {
    if (!pending || checkout.key !== pending.key || workbench.project() !== workspace) return;
    setPending(null);
    open(pending.path, pending.line);
  }, [pending, checkout.key, workspace, open]);

  // The tether could not read the target's checkout: nothing opens, and the IDE says why.
  useEffect(() => {
    if (pending && tetherError) setPending(null);
  }, [pending, tetherError]);

  const resolve = useCallback(async (target: IdeTarget): Promise<Checkout | null> => {
    if (target.session) return readSessionCheckout(target.session, labels.ideNavNoCheckout);
    const key = target.checkoutKey ?? "";
    if (key === "") return { ...PROJECT_CHECKOUT };
    if (current.current.key === key) return current.current;
    const choices = await loadCheckoutChoices(openSessions(workbench.getState()));
    return choices.find((choice) => choice.checkout.key === key)?.checkout ?? null;
  }, [labels.ideNavNoCheckout]);

  const navigate = useCallback(async (target: IdeTarget) => {
    const mine = ++request.current;
    let to: Checkout | null;
    try {
      to = await resolve(target);
    } catch (err) {
      if (mine === request.current) onError(fill(labels.ideNavFailed, { error: err instanceof Error ? err.message : String(err) }));
      return;
    }
    if (mine !== request.current) return;
    if (!to) {
      onError(labels.ideNavNoCheckout);
      return;
    }
    let line = target.line;
    if (target.path) {
      try {
        const read = await checkoutEndpoint(to).readFile(target.path);
        if (mine !== request.current) return;
        if (!read.file) {
          onError(fill(labels.ideNavUnreadable, { path: target.path, reason: read.problem ? problemText(read.problem, labels) : "—" }));
          return;
        }
        if (target.revision && read.file.revision !== target.revision) {
          line = undefined;
          onNotice({ text: fill(labels.ideNavChanged, { path: target.path }) });
        }
      } catch (err) {
        if (mine === request.current) onError(fill(labels.ideNavUnreadable, { path: target.path, reason: err instanceof Error ? err.message : String(err) }));
        return;
      }
    }
    const destination = to;
    if (workbench.project() === workspace && current.current.key === destination.key) {
      setPending(null);
      open(target.path, line);
      return;
    }
    const pin = pinFor(destination);
    const { tether } = workbench.getState().ide;
    const go = () => {
      setAsk(null);
      // A confirmation runs later, on a click (DT07-AUDIT-O01): a newer navigation or another project
      // since the ask makes it stale, and the tether is read as it is now, not as it was when asked.
      if (mine !== request.current || workbench.project() !== workspace) return;
      setPending({ key: destination.key, path: target.path, line });
      showIde();
      // Following the thread whose checkout this is already brings it forward; anything else is pinned.
      const now = workbench.getState().ide.tether;
      if (now.pinned !== null || now.followed !== pin) workbench.dispatch({ type: "ideTether", pinned: pin });
    };
    if (tether.pinned !== null && tether.pinned !== pin) {
      setAsk({ from: checkoutName(current.current, labels), to: checkoutName(destination, labels), confirm: go });
      return;
    }
    go();
  }, [resolve, open, workspace, labels, onError, onNotice]);

  return { navigate, ask, cancelAsk: () => setAsk(null) };
}
