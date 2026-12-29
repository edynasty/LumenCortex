import { Fragment, type CSSProperties, type ReactNode } from "react";
import type { HighlightToken } from "../../lib/highlight";

type Piece = { content: string; token?: HighlightToken };

function render(piece: Piece, key: number): ReactNode {
  const { token, content } = piece;
  if (!token || (!token.light && !token.dark && !token.italic && !token.bold)) return content;
  const style = { "--hl-light": token.light, "--hl-dark": token.dark } as CSSProperties;
  const className = `hl${token.light || token.dark ? " has-color" : ""}${token.italic ? " is-italic" : ""}${token.bold ? " is-bold" : ""}`;
  return <span key={key} className={className} style={style}>{content}</span>;
}

/**
 * One line: Shiki's tokens in both themes, or the plain text while there are none. `marks`, [start, end)
 * ranges of the text in order, are each wrapped in one <mark> across the tokens they cut (a diff's
 * changed words).
 */
export function HighlightedLine({ text, tokens, marks }: { text: string; tokens?: HighlightToken[]; marks?: readonly (readonly [number, number])[] }) {
  const pieces: Piece[] = tokens ? tokens.map((token) => ({ content: token.content, token })) : [{ content: text }];
  if (!marks || marks.length === 0) return <>{pieces.map(render)}</>;
  const out: ReactNode[] = [];
  // Where the walk stands: in the text, in the pieces and inside the piece.
  let position = 0;
  let next = 0;
  let rest = 0;
  /** The pieces up to `end`, cut there. */
  const until = (end: number): ReactNode[] => {
    const taken: ReactNode[] = [];
    for (let at = position; at < end && next < pieces.length;) {
      const piece = pieces[next];
      const content = piece.content.slice(rest, rest + end - at);
      taken.push(render({ ...piece, content }, taken.length));
      at += content.length;
      rest += content.length;
      if (rest >= piece.content.length) {
        next += 1;
        rest = 0;
      }
    }
    position = end;
    return taken;
  };
  marks.forEach(([start, end], index) => {
    out.push(<Fragment key={`t${index}`}>{until(start)}</Fragment>);
    out.push(<mark key={`m${index}`} className="diff-word">{until(end)}</mark>);
  });
  return <>{out}{until(Infinity)}</>;
}
