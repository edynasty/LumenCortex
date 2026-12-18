import { Check, Copy } from "lucide-react";
import { createContext, useContext, useMemo, useState } from "react";
import { copyText } from "../../lib/clipboard";
import { fill } from "../../lib/i18n/fill";
import { normalizeLanguage } from "../../lib/code-language";
import { HighlightedLine } from "../code/HighlightedLine";
import { useHighlight } from "../code/useHighlight";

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
};

export function CodeBlock({ code, language }: Props) {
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
  const highlighted = useHighlight(text, normalizedLanguage);
  const foldable = lines.length > CODE_FOLD_LINES;
  const shown = foldable && !expanded ? lines.slice(0, CODE_FOLD_LINES) : lines;
  const copyLabel = copied ? labels.copied : labels.copy;

  return (
    <div className={`thread-code-block${foldable && !expanded ? " is-folded" : ""}`}>
      <div className="thread-code-head">
        <span>{language?.trim() || normalizedLanguage}</span>
        <button type="button" className="thread-code-copy" onClick={copy} aria-label={copyLabel} title={copyLabel}>
          {copied ? <Check size={12} aria-hidden /> : <Copy size={12} aria-hidden />}
          <span aria-hidden>{copyLabel}</span>
        </button>
      </div>
      <pre style={{ ["--gutter" as string]: `${String(lines.length).length}ch` }}><code data-language={normalizedLanguage} data-highlighted={highlighted ? "true" : undefined}>
        {shown.map((line, index) => (
          <span className="thread-code-line" key={index} data-line={index + 1}>
            <HighlightedLine text={line} tokens={highlighted?.[index]} />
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
