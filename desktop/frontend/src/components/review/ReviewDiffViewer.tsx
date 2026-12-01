import { useEffect, useMemo, useState } from "react";
import { HighlightedLine } from "../code/HighlightedLine";
import { useHighlight } from "../code/useHighlight";
import { Button } from "../primitives/Button";
import { EmptyState } from "../primitives/EmptyState";
import { LoadingState } from "../primitives/LoadingState";
import type { DiffLine, SplitRow } from "./diff";

const DIFF_RENDER_CHUNK = 240;

type Props = {
  loading: boolean;
  binary: boolean;
  selectedPath: string;
  contentKey: string;
  mode: "unified" | "split";
  lines: DiffLine[];
  rows: SplitRow[];
  language: string;
  loadingLabel: string;
  binaryLabel: string;
  loadMoreLabel: string;
};

/**
 * The rendered lines highlighted as the two files they came from: the old side (context and deleted
 * lines) and the new side (context and added lines), each one document, so a comment or string that
 * spans lines keeps its colour. Hunks are joined without their gaps; a construct cut at a hunk edge may
 * colour less, never wrongly by more than the grammar would.
 */
function useDiffHighlight(lines: DiffLine[], language: string) {
  const sides = useMemo(() => {
    const old: string[] = [];
    const next: string[] = [];
    const oldAt = new Map<DiffLine, number>();
    const newAt = new Map<DiffLine, number>();
    for (const line of lines) {
      if (line.kind === "meta") continue;
      if (line.kind !== "add") { oldAt.set(line, old.length); old.push(line.text); }
      if (line.kind !== "delete") { newAt.set(line, next.length); next.push(line.text); }
    }
    return { old: old.join("\n"), next: next.join("\n"), oldAt, newAt };
  }, [lines]);
  const oldLines = useHighlight(sides.old, language);
  const newLines = useHighlight(sides.next, language);
  return (line: DiffLine | undefined) => {
    if (!line || line.kind === "meta") return undefined;
    if (line.kind === "delete") return oldLines?.[sides.oldAt.get(line)!];
    return newLines?.[sides.newAt.get(line)!];
  };
}

export function DiffCount({ added, removed }: { added: number; removed: number }) {
  return (
    <span className="diff-count">
      <span className="add">+{added}</span>
      <span className="del">−{removed}</span>
    </span>
  );
}

// Split diffs read only once the pane is wide enough; the choice follows the window.
export function useSplitDiffAvailable() {
  const query = "(min-width: 1025px)";
  const [available, setAvailable] = useState(() =>
    typeof window === "undefined" || typeof window.matchMedia !== "function"
      ? true
      : window.matchMedia(query).matches
  );

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;

    const media = window.matchMedia(query);
    const sync = () => setAvailable(media.matches);
    sync();
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, []);

  return available;
}

export function ReviewDiffViewer({
  loading,
  binary,
  selectedPath,
  contentKey,
  mode,
  lines,
  rows,
  language,
  loadingLabel,
  binaryLabel,
  loadMoreLabel,
}: Props) {
  const totalItems = mode === "unified" ? lines.length : rows.length;
  const renderKey = `${contentKey}:${mode}:${totalItems}`;
  const [renderWindow, setRenderWindow] = useState({ key: renderKey, limit: DIFF_RENDER_CHUNK });
  const visibleLimit = renderWindow.key === renderKey ? renderWindow.limit : DIFF_RENDER_CHUNK;
  const visibleLines = useMemo(() => lines.slice(0, visibleLimit), [lines, visibleLimit]);
  const visibleRows = useMemo(() => rows.slice(0, visibleLimit), [rows, visibleLimit]);
  // Only what is on screen is highlighted; "load more" widens it.
  const highlightSource = useMemo(
    () => mode === "unified"
      ? visibleLines
      : visibleRows.flatMap((row) => [row.left, row.right].filter((line, index, both): line is DiffLine => line !== undefined && (index === 0 || line !== both[0]))),
    [mode, visibleLines, visibleRows],
  );
  const tokensOf = useDiffHighlight(highlightSource, language);
  const visibleItems = Math.min(visibleLimit, totalItems);
  const hasMore = !loading && !binary && visibleItems < totalItems;

  return (
    <div className="review-diff">
      {loading ? (
        <LoadingState label={loadingLabel} />
      ) : binary ? (
        <EmptyState title={binaryLabel} body={selectedPath} />
      ) : mode === "unified" ? (
        <div className="diff-scroll review-unified">
          {visibleLines.map((line, index) => (
            <div className={`diff-line k-${line.kind}`} key={index}>
              <span className="diff-num">{line.kind !== "add" ? line.oldLine ?? "" : ""}</span>
              <span className="diff-num">{line.kind !== "delete" ? line.newLine ?? "" : ""}</span>
              <code>
                <span className="diff-prefix">
                  {line.kind === "add" ? "+" : line.kind === "delete" ? "-" : line.kind === "context" ? " " : ""}
                </span>
                {line.kind === "meta" ? line.text : <HighlightedLine text={line.text} tokens={tokensOf(line)} />}
              </code>
            </div>
          ))}
        </div>
      ) : (
        <div className="diff-scroll review-split">
          {visibleRows.map((row, index) => (
            <div className="split-row" key={index}>
              <div className={`split-cell k-${row.left?.kind ?? "none"}`}>
                <span className="diff-num">{row.left?.oldLine ?? ""}</span>
                <code>
                  {row.left?.kind === "meta"
                    ? row.left?.text || ""
                    : <HighlightedLine text={row.left?.text || ""} tokens={tokensOf(row.left)} />}
                </code>
              </div>
              <div className={`split-cell k-${row.right?.kind ?? "none"}`}>
                <span className="diff-num">{row.right?.newLine ?? ""}</span>
                <code>
                  {row.right?.kind === "meta"
                    ? row.right?.text || ""
                    : <HighlightedLine text={row.right?.text || ""} tokens={tokensOf(row.right)} />}
                </code>
              </div>
            </div>
          ))}
        </div>
      )}

      {hasMore && (
        <div className="review-diff-more">
          <span className="review-diff-progress">{visibleItems} / {totalItems}</span>
          <Button
            variant="ghost"
            onClick={() => setRenderWindow({
              key: renderKey,
              limit: Math.min(totalItems, visibleLimit + DIFF_RENDER_CHUNK),
            })}
          >
            {loadMoreLabel}
          </Button>
        </div>
      )}
    </div>
  );
}
