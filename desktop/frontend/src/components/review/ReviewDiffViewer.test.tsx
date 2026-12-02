import type { ComponentProps } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ReviewDiffViewer } from "./ReviewDiffViewer";
import { parseUnifiedDiff, splitDiffRows } from "./diff";

const content = "@@ -1,1 +1,1 @@\n-old\n+new";
const lines = parseUnifiedDiff(content);
const rows = splitDiffRows(lines);

function renderViewer(overrides: Partial<ComponentProps<typeof ReviewDiffViewer>> = {}) {
  return render(
    <ReviewDiffViewer
      loading={false}
      binary={false}
      selectedPath="main.ts"
      contentKey="main.ts:worktree:1"
      mode="unified"
      lines={lines}
      rows={rows}
      language="typescript"
      loadingLabel="Loading"
      binaryLabel="Binary"
      loadMoreLabel="Load more diff"
      {...overrides}
    />
  );
}

describe("ReviewDiffViewer", () => {
  it("renders unified and split diff content", () => {
    const { rerender } = renderViewer();
    expect(screen.getByText("old")).toBeInTheDocument();
    expect(screen.getByText("new")).toBeInTheDocument();

    rerender(
      <ReviewDiffViewer
        loading={false}
        binary={false}
        selectedPath="main.ts"
        contentKey="main.ts:worktree:1"
        mode="split"
        lines={lines}
        rows={rows}
        language="typescript"
        loadingLabel="Loading"
        binaryLabel="Binary"
        loadMoreLabel="Load more diff"
      />
    );
    expect(screen.getByText("old")).toBeInTheDocument();
    expect(screen.getByText("new")).toBeInTheDocument();
  });

  it("uses the binary empty state instead of rendering text lines", () => {
    renderViewer({
      binary: true,
      selectedPath: "asset.png",
      contentKey: "asset.png:worktree:1",
      lines: [],
      rows: [],
      language: "plaintext",
      binaryLabel: "Binary diff",
    });
    expect(screen.getByText("Binary diff")).toBeInTheDocument();
    expect(screen.getByText("asset.png")).toBeInTheDocument();
  });

  it("renders large diffs in bounded chunks", async () => {
    const user = userEvent.setup();
    const largeContent = [
      "@@ -1,0 +1,300 @@",
      ...Array.from({ length: 300 }, (_, index) => `+line-${index + 1}`),
    ].join("\n");
    const largeLines = parseUnifiedDiff(largeContent);

    renderViewer({
      contentKey: "large.ts:worktree:1",
      lines: largeLines,
      rows: splitDiffRows(largeLines),
    });

    const codeLine = (value: string) => (_: string, element: Element | null) =>
      element?.tagName === "CODE" && element.textContent === `+${value}`;

    expect(screen.getByText(codeLine("line-1"))).toBeInTheDocument();
    expect(screen.queryByText(codeLine("line-300"))).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Load more diff" }));

    expect(screen.getByText(codeLine("line-300"))).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more diff" })).not.toBeInTheDocument();
  });

  it("marks the changed word of a single-line edit across the line's tokens", () => {
    const edit = parseUnifiedDiff("@@ -1,1 +1,1 @@\n-const limit = 300;\n+const limit = 1500;");
    const { container } = renderViewer({ lines: edit, rows: splitDiffRows(edit) });
    expect([...container.querySelectorAll("mark.diff-word")].map((mark) => mark.textContent)).toEqual(["300", "1500"]);
    expect(container.querySelector(".k-add code")?.textContent).toBe("+const limit = 1500;");
  });

  // INN-04: a line number starts a review note; a context line's old number is not a second target.
  it("offers a review note from the line number that names each line", async () => {
    const patch = parseUnifiedDiff("@@ -4,2 +4,2 @@\n same\n-old\n+new");
    const noted: string[] = [];
    renderViewer({ lines: patch, rows: splitDiffRows(patch), lineReview: { label: (line) => `Comment on line ${line}`, onLine: (line) => noted.push(`${line.kind}:${line.text}`) } });
    expect(screen.getAllByRole("button", { name: /Comment on line/ }).map((button) => button.textContent)).toEqual(["4", "5", "5"]);
    await userEvent.click(screen.getAllByRole("button", { name: "Comment on line 5" })[0]);
    expect(noted).toEqual(["delete:old"]);
  });
});
