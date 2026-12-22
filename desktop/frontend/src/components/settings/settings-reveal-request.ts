/*
 * A setting to reveal from outside Settings: the command palette opens the pane, then asks for the
 * item (module-1-shell DESIGN §8.2). The Settings view on screen takes the request and reveals the item
 * exactly as its own search does. A request no view takes within a second is dropped, so a Settings
 * view opened later never jumps to an item asked for long before.
 */
import { useSyncExternalStore } from "react";

export type RevealRequest = { id: string; at: number };

const MAX_AGE_MS = 1000;
let pending: RevealRequest | null = null;
const listeners = new Set<() => void>();

export function requestSettingsReveal(id: string) {
  pending = { id, at: Date.now() };
  for (const listener of listeners) listener();
}

/** Takes the request if it is still the pending one and not stale; true when the caller should reveal it. */
export function takeSettingsReveal(request: RevealRequest): boolean {
  if (pending !== request) return false;
  pending = null;
  return Date.now() - request.at <= MAX_AGE_MS;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useSettingsRevealRequest(): RevealRequest | null {
  return useSyncExternalStore(subscribe, () => pending);
}
