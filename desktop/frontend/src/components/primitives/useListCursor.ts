import { useRef, useState, type MouseEvent } from "react";

/**
 * The highlighted row of a picker list (the ⌘K palette, Go to File): a keyboard cursor the pointer
 * also moves. Enter runs the row it shows, always:
 *
 * - A new list (`list` changes: the query narrowed it, results arrived) starts again at its first row
 *   in the same render, so there is no moment, and no key press, with the new list and the old row.
 * - The cursor never points past the end of the list: a list that shrinks under it (its entries are
 *   props that change while it is open) moves it to the last row.
 * - The pointer moves it only when the pointer moves. Rows laid out under a still pointer (typing
 *   narrows the list) get mouse events too, an enter, and in WebKit a move at the same spot; they
 *   must not take the row from the keyboard. The first move only notes where the pointer is.
 */
export function useListCursor(count: number, list: unknown) {
  const [state, setState] = useState({ list, index: 0 });
  let index = state.index;
  if (!Object.is(state.list, list)) {
    // React's pattern for state that follows a prop: set during render, applied before paint.
    index = 0;
    setState({ list, index: 0 });
  }
  const cursor = count === 0 ? -1 : Math.min(index, count - 1);
  const pointer = useRef<{ x: number; y: number } | null>(null);

  const setCursor = (next: number) => setState((current) => (current.index === next ? current : { ...current, index: next }));
  return {
    /** The highlighted row, -1 for an empty list. */
    cursor,
    /** One row down or up, stopping at the ends. */
    step: (by: 1 | -1) => setCursor(Math.max(0, Math.min(count - 1, cursor + by))),
    /** A row's `onMouseMove`. */
    pointerMove: (row: number) => (event: MouseEvent) => {
      const last = pointer.current;
      pointer.current = { x: event.clientX, y: event.clientY };
      if (last && (last.x !== event.clientX || last.y !== event.clientY)) setCursor(row);
    },
  };
}
