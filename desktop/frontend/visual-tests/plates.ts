import path from "node:path";

/**
 * Where a spec's documentation plate goes (CP-F10). A regression run writes it under test-results, so
 * running the suite never rewrites the committed screenshots; LCX_WRITE_PLATES=1 refreshes them in the
 * docs directory, on purpose.
 */
export function platePath(docsPath: string): string {
  if (process.env.LCX_WRITE_PLATES === "1") return docsPath;
  return path.join("test-results/plates", path.basename(docsPath));
}
