import { createContext, useContext, useMemo, useState } from "react";
import { copyText } from "../../lib/clipboard";
import { fill } from "../../lib/i18n/fill";
import { normalizeLanguage } from "../../lib/code-language";
import { canHighlight, withinHighlightBudget } from "../../lib/highlight";
import { HighlightedLine } from "../code/HighlightedLine";
import { useHighlight } from "../code/useHighlight";
import { Icon } from "../primitives/Icon";
import { useGrowingHighlight } from "./useGrowingHighlight";

/** A code block's words, in the window's language (CP-F11). */
export type CodeBlockLabels = {
  copy: string;
  copied: string;
  /** "{n}" is the block's line count. */
  showAll: string;
  showLess: string;
};

// The thread provides these; Markdown is rendered in a few places that have no labels of their own.
export const CodeBlockLabelsContext = createContext<CodeBlockLabels>({
  copy: "Copy",
  copied: "Copied",
  showAll: "Show all {n} lines",
  showLess: "Show less",
});

/** A longer block opens folded to this many lines: the transcript scrolls, the block does not (CP-F11). */
export const CODE_FOLD_LINES = 30;

type Props = {
  code: string;
  language?: string;
  /** The block is still being written: a long one shows its last lines, at the height it will fold to. */
  writing?: boolean;
};

export function CodeBlock({ code, language, writing = false }: Props) {
  const labels = useContext(CodeBlockLabelsContext);
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState(false);

  async function copy() {
    if (!(await copyText(code))) return;
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  }

  const normalizedLanguage = normalizeLanguage(language);
  const text = useMemo(() => code.replace(/\r\n/g, "\n").replace(/\n$/, ""), [code]);
  const lines = useMemo(() => text.split("\n"), [text]);
  const foldable = lines.length > CODE_FOLD_LINES;
  const folded = foldable && !expanded;
  const first = folded && writing ? lines.length - CODE_FOLD_LINES : 0;
  const shown = folded ? lines.slice(first, first + CODE_FOLD_LINES) : lines;
  const eligible = canHighlight(normalizedLanguage) && withinHighlightBudget(text, lines.length);
  const growing = useGrowingHighlight(lines, eligible ? normalizedLanguage : undefined, writing);
  // The preview has its own cache key. A writing block instead needs the grammar state up to its tail.
  const visible = !eligible || writing ? undefined : folded ? shown.join("\n") : text;
  const highlighted = useHighlight(visible, normalizedLanguage) ?? growing;
  const copyLabel = copied ? labels.copied : labels.copy;

  return (
    <div className={`thread-code-block${folded ? " is-folded" : ""}${first ? " is-writing" : ""}`}>
      <div className="thread-code-head">
        <span>{language?.trim() || normalizedLanguage}</span>
        <button type="button" className="thread-code-copy" onClick={copy} aria-label={copyLabel} title={copyLabel}>
          <span className="mark-swap" key={copied ? "done" : "copy"}><Icon name={copied ? "checkmark" : "copy"} size={12} /></span>
          <span aria-hidden>{copyLabel}</span>
        </button>
      </div>
      <pre style={{ ["--gutter" as string]: `${String(lines.length).length}ch` }}><code data-language={normalizedLanguage} data-highlighted={highlighted ? "true" : undefined}>
        {shown.map((line, index) => (
          <span className="thread-code-line" key={first + index} data-line={first + index + 1}>
            <HighlightedLine text={line} tokens={highlighted?.[first + index]} />
            {"\n"}
          </span>
        ))}
      </code></pre>
      {foldable && (
        <button type="button" className="thread-code-fold" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {expanded ? labels.showLess : fill(labels.showAll, { n: lines.length })}
        </button>
      )}
    </div>
  );
}
