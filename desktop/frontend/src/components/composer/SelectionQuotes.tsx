import { quoteLines, shortRevision, type EditorSelectionQuote } from "../../app/hooks/useEditorSelectionQuotes";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";

export type QuoteChips = {
  items: readonly EditorSelectionQuote[];
  onRemove: (id: string) => void;
};

/**
 * ⌘L's editor selection excerpts as chips above the composer input (DT-D12). They look apart from file
 * attachments, and the tooltip says what they are: text from the user's editor, sent with the message,
 * not a reference Core recorded.
 */
export function SelectionQuotes({ quotes, labels }: {
  quotes: QuoteChips;
  labels: Pick<AppCopy, "quotes" | "quoteRemove" | "quoteChipTitle">;
}) {
  if (!quotes.items.length) return null;
  return (
    <div className="composer-context composer-quotes" role="list" aria-label={labels.quotes}>
      {quotes.items.map((quote) => {
        const lines = quoteLines(quote);
        const name = `${quote.path}:${lines}`;
        return (
          <span
            className="context-chip is-quote"
            role="listitem"
            key={quote.id}
            title={labels.quoteChipTitle(quote.path, lines, quote.checkoutLabel, shortRevision(quote.revision))}
          >
            <Icon name="quote" size={12} />
            <span>{name}</span>
            <button type="button" aria-label={`${labels.quoteRemove}: ${name}`} onClick={() => quotes.onRemove(quote.id)}>
              <Icon name="close" size={12} />
            </button>
          </span>
        );
      })}
    </div>
  );
}
