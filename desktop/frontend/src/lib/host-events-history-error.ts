/**
 * The structured failure of a durable-history read (`bridge.eventsHistory`, Host `events.history`).
 *
 * A refused read is answered by Go as `HostEventsHistoryResult.refusal` — the Host contract's own
 * `hostapi.Error` shape — and the bridge turns it into the error below. The page decides what to do
 * next from `code` and `retry`; `message` is the readable text it shows. No surface matches the prose.
 *
 * This lives in its own module because tests mock all of `bridge`: the classifier and the class stay
 * real, and a hook under test receives the same error the production bridge throws.
 */

import type { HostEventsPage } from "../types";

/** A history read the Host — or this Desktop's fail-closed check of a page — refused. */
export type HostEventsHistoryRefusal = {
  /** The Host's stable code (`NOT_SUPPORTED`, `SCHEMA_TOO_NEW`, `CURSOR_SCOPE_MISMATCH`, ...). */
  code: string;
  /** The retry class that code owns (`never`, `same_command`, `after_refresh`, `after_reconcile`). */
  retry: string;
  /** A safe, human explanation. It never classifies the failure; `code`/`retry` do. */
  message: string;
  /** The Host's optional structured details (for a cursor refusal, `CursorResetDetails`). */
  details?: unknown;
};

/**
 * What `GetEventsHistory` answers on the wire: the page's own fields, plus — only when the read was
 * refused — `refusal` instead of a page. A successful read keeps exactly the shape `HostEventsPage`
 * always had, so this is that page with one extra, normally absent, member.
 */
export type HostEventsHistoryResult = HostEventsPage & { refusal?: HostEventsHistoryRefusal };

/**
 * A history read the Host — or this Desktop's fail-closed check of a page — refused. `code` and `retry`
 * are the Host contract's; `message` is the readable `CODE: message` the page shows.
 */
export class HostEventsHistoryError extends Error {
  readonly code: string;
  readonly retry: string;
  readonly details?: unknown;

  constructor(refusal: HostEventsHistoryRefusal) {
    super(`${refusal.code}: ${refusal.message}`);
    this.name = "HostEventsHistoryError";
    this.code = refusal.code;
    this.retry = refusal.retry;
    this.details = refusal.details;
  }
}

/** Narrows a rejected `bridge.eventsHistory` read to the structured refusal the bridge throws. */
export function isHostEventsHistoryError(cause: unknown): cause is HostEventsHistoryError {
  return cause instanceof HostEventsHistoryError;
}

/**
 * Whether a refused history read is terminal: the same read cannot succeed until it changes. The Host's
 * retry class says so (`never`: an unknown required event type, a newer schema or cursor schema, a scope
 * mismatch, a permission or argument refusal). Every other class keeps the page's cursor and retries
 * from it — which is why this asks `retry` and not the code, and never the message.
 */
export function isTerminalHostEventsHistoryError(cause: unknown): boolean {
  return cause instanceof HostEventsHistoryError && cause.retry === "never";
}
