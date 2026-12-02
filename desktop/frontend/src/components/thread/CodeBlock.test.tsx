import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { CODE_FOLD_LINES, CodeBlock, CodeBlockLabelsContext } from "./CodeBlock";

const zh = copy["zh-CN"];
const zhLabels = { copy: zh.copy, copied: zh.copied, showAll: zh.codeShowAll, showLess: zh.codeShowLess };

describe("CodeBlock (CP-F11)", () => {
  it("copies in the window's language and says it did", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    render(
      <CodeBlockLabelsContext.Provider value={zhLabels}>
        <CodeBlock code={"go test ./...\n"} language="sh" />
      </CodeBlockLabelsContext.Provider>,
    );
    await userEvent.click(screen.getByRole("button", { name: zh.copy }));
    expect(writeText).toHaveBeenCalledWith("go test ./...\n");
    expect(await screen.findByRole("button", { name: zh.copied })).toHaveAttribute("title", zh.copied);
  });

  it("numbers its lines and folds a long block to its first lines until asked, without a scroll cap", async () => {
    const code = Array.from({ length: CODE_FOLD_LINES + 12 }, (_, index) => `line ${index + 1}`).join("\n");
    const { container } = render(<CodeBlock code={code} language="txt" />);
    const lines = () => [...container.querySelectorAll<HTMLElement>(".thread-code-line")];
    expect(lines()).toHaveLength(CODE_FOLD_LINES);
    expect(lines()[0].dataset.line).toBe("1");
    const fold = screen.getByRole("button", { name: `Show all ${CODE_FOLD_LINES + 12} lines` });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(fold);
    expect(lines()).toHaveLength(CODE_FOLD_LINES + 12);
    expect(lines().at(-1)!.dataset.line).toBe(String(CODE_FOLD_LINES + 12));
    expect(screen.getByRole("button", { name: "Show less" })).toHaveAttribute("aria-expanded", "true");
  });

  it("shows a short block whole, with no fold control", () => {
    const { container } = render(<CodeBlock code={"a\nb"} />);
    expect(container.querySelectorAll(".thread-code-line")).toHaveLength(2);
    expect(container.querySelector(".thread-code-fold")).toBeNull();
  });
});
