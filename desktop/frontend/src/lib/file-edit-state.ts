/*
 * What the Files tree shows of Core's editing (DT-02c, COGNITIVE_WORKSPACE_DESIGN.md §5): who holds a
 * write lease on a file and until when (WriteLeases), and the latest conflict Core refused on it (live
 * edit.conflict events). Read-only: nothing here takes, renews or releases a lease. Core keeps leases;
 * the conflicts are what this window saw, since Core does not persist edit events.
 */
import type { EditEvent, WriteLease } from "./editing-types";

/** A lease placed in the tree: the checkout-relative path it covers ("" for the whole checkout). */
export type PlacedLease = WriteLease & { rel: string };

/**
 * A lease of this workspace with its target made checkout-relative. A lease of another workspace, or one
 * whose canonical target is not lexically under the workspace (a checkout opened through a symlink),
 * has no place in the tree: it stays in the lease list with its absolute target.
 */
export function placeLease(lease: WriteLease, workspace: string): PlacedLease | undefined {
  if (!workspace || lease.root !== workspace) return undefined;
  const root = workspace.replace(/\/+$/, "");
  if (lease.target === root) return { ...lease, rel: "" };
  if (!lease.target.startsWith(`${root}/`)) return undefined;
  return { ...lease, rel: lease.target.slice(root.length + 1).replace(/\/+$/, "") };
}

/** The leases covering a path: one on the path itself, or a directory lease on it or an ancestor. */
export function leasesOn(path: string, placed: readonly PlacedLease[]): PlacedLease[] {
  return placed.filter((lease) =>
    lease.rel === path || (lease.prefix && (lease.rel === "" || path.startsWith(`${lease.rel}/`))));
}

/** Time left on a lease, coarse: "42s", "5m", "2h"; `undefined` once it has expired or has no valid time. */
export function leaseRemaining(expires: string, now: number): string | undefined {
  const left = Date.parse(expires) - now;
  if (Number.isNaN(left) || left <= 0) return undefined;
  const seconds = Math.ceil(left / 1000);
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
  return `${Math.round(seconds / 3600)}h`;
}

export const MAX_TRACKED_CONFLICTS = 64;

/**
 * The latest conflict per path after one edit event: a conflict is recorded, a later commit of the same
 * path clears it. Bounded to the most recent paths.
 */
export function noteEdit(conflicts: ReadonlyMap<string, EditEvent>, event: EditEvent): ReadonlyMap<string, EditEvent> {
  if (!event.path) return conflicts;
  if (event.kind === "edit.committed") {
    if (!conflicts.has(event.path)) return conflicts;
    const next = new Map(conflicts);
    next.delete(event.path);
    return next;
  }
  const next = new Map(conflicts);
  next.delete(event.path);
  next.set(event.path, event);
  while (next.size > MAX_TRACKED_CONFLICTS) next.delete(next.keys().next().value as string);
  return next;
}
