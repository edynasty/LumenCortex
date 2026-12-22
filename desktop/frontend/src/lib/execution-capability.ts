import { useEffect, useState } from "react";
import { bridge } from "./bridge";

/**
 * Whether Core's execution runtimes are on (module-2-agents DESIGN §15.1, LC-D17): the session tab's
 * Notebook view exists only then. The host switches them on from its environment when a project opens
 * (LCX_EVAL_ENABLED=1), so the answer holds for one workspace generation: opening another project can
 * change it. Each generation is read once and kept, for the last few generations only. A failed read is
 * "off": without the answer there is nothing to run cells with.
 */
const KEPT_GENERATIONS = 8;

type Slot = { answer?: boolean; pending: Promise<boolean> };

// Insertion order is the eviction order: the oldest generation read is the first forgotten.
const slots = new Map<number, Slot>();

function read(generation: number): Promise<boolean> {
  const known = slots.get(generation);
  if (known) return known.pending;
  const slot: Slot = {
    // The call runs inside the chain: a host without the binding throws before any promise exists, and
    // that, too, is "off" rather than an error thrown into the render that asked.
    pending: Promise.resolve()
      .then(() => bridge.evalConfig())
      // A host that answers nothing has said nothing it can run on: "off", like any other failed read.
      .then((config) => config?.enabled === true, () => false)
      .then((enabled) => {
        slot.answer = enabled;
        return enabled;
      }),
  };
  slots.set(generation, slot);
  if (slots.size > KEPT_GENERATIONS) slots.delete(slots.keys().next().value as number);
  return slot.pending;
}

/** True once Core reports execution on for this workspace generation; false while unknown or off. */
export function useExecutionEnabled(workspaceGeneration: number = 0): boolean {
  const [state, setState] = useState(() => ({ generation: workspaceGeneration, enabled: slots.get(workspaceGeneration)?.answer ?? false }));
  useEffect(() => {
    const known = slots.get(workspaceGeneration)?.answer;
    if (known !== undefined) {
      setState({ generation: workspaceGeneration, enabled: known });
      return;
    }
    let live = true;
    void read(workspaceGeneration).then((enabled) => { if (live) setState({ generation: workspaceGeneration, enabled }); });
    return () => { live = false; };
  }, [workspaceGeneration]);
  // Until the new generation's answer is in, the previous one's says nothing about it.
  if (state.generation !== workspaceGeneration) return slots.get(workspaceGeneration)?.answer ?? false;
  return state.enabled;
}

/** Tests only: forget every answer so the next hook reads the bridge again. */
export function resetExecutionCapability(): void {
  slots.clear();
}
