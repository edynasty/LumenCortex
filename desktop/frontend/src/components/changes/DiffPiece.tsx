import { memo, useEffect, useReducer, useRef, type ReactNode } from "react";
import { HighlightedLine } from "../code/HighlightedLine";
import { Icon } from "../primitives/Icon";
import type { ChangesCopy } from "./changes-copy";
import { coloursOf, paint } from "./colours";
import type { Side } from "./comments";
import { useNear } from "./near";
import type { DiffLine } from "./patch";
import { isGap, MAX_DRAWN, UNFOLD_STEP, type DiffMode, type FileRows, type GapRow, type LineRow, type UnfoldPart } from "./rows";
import { wordMarks, type Span } from "./words";

/** Rows picked for a comment, or the change the keyboard stands on. */
export type Pick = { from: number; to: number; side?: Side };

type Props = {
  file: FileRows;
  from: number;
  to: number;
  /** The room held for the rows until they are drawn. */
  height: number;
  mode: DiffMode;
  language: string;
  copy: ChangesCopy;
  /** What stands under a row: a comment, or the box one is written in. */
  under?: ReadonlyMap<number, ReactNode>;
  pickFrom: number;
  pickTo: number;
  pickSide?: Side;
  /** Absent where the file's text cannot be read: the gaps only say how much is left out. */
  onUnfold?: (gap: GapRow, part: UnfoldPart) => void;
};

const marks = new WeakMap<DiffLine, { partner: DiffLine; spans: readonly Span[] }>();

function marksOf(line: DiffLine, partner: DiffLine | undefined): readonly Span[] | undefined {
  if (!partner) return undefined;
  const known = marks.get(line);
  if (known?.partner === partner) return known.spans;
  const found = line.kind === "delete" ? wordMarks(line.text, partner.text) : wordMarks(partner.text, line.text);
  const [before, after] = line.kind === "delete" ? [line, partner] : [partner, line];
  marks.set(before, { partner: after, spans: found?.before ?? [] });
  marks.set(after, { partner: before, spans: found?.after ?? [] });
  return marks.get(line)?.spans;
}

function Code({ line, file, copy }: { line: DiffLine; file: FileRows; copy: ChangesCopy }) {
  const partner = file.partner.get(line);
  const clipped = line.text.length > MAX_DRAWN;
  const notes = [
    clipped && copy.moreChars(line.text.length - MAX_DRAWN),
    // Only the line endings differ: without a word the two lines would look the same.
    partner && partner.text === line.text && partner.cr !== line.cr && (line.cr ? "CRLF" : "LF"),
    line.noEol && copy.noEol,
  ].filter(Boolean).join(" · ");
  return (
    <code>
      <span className="diff-text" data-note={notes || undefined}>
        <HighlightedLine text={clipped ? line.text.slice(0, MAX_DRAWN) : line.text} tokens={clipped ? undefined : coloursOf(line)} marks={clipped ? undefined : marksOf(line, partner)} />
      </span>
    </code>
  );
}

const KIND = { context: "", add: " is-add", delete: " is-del" } as const;

function UnifiedRow({ row, index, picked, file, copy }: { row: LineRow; index: number; picked: boolean; file: FileRows; copy: ChangesCopy }) {
  const line = (row.right ?? row.left)!;
  return (
    <div className={`diff-row${KIND[line.kind]}${picked ? " is-picked" : ""}`} data-row={index} data-new-line={line.newLine}>
      <span className="diff-num is-old">{line.oldLine}</span>
      <span className="diff-num is-new">{line.newLine}</span>
      <Code line={line} file={file} copy={copy} />
    </div>
  );
}

function SplitCell({ line, side, picked, file, copy }: { line?: DiffLine; side: Side; picked: boolean; file: FileRows; copy: ChangesCopy }) {
  if (!line) return <div className="diff-cell is-none" data-side={side} />;
  return (
    <div className={`diff-cell${KIND[line.kind]}${picked ? " is-picked" : ""}`} data-side={side} data-new-line={side === "new" ? line.newLine : undefined}>
      <span className="diff-num">{side === "old" ? line.oldLine : line.newLine}</span>
      <Code line={line} file={file} copy={copy} />
    </div>
  );
}

