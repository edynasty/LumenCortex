import { useEffect, useState } from "react";
import { highlight, peekHighlight, type HighlightedLines } from "../../lib/highlight";

/**
 * The code's highlighted lines once Shiki has them (lib/highlight.ts); `undefined` until then and
 * whenever the code is shown plain. A result computed before paints at once.
 */
export function useHighlight(code: string, language: string): HighlightedLines | undefined {
  const [state, setState] = useState(() => ({ code, language, lines: peekHighlight(code, language) }));
  const current = state.code === code && state.language === language ? state.lines : peekHighlight(code, language);
  useEffect(() => {
    let live = true;
    setState({ code, language, lines: peekHighlight(code, language) });
    void highlight(code, language).then((lines) => { if (live) setState({ code, language, lines }); });
    return () => { live = false; };
  }, [code, language]);
  return current;
}
