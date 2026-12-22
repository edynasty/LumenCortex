import { bridge } from "./bridge";
import type { WorktreeInspection } from "../types";

/** Borrowers have no cleanup witness of their own; only their visible owner can name the checkout. */
export async function inspectedCheckout(inspection: WorktreeInspection): Promise<WorktreeInspection> {
  if (inspection.role !== "borrower" || !inspection.owner) return inspection;
  const owner = await bridge.inspectSessionWorktree(inspection.owner);
  if (owner.role !== "owner" || owner.branch !== inspection.branch) return inspection;
  return owner;
}
