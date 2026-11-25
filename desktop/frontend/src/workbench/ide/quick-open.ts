/*
 * Go to File (⌘P) over Core's FindFiles. Core matches a glob against each file's name with Go's
 * filepath.Match: case-sensitive, and `*` never crosses "/". So the query's last segment becomes a
 * case-insensitive "contains" glob for Core, and the whole query then filters and ranks Core's answer
 * here (a query with a slash must appear in the path).
 */
import { baseName } from "./resources";

/** The FindFiles pattern for a query, or "" when there is nothing to look for. */
export function namePattern(query: string): string {
  const name = query.trim().split("/").filter(Boolean).pop() ?? "";
  if (!name) return "";
  let glob = "*";
  for (const ch of name) {
    const lower = ch.toLowerCase();
    const upper = ch.toUpperCase();
    if ("*?[]\\".includes(ch)) glob += `\\${ch}`;
    // Only single-character case pairs become a class; anything else matches as written.
    else if (lower !== upper && lower.length === 1 && upper.length === 1) glob += `[${lower}${upper}]`;
    else glob += ch;
  }
  return `${glob}*`;
}

/**
 * Core's paths that fit the whole query, best first: the name equals the query's last segment, then
 * starts with it, then contains it; shorter paths before longer ones; then alphabetically.
 */
export function rankPaths(paths: readonly string[], query: string, limit: number): string[] {
  const whole = query.trim().toLowerCase();
  const needle = whole.split("/").filter(Boolean).pop() ?? "";
  if (!needle) return paths.slice(0, limit);
  const scored: { path: string; score: number }[] = [];
  for (const path of paths) {
    const lower = path.toLowerCase();
    if (!lower.includes(whole.replace(/^\/+|\/+$/g, ""))) continue;
    const name = baseName(lower);
    const score = name === needle ? 0 : name.startsWith(needle) ? 1 : name.includes(needle) ? 2 : 3;
    scored.push({ path, score });
  }
  scored.sort((a, b) => a.score - b.score || a.path.length - b.path.length || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  return scored.slice(0, limit).map((entry) => entry.path);
}
