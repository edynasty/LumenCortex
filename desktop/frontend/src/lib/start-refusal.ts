import contract from "./start-refusals.json";

// A Start goes through the Host's execution.startIntent (DT-04 CR-09). Wails delivers its errors as
// strings, so the bridge writes a refusal Core typed under execution.intent.refusal.v1 as
// "start refused: <reason>", and a Start whose answer and receipt were both lost as the outcome-unknown
// text. start-refusals.json holds both texts and every reason Host API 1.2 defines; a Go test keeps it
// equal to the bridge's. A reason that is not in the list keeps its text.

const knownReasons: ReadonlySet<string> = new Set(contract.reasons);

/** Core's typed reason of a refused Start, when it is one this build knows. */
export function startRefusalReason(error: string): string | null {
  const at = error.indexOf(contract.prefix);
  if (at < 0) return null;
  const reason = error.slice(at + contract.prefix.length).split(/\s/, 1)[0];
  return knownReasons.has(reason) ? reason : null;
}

/** The Start's effect is not known: the run may have started. The page re-reads Core's state. */
export function isStartOutcomeUnknown(error: string): boolean {
  return error.includes(contract.outcomeUnknown);
}
