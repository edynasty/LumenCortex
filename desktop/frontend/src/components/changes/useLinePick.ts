import { useEffect, useRef, type PointerEvent as ReactPointerEvent } from "react";
import type { Side } from "./comments";
import type { Pick } from "./DiffPiece";

/** The row and side under a point, inside `body`. */
function spotAt(body: Element, target: Element | null): { row: number; side?: Side } | undefined {
  const row = target?.closest<HTMLElement>("[data-row]");
  if (!row || !body.contains(row)) return undefined;
  return { row: Number(row.dataset.row), side: target?.closest<HTMLElement>("[data-side]")?.dataset.side as Side | undefined };
}

/**
 * Picking lines in the gutter: press and drag over the line numbers, or shift-press to stretch the last
 * pick. In the split layout a pick stays on the side it began on.
 */
export function useLinePick({ last, onPick, onDone }: {
  /** The pick a shift-press stretches. */
  last?: Pick;
  onPick: (pick: Pick) => void;
  onDone: (pick: Pick) => void;
}) {
  const stop = useRef<() => void>();
  useEffect(() => () => stop.current?.(), []);

  return (event: ReactPointerEvent<HTMLElement>) => {
    const body = event.currentTarget;
    const target = event.target as Element;
    // Text selection in the split layout stays in the column it starts in.
    const side = target.closest<HTMLElement>("[data-side]")?.dataset.side;
    if (side) body.dataset.selecting = side;
    if (event.button !== 0 || !target.closest(".diff-num")) return;
    const spot = spotAt(body, target);
    if (!spot) return;
    event.preventDefault();
    const stretch = event.shiftKey && last && last.side === spot.side;
    let pick: Pick = { from: stretch ? last.from : spot.row, to: spot.row, side: spot.side };
    onPick(pick);
    const move = (moved: PointerEvent) => {
      const over = spotAt(body, document.elementFromPoint?.(moved.clientX, moved.clientY) ?? null);
      if (!over || over.row === pick.to) return;
      pick = { ...pick, to: over.row };
      onPick(pick);
    };
    const end = () => {
      stop.current?.();
      onDone(pick);
    };
    stop.current = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", end);
      window.removeEventListener("pointercancel", end);
      stop.current = undefined;
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", end);
    window.addEventListener("pointercancel", end);
  };
}
