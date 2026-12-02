import type { CSSProperties, ReactNode } from "react";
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
 * One line: Shiki's tokens in both themes, or the plain text while there are none. `mark`, a [start, end)
 * range of the text, is wrapped in one <mark> across the tokens it cuts (a diff's changed words).
 */
export function HighlightedLine({ text, tokens, mark }: { text: string; tokens?: HighlightToken[]; mark?: readonly [number, number] }) {
  const pieces: Piece[] = tokens ? tokens.map((token) => ({ content: token.content, token })) : [{ content: text }];
  if (!mark || mark[1] <= mark[0]) return <>{pieces.map(render)}</>;
  const [start, end] = mark;
  const parts: [Piece[], Piece[], Piece[]] = [[], [], []];
  let at = 0;
  for (const piece of pieces) {
    const from = at;
    at += piece.content.length;
    const cuts = [from, Math.min(Math.max(start, from), at), Math.min(Math.max(end, from), at), at];
    for (let part = 0; part < 3; part++) {
      if (cuts[part + 1] > cuts[part]) parts[part].push({ ...piece, content: piece.content.slice(cuts[part] - from, cuts[part + 1] - from) });
    }
  }
  return (
    <>
      {parts[0].map(render)}
      <mark className="diff-word">{parts[1].map(render)}</mark>
      {parts[2].map(render)}
    </>
  );
}
