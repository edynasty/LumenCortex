import type { CSSProperties } from "react";
import type { HighlightToken } from "../../lib/highlight";

/** One line: Shiki's tokens in both themes, or the plain text while there are none. */
export function HighlightedLine({ text, tokens }: { text: string; tokens?: HighlightToken[] }) {
  if (!tokens) return <>{text}</>;
  return (
    <>
      {tokens.map((token, index) => {
        if (!token.light && !token.dark && !token.italic && !token.bold) return token.content;
        const style = { "--hl-light": token.light, "--hl-dark": token.dark } as CSSProperties;
        const className = `hl${token.light || token.dark ? " has-color" : ""}${token.italic ? " is-italic" : ""}${token.bold ? " is-bold" : ""}`;
        return <span key={index} className={className} style={style}>{token.content}</span>;
      })}
    </>
  );
}
