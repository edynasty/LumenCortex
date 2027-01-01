import { useEffect, useMemo, useState } from "react";
import { highlight, peekHighlight, type HighlightedLines } from "../../lib/highlight";

/**
 * The code's highlighted lines once Shiki has them (lib/highlight.ts); `undefined` until then and
 * whenever the code is shown plain. A result computed before paints at once.
 */
export function useHighlight(code: string | undefined, language: string): HighlightedLines | undefined {
  const [state, setState] = useState<{ code: string; language: string; lines: HighlightedLines }>();
  const cached = useMemo(() => code === undefined ? undefined : peekHighlight(code, language), [code, language]);
  useEffect(() => {
    if (code === undefined || cached) {
      setState(undefined);
      return;
    }
    let live = true;
    void highlight(code, language, () => live).then((lines) => {
      if (live) setState(lines ? { code, language, lines } : undefined);
    });
    return () => { live = false; };
  }, [code, language, cached]);
  return state && state.code === code && state.language === language ? state.lines : cached;
}
