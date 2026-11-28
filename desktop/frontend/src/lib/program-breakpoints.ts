/*
 * Program breakpoints (module-4-debug DESIGN §3.9): lines of a checkout's files, kept on this Mac by
 * the checkout's absolute root, because Core keeps a debug session's breakpoints only for that session
 * and takes none before one starts. A launch sends them file by file; a change while a session lives
 * sends that file's enabled lines again. Paths are checkout-relative with forward slashes.
 *
 * Cached by raw text like lib/agent-pause-points.ts, so another window's write is observed on read.
 */
import { useSyncExternalStore } from "react";

export type SavedBreakpoint = { line: number; enabled: boolean };
/** Checkout-relative path → its breakpoints, ascending by line. */
export type CheckoutBreakpoints = Readonly<Record<string, readonly SavedBreakpoint[]>>;

/** Core's ceiling on one file's breakpoints. */
export const MAX_FILE_BREAKPOINTS = 128;
export const MAX_CHECKOUT_BREAKPOINTS = 512;
const MAX_CHECKOUTS = 32;
const MAX_PATH = 4096;
const KEY = "lcx-program-breakpoints";

type StoredCheckout = { files: Record<string, SavedBreakpoint[]>; usedAt: number };
type Stored = Record<string, StoredCheckout>;

const EMPTY: CheckoutBreakpoints = {};
const listeners = new Set<() => void>();
let cachedRaw: string | null = null;
let cached: Stored = {};

/** A checkout-relative file path: no leading slash, no "." or ".." part, no empty part. */
export function isCheckoutPath(path: string): boolean {
  return path.length > 0 && path.length <= MAX_PATH && path.split("/").every((part) => part !== "" && part !== "." && part !== "..");
}

function parseLines(value: unknown): SavedBreakpoint[] {
  if (!Array.isArray(value)) return [];
  const byLine = new Map<number, SavedBreakpoint>();
  for (const item of value) {
    if (!item || typeof item !== "object") continue;
    const row = item as Record<string, unknown>;
    const line = row.line;
    if (typeof line !== "number" || !Number.isInteger(line) || line < 1 || byLine.has(line)) continue;
    byLine.set(line, { line, enabled: row.enabled !== false });
    if (byLine.size === MAX_FILE_BREAKPOINTS) break;
  }
  return [...byLine.values()].sort((a, b) => a.line - b.line);
}

function parse(raw: string): Stored {
  if (!raw) return {};
  try {
    const value: unknown = JSON.parse(raw);
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const out: Stored = {};
    for (const [root, entry] of Object.entries(value as Record<string, unknown>)) {
      if (!root.startsWith("/") || !entry || typeof entry !== "object") continue;
      const row = entry as Record<string, unknown>;
      const files: Record<string, SavedBreakpoint[]> = {};
      let total = 0;
      if (row.files && typeof row.files === "object" && !Array.isArray(row.files)) {
        for (const [path, lines] of Object.entries(row.files as Record<string, unknown>)) {
          if (!isCheckoutPath(path)) continue;
          const parsed = parseLines(lines).slice(0, MAX_CHECKOUT_BREAKPOINTS - total);
          if (!parsed.length) continue;
          files[path] = parsed;
          total += parsed.length;
        }
      }
      if (total) out[root] = { files, usedAt: typeof row.usedAt === "number" && Number.isFinite(row.usedAt) ? row.usedAt : 0 };
    }
    return out;
  } catch {
    return {};
  }
}

function readRaw(): string {
  try {
    return localStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}

function stored(): Stored {
  const raw = readRaw();
  if (raw !== cachedRaw) {
    cachedRaw = raw;
    cached = parse(raw);
  }
  return cached;
}

function write(next: Stored) {
  const kept = Object.entries(next)
    .filter(([, entry]) => Object.keys(entry.files).length)
    .sort((a, b) => b[1].usedAt - a[1].usedAt)
    .slice(0, MAX_CHECKOUTS);
  try {
    localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(kept)));
  } catch {
    cachedRaw = null;
    cached = Object.fromEntries(kept);
  }
  listeners.forEach((listener) => listener());
}

function total(files: Record<string, readonly SavedBreakpoint[]>): number {
  return Object.values(files).reduce((sum, lines) => sum + lines.length, 0);
}

/** Replaces one file's breakpoints; false (and nothing written) when a ceiling would be passed. */
function update(root: string, path: string, change: (lines: readonly SavedBreakpoint[]) => SavedBreakpoint[]): boolean {
  if (!root || !isCheckoutPath(path)) return false;
  const all = stored();
  const files = { ...(all[root]?.files ?? {}) };
  const next = change(files[path] ?? []).sort((a, b) => a.line - b.line);
  const before = files[path]?.length ?? 0;
  if (next.length > MAX_FILE_BREAKPOINTS || total(files) - before + next.length > MAX_CHECKOUT_BREAKPOINTS) return false;
  if (next.length) files[path] = next;
  else delete files[path];
  write({ ...all, [root]: { files, usedAt: Date.now() } });
  return true;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function checkoutBreakpoints(root: string): CheckoutBreakpoints {
  return stored()[root]?.files ?? EMPTY;
}

/** The checkout's breakpoints, re-rendering when they change. */
export function useBreakpoints(root: string): CheckoutBreakpoints {
  return useSyncExternalStore(subscribe, () => checkoutBreakpoints(root), () => EMPTY);
}

/** Adds a breakpoint on the line, or removes the one there. False when a ceiling stops the add. */
export function toggleBreakpoint(root: string, path: string, line: number): boolean {
  if (!Number.isInteger(line) || line < 1) return false;
  return update(root, path, (lines) =>
    lines.some((point) => point.line === line) ? lines.filter((point) => point.line !== line) : [...lines, { line, enabled: true }]);
}

export function setBreakpointEnabled(root: string, path: string, line: number, enabled: boolean): void {
  update(root, path, (lines) => lines.map((point) => point.line === line ? { line, enabled } : point));
}

export function removeBreakpoint(root: string, path: string, line: number): void {
  update(root, path, (lines) => lines.filter((point) => point.line !== line));
}

export function clearBreakpoints(root: string): void {
  const all = stored();
  if (!all[root]) return;
  const next = { ...all };
  delete next[root];
  write(next);
}

/** The lines a debug session is given for one file: the enabled ones. */
export function enabledLines(lines: readonly SavedBreakpoint[] | undefined): number[] {
  return (lines ?? []).filter((point) => point.enabled).map((point) => point.line);
}
