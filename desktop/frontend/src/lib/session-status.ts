import type { Session } from "../types";

// ErrRunHeld text from core's runtime package; Wails delivers Go errors as strings.
const runHeldMessage = "run is active in another process or engine";

export type SessionCause = { kind: string; at?: string };

// The category Core recorded for how the session's last run ended (Host row `cause`); Core never sends the
// error text. It is detail only: the label of a session comes from its durable status.
export function sessionCause(session: Pick<Session, "cause">): SessionCause | null {
  const cause = session.cause;
  return cause?.kind ? { kind: cause.kind, ...(cause.at ? { at: cause.at } : {}) } : null;
}

export function isRunHeldError(error: string): boolean {
  return error.includes(runHeldMessage);
}

// A durably running session that this process does not run belongs to another
// process or engine; it is not interrupted and must not be presented as such.
export function isRunningElsewhere(status: string | undefined, activeHere: boolean): boolean {
  return status === "running" && !activeHere;
}

type KindCopyKey =
  | "harnessRefusal" | "harnessResumeUnsupported" | "harnessAuth" | "harnessSetup" | "harnessTrust" | "harnessMissing" | "harnessProtocol"
  | "kindCancelled" | "kindMaxSteps" | "kindEmptyResponse" | "kindOutputLimit" | "kindProviderAvailability" | "kindStaleRunRecovered"
  | "kindWorkflowGate" | "kindProviderAuth" | "kindProviderBadRequest" | "kindProviderCapacity"
  | "kindWindowOverflow" | "kindTranscriptUnpaired" | "kindConfig" | "kindStorage" | "kindPanic";
type KindCopy = Record<KindCopyKey, string>;

const kindKeys: Record<string, KindCopyKey> = {
  cancelled: "kindCancelled",
  max_steps: "kindMaxSteps",
  empty_response: "kindEmptyResponse",
  output_limit: "kindOutputLimit",
  refusal: "harnessRefusal",
  resume_unsupported: "harnessResumeUnsupported",
  auth_required: "harnessAuth",
  setup_required: "harnessSetup",
  untrusted: "harnessTrust",
  missing: "harnessMissing",
  protocol_error: "harnessProtocol",
  "provider:availability": "kindProviderAvailability",
  stale_run_recovered: "kindStaleRunRecovered",
  workflow_gate: "kindWorkflowGate",
  "provider:auth": "kindProviderAuth",
  "provider:bad_request": "kindProviderBadRequest",
  "provider:capacity": "kindProviderCapacity",
  window_overflow: "kindWindowOverflow",
  transcript_unpaired: "kindTranscriptUnpaired",
  config: "kindConfig",
  storage: "kindStorage",
  panic: "kindPanic",
};

// Copy for a §4.1 kind; a kind this build does not know is shown as stored.
export function kindLabel(labels: KindCopy, kind: string): string {
  const key = Object.hasOwn(kindKeys, kind) ? kindKeys[kind] : undefined;
  return key ? labels[key] : kind;
}
