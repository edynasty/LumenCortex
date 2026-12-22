/*
 * "Find this Mac's debuggers" (module-4-debug DESIGN §3.1) is the daemon's preference: Settings reads
 * it with the host and changes it against the revision it showed (SetDaemonProgramDebugDiscovery).
 * Core builds a project's debugger when the project opens, so the bridge counts the opens and the
 * changes the window made, and a view showing what the open project was built with reads it again
 * after either, including a reopen of the same folder.
 */
import { useSyncExternalStore } from "react";

const listeners = new Set<() => void>();
let opens = 0;
let changes = 0;

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function noteProjectOpened(): void {
  opens++;
  listeners.forEach((listener) => listener());
}

/** Settings changed the daemon's preference. */
export function noteDiscoveryChanged(): void {
  changes++;
  listeners.forEach((listener) => listener());
}

/** How many times this window has opened a project: changes after every open, the same folder too. */
export function useProjectOpens(): number {
  return useSyncExternalStore(subscribe, () => opens, () => 0);
}

/** How many times this window changed the daemon's preference. */
export function useDiscoveryChanges(): number {
  return useSyncExternalStore(subscribe, () => changes, () => 0);
}
