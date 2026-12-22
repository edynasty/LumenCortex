import type { ExecutionKernel, ExecutionNotebook } from "../../types";

/** One language of the notebook and the kernel that is current for it. */
export type KernelRow = {
  language: string;
  /**
   * The current kernel's id: the eval session Core runs it as (ExecutionKernel.sessionId), which the
   * per-kernel calls (inspect, restart) take. Empty when the language has no kernel yet.
   */
  kernelId: string;
  state: string;
  generation: number;
  alive: boolean;
};

/**
 * One row per language the notebook uses (or a kernel exists for), with the kernel that is current: the
 * newest live one, and only when none is live the newest one by creation. Generation counts the
 * restarts of one kernel, so it never orders two kernels: picking the highest generation showed a
 * STOPPED kernel and sent Reset and Close to a kernel that was gone.
 */
export function kernelRows(notebook: ExecutionNotebook | null, kernels: ExecutionKernel[], languages: string[]): KernelRow[] {
  const used = new Set<string>(languages);
  for (const cell of notebook?.document.cells ?? []) {
    if (cell.cell_type !== "code") continue;
    const language = cell.metadata?.lc?.language || notebook?.document.metadata?.lc?.defaultLanguage || "";
    if (language) used.add(language);
  }
  for (const kernel of kernels) if (kernel.language) used.add(kernel.language);
  const rows: KernelRow[] = [];
  for (const language of used) {
    const candidates = kernels.filter((kernel) => kernel.language === language);
    const newest = currentKernel(candidates);
    rows.push({
      language,
      kernelId: newest?.sessionId ?? "",
      state: newest?.state ?? "",
      generation: newest?.generation ?? 0,
      alive: newest?.alive ?? false,
    });
  }
  return rows.sort((left, right) => left.language.localeCompare(right.language));
}

/**
 * The current kernel of one language: the newest live one by creation, and only when no kernel is live
 * the newest one. Core lists kernels oldest first, so the last live entry is the one a run uses.
 */
function currentKernel(kernels: ExecutionKernel[]): ExecutionKernel | null {
  const live = kernels.filter((kernel) => kernel.alive);
  const candidates = live.length > 0 ? live : kernels;
  return candidates.reduce<ExecutionKernel | null>((best, kernel) => {
    if (!best) return kernel;
    if (best.createdAt && kernel.createdAt) {
      return kernel.createdAt >= best.createdAt ? kernel : best;
    }
    // A host that does not report creation time falls back to the list order Core sends (oldest first).
    return kernel;
  }, null);
}
