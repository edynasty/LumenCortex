import { useEffect, useState } from "react";

export type Lingering<T> = { item: T; leaving: boolean };

/** The new list with what has just left it still in its place, marked as leaving. */
export function linger<T>(shown: readonly Lingering<T>[], items: readonly T[], keyOf: (item: T) => string): Lingering<T>[] {
  const keys = new Set(items.map(keyOf));
  const next: Lingering<T>[] = items.map((item) => ({ item, leaving: false }));
  shown.forEach((entry, index) => {
    if (!keys.has(keyOf(entry.item))) next.splice(Math.min(index, next.length), 0, { item: entry.item, leaving: true });
  });
  return next;
}

/** Longer than a chip's exit and the fold of the last one (--dur-base). */
const GONE_MS = 220;

/** A list whose removed items stay for their exit motion. */
export function useLingering<T>(items: readonly T[], keyOf: (item: T) => string): readonly Lingering<T>[] {
  const [seen, setSeen] = useState(() => ({ items, shown: linger<T>([], items, keyOf) }));
  let current = seen;
  if (seen.items !== items) {
    current = { items, shown: linger(seen.shown, items, keyOf) };
    setSeen(current);
  }
  const leaving = current.shown.some((entry) => entry.leaving);
  useEffect(() => {
    if (!leaving) return;
    const timer = window.setTimeout(() => setSeen((now) => ({ ...now, shown: now.shown.filter((entry) => !entry.leaving) })), GONE_MS);
    return () => window.clearTimeout(timer);
  }, [leaving]);
  return current.shown;
}