function Gap({ gap, index, copy, onUnfold }: { gap: GapRow; index: number; copy: ChangesCopy; onUnfold?: Props["onUnfold"] }) {
  const count = gap.to === undefined ? undefined : gap.to - gap.from + 1;
  const words = count === undefined ? copy.unfoldRest : onUnfold ? copy.unfold(count) : copy.folded(count);
  const steps = onUnfold && (count === undefined || count > UNFOLD_STEP);
  return (
    <div className="diff-gap" data-row={index}>
      <span className="diff-gap-steps">
        {steps && gap.gap > 1 && (
          <button type="button" className="diff-gap-step" aria-label={copy.unfoldDown} title={copy.unfoldDown} onClick={() => onUnfold(gap, "down")}><Icon name="moveDown" size={12} /></button>
        )}
        {steps && !gap.tail && (
          <button type="button" className="diff-gap-step" aria-label={copy.unfoldUp} title={copy.unfoldUp} onClick={() => onUnfold(gap, "up")}><Icon name="moveUp" size={12} /></button>
        )}
      </span>
      {onUnfold
        ? <button type="button" className="diff-gap-all" onClick={() => onUnfold(gap, "all")}>{words}</button>
        : <span className="diff-gap-all">{words}</span>}
      {gap.section && <span className="diff-gap-section">{gap.section}</span>}
    </div>
  );
}

/** A stretch of a file's rows: drawn while it is near the view, an empty box of its height otherwise. */
export const DiffPiece = memo(function DiffPiece({ file, from, to, height, mode, language, copy, under, pickFrom, pickTo, pickSide, onUnfold }: Props) {
  const box = useRef<HTMLDivElement>(null);
  // A box someone may be writing in stays, however far they scroll.
  const drawnHeight = useRef<{ file: FileRows; expected: number; height: number }>();
  const near = useNear(box, (element) => { drawnHeight.current = { file, expected: height, height: element.offsetHeight }; }) || Boolean(under?.size);
  const [, repaint] = useReducer((n: number) => n + 1, 0);

  useEffect(() => {
    if (!near) return;
    let live = true;
    const bySegment = new Map<number, DiffLine[]>();
    for (const row of file.rows.slice(from, to)) {
      if (isGap(row)) continue;
      const lines = bySegment.get(row.segment) ?? [];
      if (row.left) lines.push(row.left);
      if (row.right && row.right !== row.left) lines.push(row.right);
      bySegment.set(row.segment, lines);
    }
    for (const [segment, lines] of bySegment) {
      void paint(file.segments[segment], lines, language, () => live).then((changed) => { if (changed && live) repaint(); });
    }
    return () => { live = false; };
  }, [near, file, from, to, language]);

  if (!near) {
    const known = drawnHeight.current;
    return <div ref={box} data-piece="" style={{ height: known?.file === file && known.expected === height ? known.height : height }} />;
  }
  const drawn: ReactNode[] = [];
  for (let index = from; index < to; index++) {
    const row = file.rows[index];
    // By its numbers, so a row keeps its element when others are unfolded above it.
    const key = isGap(row) ? `g${row.gap}` : `${row.left?.oldLine ?? ""}:${row.right?.newLine ?? ""}`;
    const picked = index >= pickFrom && index <= pickTo;
    if (isGap(row)) drawn.push(<Gap key={key} gap={row} index={index} copy={copy} onUnfold={onUnfold} />);
    else if (mode === "unified") drawn.push(<UnifiedRow key={key} row={row} index={index} picked={picked} file={file} copy={copy} />);
    else {
      drawn.push(
        <div key={key} className="diff-row is-split" data-row={index}>
          <SplitCell line={row.left} side="old" picked={picked && pickSide !== "new"} file={file} copy={copy} />
          <SplitCell line={row.right} side="new" picked={picked && pickSide !== "old"} file={file} copy={copy} />
        </div>,
      );
    }
    const below = under?.get(index);
    if (below) drawn.push(<div key={`under ${key}`} className="diff-under">{below}</div>);
  }
  return <div ref={box} data-piece="">{drawn}</div>;
});
