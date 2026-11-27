// Text matching shared by the pickers: Settings search, the command palette and the All Tabs filter.

/** Width-folded, lower-cased and trimmed, so "ＡＢＣ", "Abc " and "abc" compare equal. */
export function normalizeQuery(text: string): string {
  return text.normalize("NFKC").toLowerCase().trim();
}

/**
 * How well texts match a query, both already normalised: 0 when one starts with it, 1 when one
 * contains it, -1 when none does. An empty query matches everything at 0.
 */
export function matchRank(texts: readonly string[], query: string): number {
  if (!query) return 0;
  let rank = -1;
  for (const text of texts) {
    if (text.startsWith(query)) return 0;
    if (rank < 0 && text.includes(query)) rank = 1;
  }
  return rank;
}
