/*
 * The Dynamic Island's settings: what of a run is shown at the top of the screen while LumenCortex is not
 * in front. They are the window's own, as the theme is; app/hooks/useIsland.ts hands them to the native side.
 */
import { useSyncExternalStore } from "react";

/** Which display carries the island: the one of the window in front, the main one, or the pointer's. */
export type IslandDisplay = "front" | "main" | "pointer";
export type IslandPreference = { enabled: boolean; display: IslandDisplay };

const KEY = "lcx-island";
const DEFAULT: IslandPreference = { enabled: true, display: "front" };
const DISPLAYS: readonly IslandDisplay[] = ["front", "main", "pointer"];
const listeners = new Set<() => void>();
let current: IslandPreference | undefined;

function read(): IslandPreference {
  try {
    const saved = JSON.parse(window.localStorage.getItem(KEY) ?? "null") as Partial<IslandPreference> | null;
    return {
      enabled: typeof saved?.enabled === "boolean" ? saved.enabled : DEFAULT.enabled,
      display: saved?.display && DISPLAYS.includes(saved.display) ? saved.display : DEFAULT.display,
    };
  } catch {
    return DEFAULT;
  }
}

export function islandPreference(): IslandPreference {
  return (current ??= read());
}

export function setIslandPreference(patch: Partial<IslandPreference>) {
  current = { ...islandPreference(), ...patch };
  try {
    window.localStorage.setItem(KEY, JSON.stringify(current));
  } catch {
    // Without storage the choice lasts as long as the window.
  }
  listeners.forEach((notify) => notify());
}

export function useIslandPreference(): IslandPreference {
  return useSyncExternalStore((notify) => {
    listeners.add(notify);
    return () => listeners.delete(notify);
  }, islandPreference);
}
