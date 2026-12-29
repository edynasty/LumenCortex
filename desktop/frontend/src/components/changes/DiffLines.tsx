import { useCallback, useMemo, useRef, type CSSProperties, type PointerEventHandler, type ReactNode } from "react";
import type { ChangesCopy } from "./changes-copy";
import { DiffPiece, type Pick } from "./DiffPiece";
import { PIECE, heightOf, type DiffMode, type FileRows, type GapRow, type UnfoldPart } from "./rows";

type Props = {
  rows: FileRows;
  mode: DiffMode;
  /** Columns of code that fit a row; undefined while lines are not wrapped. */
  wrapAt?: number;
  language: string;
  copy: ChangesCopy;
  pick?: Pick;
  under?: ReadonlyMap<number, ReactNode>;
  onUnfold?: (gap: GapRow, part: UnfoldPart) => void;
  /** Present where lines can be commented on. */
  onPointerDown?: PointerEventHandler<HTMLElement>;
};

/**
 * One file's rows, in pieces. Lines that are not wrapped move sideways together, both columns of the split
 * layout with them, by one scroller that stays at the bottom of the view while the file is read.
 */
export function DiffLines({ rows, mode, wrapAt, language, copy, pick, under, onUnfold, onPointerDown }: Props) {
  const body = useRef<HTMLDivElement>(null);
  const sideways = useRef<HTMLDivElement | null>(null);
  // The next scroller starts at the left again; lines still moved by the last one would look empty.
  const holdSideways = useCallback((scroller: HTMLDivElement | null) => {
    sideways.current = scroller;
    if (!scroller) body.current?.style.removeProperty("--shift");
  }, []);
  const pieces = useMemo(() => Array.from({ length: Math.ceil(rows.rows.length / PIECE) }, (_, index) => {
    const from = index * PIECE;
    const to = Math.min(rows.rows.length, from + PIECE);
    return { from, to, height: heightOf(rows.rows, from, to, wrapAt) };
  }), [rows, wrapAt]);
  const first = pick ? Math.min(pick.from, pick.to) : -1;
  const last = pick ? Math.max(pick.from, pick.to) : -1;
  const wrap = wrapAt !== undefined;

  return (
    <div
      ref={body}
      className={`diff-lines${wrap ? " is-wrapped" : ""}${onPointerDown ? " can-comment" : ""}`}
      style={{ "--digits": rows.digits, "--columns": rows.columns } as CSSProperties}
      onPointerDown={(event) => {
        // Text selection in the split layout stays in the column it starts in.
        const side = (event.target as Element).closest<HTMLElement>("[data-side]")?.dataset.side;
        if (side) event.currentTarget.dataset.selecting = side;
        onPointerDown?.(event);
      }}
      onWheel={wrap ? undefined : (event) => {
        if (sideways.current && Math.abs(event.deltaX) > Math.abs(event.deltaY)) sideways.current.scrollLeft += event.deltaX;
      }}
    >
      {pieces.map(({ from, to, height }) => {
        const inside = under && [...under].filter(([row]) => row >= from && row < to);
        const picked = last >= from && first < to;
        return (
          <DiffPiece
            key={from} file={rows} from={from} to={to} height={height} mode={mode} language={language} copy={copy}
            under={inside?.length ? new Map(inside) : undefined}
            pickFrom={picked ? first : -1} pickTo={picked ? last : -1} pickSide={picked ? pick?.side : undefined}
            onUnfold={onUnfold}
          />
        );
      })}
      {!wrap && (
        <div ref={holdSideways} className="diff-sideways" onScroll={(event) => body.current?.style.setProperty("--shift", `${-event.currentTarget.scrollLeft}px`)}>
          <span />
        </div>
      )}
    </div>
  );
}
