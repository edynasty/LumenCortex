import { useEffect, useState } from "react";
import { bridge } from "./bridge";

/**
 * Whether Core's execution runtimes are on (module-2-agents DESIGN §15.1, LC-D17): the session tab's
 * Notebook view exists only then. The host switches them on from its environment when a project opens
 * (LCX_EVAL_ENABLED=1), so the answer is fixed for the process and read once. A failed read is "off":
 * without the answer there is nothing to run cells with.
 */
let answer: boolean | undefined;
let pending: Promise<boolean> | undefined;

function read(): Promise<boolean> {
  // The call runs inside the chain: a host without the binding throws before any promise exists, and
  // that, too, is "off" rather than an error thrown into the render that asked.
  pending ??= Promise.resolve()
    .then(() => bridge.evalConfig())
    // A host that answers nothing has said nothing it can run on: "off", like any other failed read.
    .then((config) => config?.enabled === true, () => false)
    .then((enabled) => {
      answer = enabled;
      return enabled;
    });
  return pending;
}

/** True once Core reports execution on; false while unknown or off. */
export function useExecutionEnabled(): boolean {
  const [enabled, setEnabled] = useState(answer ?? false);
  useEffect(() => {
    if (answer !== undefined) {
      setEnabled(answer);
      return;
    }
    let live = true;
    void read().then((value) => { if (live) setEnabled(value); });
    return () => { live = false; };
  }, []);
  return enabled;
}

/** Tests only: forget the answer so the next hook reads the bridge again. */
export function resetExecutionCapability(): void {
  answer = undefined;
  pending = undefined;
}
