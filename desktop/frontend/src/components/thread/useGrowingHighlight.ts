import { useEffect, useReducer, useRef } from "react";
import { progressiveHighlight, type HighlightedLines, type ProgressiveHighlight } from "../../lib/highlight";

type Growing = { language: string; source: string[]; document: ProgressiveHighlight };

/**
 * The colours of code that is still being written: each line gets its own when it is complete, and no line
 * is read twice. The last line, still open, has none. What is there stays when the writing ends, until the
 * finished block has its colours.
 */
export function useGrowingHighlight(lines: readonly string[], language: string | undefined, writing: boolean): HighlightedLines | undefined {
  const growing = useRef<Growing>();
  const [, redraw] = useReducer((revision: number) => revision + 1, 0);
  const complete = lines.length - 1;
  const previous = growing.current;
  // A replacement at the same position must never paint the previous answer's text.
  const current = previous && previous.language === language && previous.source.length <= complete
    && previous.source.every((line, index) => line === lines[index]) ? previous : undefined;
  useEffect(() => {
    if (!writing || !language || !complete) {
      growing.current = undefined;
      return;
    }
    let state = current;
    if (!state) {
      const source: string[] = [];
      state = growing.current = { language, source, document: progressiveHighlight(source, language) };
    }
    const { source, document } = state;
    if (document.lines.length === complete) return;
    for (let index = source.length; index < complete; index += 1) source.push(lines[index]);
    // Rejoin pending work even when only the open line changed and the previous effect was cancelled.
    let live = true;
    document.upTo(complete - 1, () => live).then(() => { if (live) redraw(); }, () => undefined);
    return () => { live = false; };
  }, [lines, language, writing]);
  return current?.document.lines.length ? current.document.lines : undefined;
}
