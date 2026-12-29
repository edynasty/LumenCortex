import { useEffect, useMemo, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { languageFromPath } from "../../lib/code-language";
import { EmptyState } from "../primitives/EmptyState";
import { changesCopy } from "./changes-copy";
import { DiffLines } from "./DiffLines";
import { parseHunks, splitPatch } from "./patch";
import { buildRows, type DiffMode } from "./rows";
import "./changes.css";

const WIDE = "(min-width: 1025px)";

/** Whether the window has room for the split layout; the choice follows the window. */
export function useSplitDiffAvailable(): boolean {
  const [available, setAvailable] = useState(() => typeof window.matchMedia !== "function" || window.matchMedia(WIDE).matches);
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const media = window.matchMedia(WIDE);
    const sync = () => setAvailable(media.matches);
    sync();
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, []);
  return available;
}

/** One file's diff as Core answered it, for a view that has its own file list and header. */
export function useFilePatch(content: string) {
  return useMemo(() => splitPatch(content).at(0), [content]);
}

type Props = {
  path: string;
  patch: ReturnType<typeof useFilePatch>;
  mode: DiffMode;
  labels: AppCopy;
  loading?: boolean;
  /**
   * ⌘L may quote the new side (diffSelectionIn): only where that is the file on disk, the worktree scope.
   */
  quotable?: boolean;
};

export function FileDiff({ path, patch, mode, labels, loading = false, quotable = false }: Props) {
  const copy = changesCopy(labels);
  const rows = useMemo(() => patch && !patch.binary ? buildRows(parseHunks(patch.text), mode, { canUnfold: false, whole: true }) : undefined, [patch, mode]);
  if (loading && !patch) {
    return <div className="file-diff"><div className="diff-skeleton" role="status" aria-label={labels.loading}>{[58, 74, 41, 66, 52, 30].map((width) => <span key={width} style={{ width: `${width}%` }} />)}</div></div>;
  }
  if (patch?.binary) return <div className="file-diff"><EmptyState title={copy.binary} compact /></div>;
  if (!patch || !rows || rows.rows.length === 0) {
    return (
      <div className="file-diff">
        <EmptyState title={patch?.oldPath ? copy.renamed : patch?.mode ? copy.modeOnly(patch.mode.from, patch.mode.to) : patch ? copy.emptyFile : copy.noText} compact />
      </div>
    );
  }
  return (
    <div className="file-diff has-both-numbers" key={path} data-diff-scroller="" data-diff-quote={quotable ? path : undefined} tabIndex={0} role="region" aria-label={path}>
      <DiffLines rows={rows} mode={mode} language={languageFromPath(path)} copy={copy} />
    </div>
  );
}
