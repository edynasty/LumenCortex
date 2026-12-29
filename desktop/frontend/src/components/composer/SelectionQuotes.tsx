import { useId, useState } from "react";
import {
  quoteLines,
  shortRevision,
  type EditorSelectionQuote,
  type QuoteStatus,
  type QuoteTarget,
} from "../../app/hooks/useEditorSelectionQuotes";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { useLingering } from "./useLingering";

export type QuoteChips = {
  items: readonly EditorSelectionQuote[];
  /** Where the composer would send them (CP-F03). */
  target: QuoteTarget;
  status: (quote: EditorSelectionQuote) => QuoteStatus;
  onRemove: (id: string) => void;
  /** Confirms a quote from another checkout for `target`, and only for it. */
  onConfirm: (id: string) => void;
  /** Shows the quoted lines in the IDE, in the checkout they were read in (CP-F09); absent where nothing can. */
  onJump?: (quote: EditorSelectionQuote) => void;
};

type Labels = Pick<AppCopy,
  | "quotes" | "quoteRemove" | "quoteChipTitle" | "quotePreview" | "quoteSourceLine" | "quoteTruncatedNote"
  | "quoteMismatch" | "quoteMismatchHint" | "quoteForeign" | "quoteConfirm" | "quoteConfirmed" | "quotePending" | "quoteJump">;

/**
 * ⌘L's editor selection excerpts as chips above the composer input (DT-D12). They look apart from file
 * attachments, and say what they are: text from the user's editor, sent with the message, not a
 * reference Core recorded. A chip opens a read-only preview of exactly what is sent. A quote from
 * another checkout than the conversation's is marked and waits for the user's confirmation; one from
 * another project can only be removed (CP-F03).
 */
export function SelectionQuotes({ quotes, labels }: { quotes: QuoteChips; labels: Labels }) {
  const [openId, setOpenId] = useState<string | null>(null);
  const previewId = useId();
  const chips = useLingering(quotes.items, (quote) => quote.id);
  const open = quotes.items.find((quote) => quote.id === openId);
  const pending = quotes.items.filter((quote) => {
    const status = quotes.status(quote);
    return status === "mismatch" || status === "foreign";
  }).length;
  return (
    <Fold open={quotes.items.length > 0} className="composer-quote-area">
      <div className="composer-context composer-quotes" role="list" aria-label={labels.quotes}>
        {chips.map(({ item: quote, leaving }) => {
          const lines = quoteLines(quote);
          const name = `${quote.path}:${lines}`;
          const status = quotes.status(quote);
          const shown = quote.id === openId;
          return (
            <span
              className={`context-chip is-quote is-${status}`}
              role="listitem"
              key={quote.id}
              data-state={leaving ? "closed" : "open"}
              aria-hidden={leaving || undefined}
              title={labels.quoteChipTitle(quote.path, lines, quote.checkoutLabel, shortRevision(quote.revision))}
            >
              <button
                type="button"
                className="quote-chip-open"
                disabled={leaving}
                aria-label={labels.quotePreview(name)}
                aria-expanded={shown}
                aria-controls={shown ? previewId : undefined}
                onClick={() => setOpenId(shown ? null : quote.id)}
              >
                <Icon name={status === "mismatch" || status === "foreign" ? "stale" : "quote"} size={12} />
                <span>{name}</span>
              </button>
              <button type="button" disabled={leaving} aria-label={`${labels.quoteRemove}: ${name}`} onClick={() => quotes.onRemove(quote.id)}>
                <Icon name="close" size={12} />
              </button>
            </span>
          );
        })}
      </div>
      {pending > 0 && !open ? <p className="composer-quote-pending" role="status">{labels.quotePending(pending)}</p> : null}
      {open ? <QuotePreview id={previewId} quote={open} quotes={quotes} labels={labels} onClose={() => setOpenId(null)} /> : null}
    </Fold>
  );
}

function QuotePreview({ id, quote, quotes, labels, onClose }: {
  id: string;
  quote: EditorSelectionQuote;
  quotes: QuoteChips;
  labels: Labels;
  onClose: () => void;
}) {
  const status = quotes.status(quote);
  return (
    <section id={id} className={`composer-quote-preview is-${status}`} aria-label={labels.quotePreview(`${quote.path}:${quoteLines(quote)}`)}>
      <header>
        <span className="quote-preview-path">{quote.path}:{quoteLines(quote)}</span>
        <span className="quote-preview-source">{labels.quoteSourceLine(quote.checkoutLabel, shortRevision(quote.revision))}</span>
      </header>
      {status === "foreign" ? <p className="quote-preview-warning" role="alert">{labels.quoteForeign}</p> : null}
      {status === "mismatch" || status === "confirmed" ? (
        <div className="quote-preview-warning" role={status === "mismatch" ? "alert" : undefined}>
          <p>{labels.quoteMismatch(quote.checkoutLabel, quotes.target.label)}</p>
          {status === "mismatch" ? (
            <>
              <p className="quote-preview-hint">{labels.quoteMismatchHint}</p>
              <button type="button" className="quote-preview-confirm" onClick={() => quotes.onConfirm(quote.id)}>{labels.quoteConfirm}</button>
            </>
          ) : <p className="quote-preview-hint">{labels.quoteConfirmed}</p>}
        </div>
      ) : null}
      <pre className="quote-preview-code" tabIndex={0}><code>{quote.snippet}</code></pre>
      {quote.truncated ? <p className="quote-preview-hint">{labels.quoteTruncatedNote}</p> : null}
      <footer>
        {/* Another project's checkout is not this window's to open (CP-F03). */}
        {quotes.onJump && status !== "foreign" ? <button type="button" onClick={() => quotes.onJump?.(quote)}>{labels.quoteJump}</button> : null}
        <button type="button" onClick={() => { quotes.onRemove(quote.id); onClose(); }}>{labels.quoteRemove}</button>
      </footer>
    </section>
  );
}
