import { useEffect, useRef, useState } from "react";
import { canHighlight, progressiveHighlight, type HighlightedLines, type ProgressiveHighlight } from "../../lib/highlight";

type Growing = { language: string; source: string[]; document: ProgressiveHighlight };

/**
 * The colours of code that is still being written: each line gets its own when it is complete, and no line
 * is read twice. The last line, still open, has none. What is there stays when the writing ends, until the
 * finished block has its colours.
 */
export function useGrowingHighlight(lines: readonly string[], language: string, writing: boolean): HighlightedLines | undefined {
  const growing = useRef<Growing>();
  const [, setDone] = useState(0);
  useEffect(() => {
    if (!writing || !canHighlight(language)) return;
    let live = true;
    let state = growing.current;
    const complete = lines.length - 1;
    // Another language is known only once the fence's first line is whole.
    if (!state || state.language !== language || state.source.length > complete) {
      const source: string[] = [];
      state = growing.current = { language, source, document: progressiveHighlight(source, language) };
    }
    if (state.source.length === complete) return;
    for (let index = state.source.length; index < complete; index += 1) state.source.push(lines[index]);
    const { document } = state;
    // A grammar that fails to load leaves the code plain.
    document.upTo(Infinity).then(() => { if (live) setDone(document.lines.length); }, () => undefined);
    return () => { live = false; };
  }, [lines, language, writing]);
  return growing.current?.document.lines;
}
