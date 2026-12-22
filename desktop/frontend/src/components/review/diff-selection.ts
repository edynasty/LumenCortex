import type { EditorSelection } from "../../app/hooks/useEditorSelectionQuotes";

/**
 * ⌘L in a diff editor (CP-F09): the selection's lines on the new side, the file as it is on disk, as an
 * editor selection to quote. Whole lines, from the first selected new-side line through the last one
 * adjacent to it: deleted lines are not in the file and a gap between hunks ends the quote, so its line
 * numbers always name the text it holds. The diff carries no file revision, so none is claimed (""),
 * and null when the selection holds no new-side line or the diff did not offer itself for quoting.
 */
export function diffSelectionIn(root: Element): EditorSelection | null {
  const view = root.querySelector<HTMLElement>("[data-diff-quote]");
  const selection = typeof window === "undefined" ? null : window.getSelection();
  if (!view || !selection || selection.isCollapsed || selection.rangeCount === 0) return null;
  const range = selection.getRangeAt(0);
  if (!view.contains(range.commonAncestorContainer)) return null;
  const lines: string[] = [];
  let startLine = 0;
  for (const element of view.querySelectorAll<HTMLElement>("[data-new-line]")) {
    if (!range.intersectsNode(element)) continue;
    const line = Number(element.dataset.newLine);
    if (startLine && line !== startLine + lines.length) break;
    if (!startLine) startLine = line;
    lines.push(lineText(element));
  }
  if (!startLine) return null;
  return { path: view.dataset.diffQuote ?? "", revision: "", startLine, endLine: startLine + lines.length - 1, text: lines.join("\n") };
}

/** A rendered line's code without the unified view's +/space prefix. */
function lineText(element: HTMLElement): string {
  const code = element.querySelector("code");
  if (!code) return "";
  const prefix = code.querySelector(".diff-prefix")?.textContent ?? "";
  return (code.textContent ?? "").slice(prefix.length);
}
