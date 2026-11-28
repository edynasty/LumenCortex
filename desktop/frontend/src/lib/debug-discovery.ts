/*
 * "Find this Mac's debuggers" (module-4-debug DESIGN §3.1): a setting of this Mac, kept with the
 * theme and the language. Core builds a project's debugger when the project opens, so lib/bridge.ts
 * hands the value to Go before every open and a change counts from the next one. The bridge also
 * counts the opens, so a view showing what the open project was built with reads it again after one,
 * including a reopen of the same folder.
 */
import { useSyncExternalStore } from "react";

const KEY = "lcx-debug-discover";
const listeners = new Set<() => void>();
let opens = 0;

export function debugDiscovery(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function setDebugDiscovery(on: boolean): void {
  try {
    if (on) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {
    // No storage: the setting stays off.
  }
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useDebugDiscovery(): boolean {
  return useSyncExternalStore(subscribe, debugDiscovery, () => false);
}

export function noteProjectOpened(): void {
  opens++;
  listeners.forEach((listener) => listener());
}

/** How many times this window has opened a project: changes after every open, the same folder too. */
export function useProjectOpens(): number {
  return useSyncExternalStore(subscribe, () => opens, () => 0);
}
