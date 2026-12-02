import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { quoteStatus, type EditorSelectionQuote, type QuoteTarget } from "../../app/hooks/useEditorSelectionQuotes";
import { copy } from "../../lib/i18n/app-copy";
import { SelectionQuotes } from "./SelectionQuotes";

const labels = copy.en;
const target: QuoteTarget = { workspace: "/repo", checkoutKey: "/repo/.wt/x", label: "feat/x", id: "/repo\n/repo/.wt/x" };

function quote(overrides: Partial<EditorSelectionQuote> = {}): EditorSelectionQuote {
  return {
    id: "q", workspace: "/repo", checkoutKey: "", checkoutLabel: "Project checkout", path: "src/a.go", revision: "0123456789abcdef",
    startLine: 3, endLine: 4, snippet: "func a() {\n}", truncated: false, ...overrides,
  };
}

function renderChips(items: EditorSelectionQuote[]) {
  const onConfirm = vi.fn();
  const onRemove = vi.fn();
  render(<SelectionQuotes labels={labels} quotes={{ items, target, status: (item) => quoteStatus(item, target), onConfirm, onRemove }} />);
  return { onConfirm, onRemove };
}

describe("SelectionQuotes (CP-F03)", () => {
  it("previews exactly the text that is sent, and asks before another checkout's quote goes out", async () => {
    const user = userEvent.setup();
    const { onConfirm } = renderChips([quote()]);
    expect(screen.getByRole("status")).toHaveTextContent("1 excerpt needs its source confirmed");
    await user.click(screen.getByRole("button", { name: "Preview excerpt src/a.go:3-4" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Excerpt from Project checkout; this conversation runs in feat/x");
    expect(screen.getByText((_, node) => node?.tagName === "CODE" && node.textContent === "func a() {\n}")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send to this conversation anyway" }));
    expect(onConfirm).toHaveBeenCalledWith("q");
  });

  it("offers no confirmation for a quote from another project, only its removal", async () => {
    const user = userEvent.setup();
    const { onRemove } = renderChips([quote({ workspace: "/other" })]);
    await user.click(screen.getByRole("button", { name: "Preview excerpt src/a.go:3-4" }));
    expect(screen.getByRole("alert")).toHaveTextContent("another project");
    expect(screen.queryByRole("button", { name: "Send to this conversation anyway" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Remove excerpt: src/a.go:3-4" }));
    expect(onRemove).toHaveBeenCalledWith("q");
  });

  it("shows a quote from the conversation's own checkout without any warning", async () => {
    const user = userEvent.setup();
    renderChips([quote({ checkoutKey: "/repo/.wt/x", checkoutLabel: "feat/x" })]);
    expect(screen.queryByRole("status")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Preview excerpt src/a.go:3-4" }));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
