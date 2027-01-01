// How a failed read is shown inside the area that asked for it (WORKBENCH_EXTENSION_DESIGN.md §4.3).
// Wails delivers Go errors as strings, so until the Host contract carries error codes (DT-04,
// hostapi.CodeOf) the class is read from the text. The raw text is never shown: it can carry paths and
// internal detail; the console keeps it for diagnosis.

export type RegionErrorKind = "unsupported" | "denied" | "error";

/** Only the Host refusal code warrants a trust action, never a path or error detail containing it. */
export function isWorkspaceUntrusted(error: unknown): boolean {
  return /^(?:Error:\s*)?WORKSPACE_UNTRUSTED(?::|$)/.test(String(error));
}

const UNSUPPORTED = [
  "is not a function", // the binding is absent from this build
  "Wails bridge is not available",
  "not supported",
  "unsupported",
  "not implemented",
];
const DENIED = ["permission denied", "not permitted", "access denied", "not allowed"];

export function regionErrorKind(error: unknown): RegionErrorKind {
  const text = (error instanceof Error ? error.message : String(error)).toLowerCase();
  if (UNSUPPORTED.some((marker) => text.includes(marker.toLowerCase()))) return "unsupported";
  if (DENIED.some((marker) => text.includes(marker))) return "denied";
  return "error";
}
