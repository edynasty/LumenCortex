import { Check, Copy } from "lucide-react";
import { useMemo, useState } from "react";
import { normalizeLanguage } from "../../lib/code-language";
import { HighlightedLine } from "../code/HighlightedLine";
import { useHighlight } from "../code/useHighlight";

type Props = {
  code: string;
  language?: string;
};

export function CodeBlock({ code, language }: Props) {
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      setCopied(false);
    }
  }

  const normalizedLanguage = normalizeLanguage(language);
  const text = useMemo(() => code.replace(/\r\n/g, "\n"), [code]);
  const lines = useMemo(() => text.split("\n"), [text]);
  const highlighted = useHighlight(text, normalizedLanguage);

  return (
    <div className="thread-code-block">
      <div className="thread-code-head">
        <span>{language?.trim() || normalizedLanguage}</span>
        <button type="button" onClick={copy} aria-label="Copy code">
          {copied ? <Check size={12} aria-hidden /> : <Copy size={12} aria-hidden />}
        </button>
      </div>
      <pre><code data-language={normalizedLanguage} data-highlighted={highlighted ? "true" : undefined}>
        {lines.map((line, index) => (
          <span className="thread-code-line" key={index}>
            <HighlightedLine text={line} tokens={highlighted?.[index]} />
            {"\n"}
          </span>
        ))}
      </code></pre>
    </div>
  );
}
