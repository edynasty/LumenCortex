/*
 * Agent and approval text as Markdown (CP-F02). `marked`'s GFM lexer parses it (the same marked the
 * VS Code editor packages already ship, so the window loads no second copy); this file only maps its
 * tokens to React elements. Nothing is ever inserted as HTML: raw HTML in the text shows as text, an
 * image shows its description, and a link opens outside the window only for http(s) and mailto. Code
 * fences of any length go to CodeBlock (Shiki).
 */
import { Fragment, memo, useMemo, useRef, type ReactNode } from "react";
import type { Token, Tokens } from "marked";
import { growBlocks, lexMarkdown, NO_BLOCKS, visibleBlocks } from "../../lib/live-reply-markdown";
import { words } from "../../lib/live-reply-pace";
import { CodeBlock } from "./CodeBlock";
import "./markdown.css";

type Props = {
  text: string;
  /** The text is still being written: it may end anywhere, and its newest words fade in. */
  writing?: boolean;
};

/** Of a text that is being written, this many of the last blocks may hold words that are still fading in. */
const FRESH_BLOCKS = 3;

const ENTITIES: Record<string, string> = { "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": "\"", "&#39;": "'" };

/** marked escapes inline text for its own HTML output; React escapes it again, so undo marked's. */
function unescape(text: string): string {
  return text.replace(/&(?:amp|lt|gt|quot|#39);/g, (entity) => ENTITIES[entity] ?? entity);
}

const SAFE_LINK = /^(https?:|mailto:)/i;

/** Opens a link in the system browser (Wails), or a new browser tab outside the app (tests, web preview). */
function openLink(href: string) {
  const runtime = (window as unknown as { runtime?: { BrowserOpenURL?: (url: string) => void } }).runtime;
  if (runtime?.BrowserOpenURL) runtime.BrowserOpenURL(href);
  else window.open(href, "_blank", "noopener,noreferrer");
}

/** `fresh` text is given word by word, so that each word fades in as it is written. */
function plain(text: string, fresh: boolean): ReactNode {
  if (!fresh) return text;
  return words(text).map((word, index) => <span key={index} className="word-in">{word}</span>);
}

function inline(tokens: Token[] | undefined, fresh: boolean, key = "i"): ReactNode[] {
  return (tokens ?? []).map((token, index) => inlineToken(token, fresh, `${key}-${index}`));
}

function inlineToken(token: Token, fresh: boolean, key: string): ReactNode {
  switch (token.type) {
    case "strong":
      return <strong key={key}>{inline(token.tokens, fresh, key)}</strong>;
    case "em":
      return <em key={key}>{inline(token.tokens, fresh, key)}</em>;
    case "del":
      return <del key={key}>{inline(token.tokens, fresh, key)}</del>;
    case "codespan":
      return <code className="thread-inline-code" key={key}>{unescape(token.text)}</code>;
    case "br":
      return <br key={key} />;
    case "link": {
      const link = token as Tokens.Link;
      const children = inline(link.tokens, fresh, key);
      if (!SAFE_LINK.test(link.href.trim())) return <Fragment key={key}>{children}</Fragment>;
      return (
        <a
          key={key}
          className="thread-link"
          href={link.href}
          title={link.title ? unescape(link.title) : link.href}
          onClick={(event) => {
            event.preventDefault();
            openLink(link.href);
          }}
        >
          {children}
        </a>
      );
    }
    case "image":
      return <span key={key} className="thread-image-alt">{unescape((token as Tokens.Image).text)}</span>;
    case "html":
      return <Fragment key={key}>{token.raw}</Fragment>;
    case "text":
    case "escape":
      return "tokens" in token && token.tokens?.length
        ? <Fragment key={key}>{inline(token.tokens, fresh, key)}</Fragment>
        : <Fragment key={key}>{plain(unescape(token.text), fresh)}</Fragment>;
    default:
      return <Fragment key={key}>{"text" in token && typeof token.text === "string" ? unescape(token.text) : token.raw}</Fragment>;
  }
}

function blocks(tokens: Token[], fresh: boolean, key = "b"): ReactNode[] {
  return tokens.map((token, index) => block(token, fresh && index >= tokens.length - 2, `${key}-${index}`));
}

function listItem(item: Tokens.ListItem, fresh: boolean, key: string, loose: boolean): ReactNode {
  // A tight item's text is a bare text token; a loose one's is a paragraph. A nested list is a block.
  const body = item.tokens.map((token, index) => (
    token.type === "text" && !loose
      ? <Fragment key={`${key}-${index}`}>{inline((token as Tokens.Text).tokens ?? [token], fresh, `${key}-${index}`)}</Fragment>
      : block(token, fresh, `${key}-${index}`)
  ));
  return (
    <li key={key} className={item.task ? "is-task" : undefined}>
      {item.task && <input type="checkbox" checked={Boolean(item.checked)} disabled readOnly aria-hidden />}
      {body}
    </li>
  );
}

function block(token: Token, fresh: boolean, key: string, writing = false): ReactNode {
  switch (token.type) {
    case "space":
    case "def":
      return null;
    case "code": {
      const code = token as Tokens.Code;
      return <CodeBlock key={key} code={code.text} language={code.lang?.trim().split(/\s+/)[0]} writing={writing} />;
    }
    case "heading": {
      const heading = token as Tokens.Heading;
      const Tag = `h${Math.min(4, heading.depth)}` as keyof JSX.IntrinsicElements;
      return <Tag key={key}>{inline(heading.tokens, fresh, key)}</Tag>;
    }
    case "paragraph":
      return <p key={key}>{inline((token as Tokens.Paragraph).tokens, fresh, key)}</p>;
    case "text": {
      const text = token as Tokens.Text;
      return <p key={key}>{text.tokens ? inline(text.tokens, fresh, key) : plain(unescape(text.text), fresh)}</p>;
    }
    case "blockquote":
      return <blockquote key={key}>{blocks((token as Tokens.Blockquote).tokens, fresh, key)}</blockquote>;
    case "list": {
      const list = token as Tokens.List;
      const items = list.items.map((item, index) => listItem(item, fresh && index >= list.items.length - 2, `${key}-${index}`, list.loose));
      if (!list.ordered) return <ul key={key}>{items}</ul>;
      return <ol key={key} start={typeof list.start === "number" && list.start !== 1 ? list.start : undefined}>{items}</ol>;
    }
    case "table": {
      const table = token as Tokens.Table;
      const align = (index: number) => table.align[index] ?? undefined;
      return (
        <div key={key} className="thread-table-scroll" tabIndex={0}>
          <table>
            <thead>
              <tr>{table.header.map((cell, index) => <th key={index} style={{ textAlign: align(index) }}>{inline(cell.tokens, fresh, `${key}-h${index}`)}</th>)}</tr>
            </thead>
            <tbody>
              {table.rows.map((row, rowIndex) => (
                <tr key={rowIndex}>
                  {row.map((cell, index) => <td key={index} style={{ textAlign: align(index) }}>{inline(cell.tokens, fresh && rowIndex === table.rows.length - 1, `${key}-${rowIndex}-${index}`)}</td>)}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    }
    case "hr":
      return <hr key={key} />;
    case "html":
      return <p key={key} className="thread-raw-html">{token.raw.trim()}</p>;
    default:
      return <p key={key}>{token.raw}</p>;
  }
}

const Block = memo(function Block({ token, fresh, writing }: { token: Token; fresh: boolean; writing: boolean }) {
  return <>{block(token, fresh, "b", writing)}</>;
});

export function Markdown({ text, writing = false }: Props) {
  // A growing text parses only its end again; what is closed keeps its tokens and is not drawn again.
  const grown = useRef(NO_BLOCKS);
  const tokens = useMemo(() => {
    if (!writing) return visibleBlocks(lexMarkdown(text));
    grown.current = growBlocks(grown.current, text);
    return [...grown.current.closed, ...grown.current.tail];
  }, [text, writing]);
  return (
    <div className="thread-markdown">
      {tokens.map((token, index) => (
        <Block key={index} token={token} fresh={writing && index >= tokens.length - FRESH_BLOCKS} writing={writing && index === tokens.length - 1} />
      ))}
    </div>
  );
}
