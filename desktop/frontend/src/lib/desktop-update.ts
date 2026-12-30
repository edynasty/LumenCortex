import { createContext, useContext, useEffect, useRef, useState } from "react";
import type { UpdateAction, UpdateState } from "../types";
import { bridge, hasDesktopUpdater, onDesktopUpdate } from "./bridge";

type View = {
  state?: UpdateState;
  failure?: string;
  checkingActivity?: boolean;
};

// Commands, the initial read and the live stream can finish in any order. Never merge
// snapshots: a new one may deliberately omit old progress, notes or confirmation.
function receive(view: View, state: UpdateState): View {
  if (view.state && view.state.revision >= state.revision) return view;
  return { state, checkingActivity: view.checkingActivity && state.phase === "ready" && !state.needsConfirmation };
}

export type UpdateController = View & { busy: boolean; send: (action: UpdateAction) => Promise<void> };

export function useUpdateController(): UpdateController | null {
  const [enabled] = useState(hasDesktopUpdater);
  const [view, setView] = useState<View>({});
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);

  useEffect(() => {
    if (!enabled) return;
    let live = true;
    const accept = (state: UpdateState) => {
      if (live) setView((previous) => receive(previous, state));
    };
    const off = onDesktopUpdate(accept);
    void bridge.updateState().then(accept, () => {
      if (live) setView((previous) => previous.state ? previous : { failure: "unknown" });
    });
    return () => { live = false; off(); };
  }, [enabled]);

  async function send(action: UpdateAction) {
    if (sending.current || view.checkingActivity) return;
    sending.current = true;
    setBusy(true);
    // Install may acknowledge the same ready revision. Wait for the activity probe's
    // snapshot before offering another action; only a separate click sends confirm.
    setView((previous) => previous.state === view.state
      ? { state: previous.state, checkingActivity: action === "install" } : previous);
    try {
      const receipt = view.state ? await bridge.updateAction(action) : await bridge.updateState();
      setView((previous) => receive(previous, receipt));
    } catch {
      // The command may have reached Wails despite a lost receipt. Never replay it,
      // and never replace a newer event with a stale response or a synthetic phase.
      const current = await bridge.updateState().catch(() => undefined);
      setView((previous) => {
        if (current && (!previous.state || current.revision > previous.state.revision)) return receive(previous, current);
        if (previous.state !== view.state) return previous;
        return { state: previous.state, failure: "unknown" };
      });
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  return enabled ? { ...view, busy: busy || Boolean(view.checkingActivity), send } : null;
}

export const DesktopUpdateContext = createContext<UpdateController | null>(null);
// Progress ticks must not re-render both workspaces and their composers.
export const UpdateBlocksRunsContext = createContext(false);
export const UpdateRecoveryContext = createContext(0);
export function useUpdateBlocksRuns() {
  return useContext(UpdateBlocksRunsContext);
}
