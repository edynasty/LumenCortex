import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { MAX_HIGHLIGHT_CHARS, MAX_HIGHLIGHT_LINES, peekHighlight } from "../../lib/highlight";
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

  it("colours only the folded prefix, expands across a comment and copies the exact original both ways", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const lines = [...Array<string>(CODE_FOLD_LINES - 1).fill("const folded = 1;"), "/* starts", "inside */", "const end = 2;"];
    const code = `${lines.join("\r\n")}\r\n`;
    const { container } = render(<CodeBlock code={code} language="ts" />);
    await waitFor(() => expect(container.querySelector(".hl")).not.toBeNull());
    expect(peekHighlight(lines.slice(0, CODE_FOLD_LINES).join("\n"), "typescript")).toHaveLength(CODE_FOLD_LINES);
    expect(peekHighlight(lines.join("\n"), "typescript")).toBeUndefined();
    const copyButton = screen.getByRole("button", { name: "Copy" });
    await userEvent.click(copyButton);
    const toggle = screen.getByRole("button", { name: `Show all ${lines.length} lines` });
    // A collapse before the grammar is ready must not populate the full-code cache.
    fireEvent.click(toggle);
    fireEvent.click(toggle);
    await act(async () => { await Promise.resolve(); });
    expect(peekHighlight(lines.join("\n"), "typescript")).toBeUndefined();
    await userEvent.click(toggle);
    await waitFor(() => expect(container.querySelector(".thread-code-line:last-child .hl")).not.toBeNull());
    expect(peekHighlight(lines.join("\n"), "typescript")).toHaveLength(lines.length);
    expect(container.querySelector(`[data-line="${CODE_FOLD_LINES + 1}"] .hl`)).toHaveStyle("--hl-dark: #6a9955");
    await userEvent.click(copyButton);
    expect(writeText.mock.calls).toEqual([[code], [code]]);
  });

  it("keeps the visible writing tail in context across appends, then folds the finished block to its head", async () => {
    const code = ["/* hidden opening", ...Array<string>(CODE_FOLD_LINES).fill("inside"), "*/", "const last = 1;"].join("\n");
    const { container, rerender } = render(<CodeBlock code={code} language="ts" writing />);
    rerender(<CodeBlock code={`${code} `} language="ts" writing />);
    await waitFor(() => expect(container.querySelector(".thread-code-line:first-child .hl")).toHaveStyle("--hl-dark: #6a9955"));
    expect(container.querySelector(".thread-code-line:last-child .hl")).toBeNull();
    const earlier = container.querySelector('[data-line="7"] .hl');
    const appended = `${code} \nconst open`;
    rerender(<CodeBlock code={appended} language="ts" writing />);
    await waitFor(() => expect(container.querySelector(`[data-line="${CODE_FOLD_LINES + 3}"] .hl`)).not.toBeNull());
    expect(container.querySelector('[data-line="7"] .hl')).toBe(earlier);
    expect(container.querySelector(".thread-code-line:last-child")?.textContent).toBe("const open\n");
    rerender(<CodeBlock code={appended} language="ts" />);
    expect(container.querySelector(".thread-code-line:first-child")?.textContent).toBe("/* hidden opening\n");
    expect(container.querySelectorAll(".thread-code-line")).toHaveLength(CODE_FOLD_LINES);
  });

  it("drops growing colours as soon as even the unfinished line crosses the character limit", async () => {
    const exact = "const head = 1;\n".padEnd(MAX_HIGHLIGHT_CHARS, "a");
    const { container, rerender } = render(<CodeBlock code={exact} language="ts" writing />);
    await waitFor(() => expect(container.querySelector(".hl")).not.toBeNull());
    rerender(<CodeBlock code={`${exact}b`} language="ts" writing />);
    expect(container.querySelector(".hl")).toBeNull();
    expect(container.querySelector("code")?.textContent).toBe(`${exact}b\n`);
    rerender(<CodeBlock code={"const other = 2;\nnext"} language="ts" writing />);
    await waitFor(() => expect(container.querySelector(".hl")).not.toBeNull());
    expect(container.querySelector("code")?.textContent).toBe("const other = 2;\nnext\n");
  });

  it("applies the full line budget before reusing a coloured 30-line preview", async () => {
    const exact = Array<string>(MAX_HIGHLIGHT_LINES).fill("const capped = 1;").join("\n");
    const { container, rerender } = render(<CodeBlock code={exact} language="ts" />);
    await waitFor(() => expect(container.querySelector(".hl")).not.toBeNull());
    rerender(<CodeBlock code={`${exact}\nmore`} language="ts" />);
    expect(container.querySelector(".hl")).toBeNull();
    expect(container.querySelectorAll(".thread-code-line")).toHaveLength(CODE_FOLD_LINES);
    rerender(<CodeBlock code={`${exact}\nmore`} language="ts" writing />);
    expect(container.querySelector(".thread-code-line:last-child")?.textContent).toBe("more\n");
    expect(container.querySelector("code")).not.toHaveAttribute("data-highlighted");
  });

  it("shows a short block whole, with no fold control", () => {
    const { container } = render(<CodeBlock code={"a\nb"} />);
    expect(container.querySelectorAll(".thread-code-line")).toHaveLength(2);
    expect(container.querySelector(".thread-code-fold")).toBeNull();
  });
});
