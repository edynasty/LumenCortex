import { useRef, type HTMLAttributes, type PointerEvent } from "react";
import { useGlide } from "./useGlide";
import { useMark } from "./useMark";

type Props = HTMLAttributes<HTMLDivElement> & {
  /** Finds the rows: the one under the pointer is highlighted. */
  row: string;
  /** Finds the row that is the current one, if the list has one. */
  current?: string;
};

/**
 * A list with one highlight that glides to the row under the pointer, and one that travels to the
 * current row. The rows draw neither themselves. It wraps the rows, inside the scroller.
 */
export function GlideList({ row, current, className = "", children, onPointerMove, onPointerLeave, ...rest }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const fill = useRef<HTMLSpanElement>(null);
  const mark = useRef<HTMLSpanElement>(null);
  // With no current row to find, the selector finds nothing and the mark stays hidden.
  useMark(box, mark, current ?? ":scope > .glide-none");
  const { over, point } = useGlide(box, fill, current);

  return (
    <div
      {...rest}
      ref={box}
      className={`glide-list ${className}`.trim()}
      onPointerMove={(event: PointerEvent<HTMLDivElement>) => {
        onPointerMove?.(event);
        if (event.pointerType === "touch") return;
        const target = (event.target as Element).closest(row);
        const inside = target && box.current?.contains(target) ? target : null;
        if (inside !== over.current) point(inside);
      }}
      onPointerLeave={(event: PointerEvent<HTMLDivElement>) => {
        onPointerLeave?.(event);
        point(null);
      }}
    >
      <span ref={mark} className="glide-mark" aria-hidden="true" />
      <span ref={fill} className="glide-fill" aria-hidden="true" />
      {children}
    </div>
  );
}
