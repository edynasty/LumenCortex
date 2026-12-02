import { render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { parseUnifiedDiff, splitDiffRows } from "./diff";
import { diffSelectionIn } from "./diff-selection";
import { ReviewDiffViewer } from "./ReviewDiffViewer";

const DIFF = [
  "diff --git a/a.go b/a.go",
  "@@ -1,3 +1,3 @@",
  " one",
  "-two",
  "+TWO",
  " three",
  "@@ -10,2 +10,2 @@",
  " ten",
  "+eleven",
].join("\n");

function view(mode: "unified" | "split", quotePath?: string) {
  const lines = parseUnifiedDiff(DIFF);
  return render(
    <ReviewDiffViewer
      loading={false} binary={false} selectedPath="a.go" contentKey="k" mode={mode}
      lines={lines} rows={splitDiffRows(lines)} language="go"
      loadingLabel="" binaryLabel="" loadMoreLabel="" quotePath={quotePath}
    />,
  );
}

/** Selects from the start of the first element holding `from` to the end of the last holding `to`. */
function select(container: HTMLElement, from: string, to: string) {
  const codes = [...container.querySelectorAll("code")];
  const first = codes.find((code) => code.textContent?.endsWith(from));
  const last = [...codes].reverse().find((code) => code.textContent?.endsWith(to));
  const range = document.createRange();
  range.setStart(first!, 0);
  range.setEnd(last!, last!.childNodes.length);
  const selection = window.getSelection()!;
  selection.removeAllRanges();
  selection.addRange(range);
}

afterEach(() => window.getSelection()?.removeAllRanges());

describe("diffSelectionIn (CP-F09)", () => {
  it("quotes the new side's whole lines and claims no revision", () => {
    const { container } = view("unified", "a.go");
    select(container, "one", "three");
    expect(diffSelectionIn(container)).toEqual({ path: "a.go", revision: "", startLine: 1, endLine: 3, text: "one\nTWO\nthree" });
  });

  it("stops at the gap between hunks, so the line numbers name the text", () => {
    const { container } = view("unified", "a.go");
    select(container, "TWO", "eleven");
    expect(diffSelectionIn(container)).toMatchObject({ startLine: 2, endLine: 3, text: "TWO\nthree" });
  });

  it("quotes nothing from deleted lines alone, nor from a diff that is not the file on disk", () => {
    const { container, unmount } = view("unified", "a.go");
    select(container, "two", "two");
    expect(diffSelectionIn(container)).toBeNull();
    unmount();
    const staged = view("unified");
    select(staged.container, "one", "three");
    expect(diffSelectionIn(staged.container)).toBeNull();
  });

  it("reads the right column in the split layout", () => {
    const { container } = view("split", "a.go");
    select(container, "TWO", "three");
    expect(diffSelectionIn(container)).toMatchObject({ startLine: 2, endLine: 3, text: "TWO\nthree" });
  });
});
