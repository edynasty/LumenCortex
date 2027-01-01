import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Markdown } from "./Markdown";

afterEach(() => {
  delete (window as unknown as { runtime?: unknown }).runtime;
});

describe("Markdown (CP-F02)", () => {
  it("renders a GFM table as a table inside a sideways scroller, with cell formatting and alignment", () => {
    const { container } = render(<Markdown text={"| File | Change |\n|:---|---:|\n| `a.go` | **+12** |\n| b & c.ts | -3 |"} />);
    const scroller = container.querySelector(".thread-table-scroll")!;
    expect(scroller.querySelectorAll("th")).toHaveLength(2);
    const cells = [...scroller.querySelectorAll("td")];
    expect(cells.map((cell) => cell.textContent)).toEqual(["a.go", "+12", "b & c.ts", "-3"]);
    expect(cells[0].querySelector("code")).not.toBeNull();
    expect(cells[1].querySelector("strong")).not.toBeNull();
    expect(cells[1].style.textAlign).toBe("right");
  });

  it("keeps ordered lists numbered from their start, nested lists nested, and task items checked", () => {
    const { container } = render(<Markdown text={"3. Build\n4. Test\n   - unit\n   - e2e\n5. Ship\n\n- [x] done\n- [ ] open"} />);
    const ordered = container.querySelector("ol")!;
    expect(ordered.getAttribute("start")).toBe("3");
    expect(ordered.querySelectorAll(":scope > li")).toHaveLength(3);
    expect(ordered.querySelector("li > ul")?.querySelectorAll("li")).toHaveLength(2);
    const boxes = [...container.querySelectorAll<HTMLInputElement>("li.is-task input")];
    expect(boxes.map((box) => box.checked)).toEqual([true, false]);
  });

  it("renders quotes, emphasis, strikethrough and paragraphs without joining lines of a list into one", () => {
    const { container } = render(<Markdown text={"> note *this*\n\nplain ~~old~~ _new_"} />);
    expect(container.querySelector("blockquote em")).toHaveTextContent("this");
    expect(container.querySelector("del")).toHaveTextContent("old");
    expect(container.querySelectorAll("em")).toHaveLength(2);
  });

  it("gives a fence of four backticks its code, backticks inside included, to the code block", () => {
    const { container } = render(<Markdown text={"````go\nx := \"```\"\n````\nafter"} />);
    expect(container.querySelectorAll(".thread-code-block")).toHaveLength(1);
    expect(container.querySelector(".thread-code-block")?.textContent).toContain('x := "```"');
    expect(container.querySelector("p")).toHaveTextContent("after");
  });

  it("never inserts HTML: raw tags and images show as text, unsafe links as their text", () => {
    const { container } = render(
      <Markdown text={'<img src=x onerror="alert(1)">\n\nhi <b>bold</b> ![diagram](https://x/y.png) [run](javascript:alert(1))'} />,
    );
    expect(container.querySelector("img, b, script")).toBeNull();
    expect(container.textContent).toContain('<img src=x onerror="alert(1)">');
    expect(container.textContent).toContain("<b>bold</b>");
    expect(container.querySelector(".thread-image-alt")).toHaveTextContent("diagram");
    expect(container.querySelector("a")).toBeNull();
    expect(container.textContent).toContain("run");
  });

  it("keeps a long live paragraph plain except for the tail, preserving overlapping nodes as it slides", () => {
    const text = `${"中".repeat(7999)}尾`;
    const { container, rerender } = render(<Markdown text={text} writing />);
    const before = [...container.querySelectorAll(".word-in")];
    expect(before.length).toBeGreaterThan(1);
    expect(before.length).toBeLessThanOrEqual(128);
    expect(container.querySelector("p")?.firstChild?.nodeValue).toBe(text.slice(0, -before.length));
    expect(container.textContent).toBe(text);
    rerender(<Markdown text={`${text}新`} writing />);
    const after = [...container.querySelectorAll(".word-in")];
    expect(after).toHaveLength(before.length);
    expect(after.at(-2)).toBe(before.at(-1));
    expect(after.at(-1)?.textContent).toBe("新");
    expect(before).not.toContain(after.at(-1));
    expect(before[0].isConnected).toBe(false);
    rerender(<Markdown text={`${text}新`} />);
    expect(container.querySelector(".word-in")).toBeNull();
    expect(container.textContent).toBe(`${text}新`);
  });

  it("shares the fade window across styled runs without changing entities, punctuation or Unicode", () => {
    const prefix = "中文，".repeat(100);
    const strong = "强调".repeat(80);
    const text = `${prefix}**${strong}**，读 [文档](https://example.com) &amp; \`x < y\`，e\u0301 和 👩‍💻。`;
    const { container } = render(<Markdown text={text} writing />);
    expect(container.textContent).toBe(`${prefix}${strong}，读 文档 & x < y，e\u0301 和 👩‍💻。`);
    expect(container.querySelector("strong")?.textContent).toBe(strong);
    expect(container.querySelector("strong .word-in")).not.toBeNull();
    expect(container.querySelector("a")?.textContent).toBe("文档");
    expect(container.querySelector("code")?.textContent).toBe("x < y");
    expect(container.querySelectorAll(".word-in").length).toBeLessThanOrEqual(128);
    expect(container.querySelector("p")?.firstChild?.nodeValue).toBe(prefix);
  });

  it("opens an http(s) link in the system browser instead of navigating the window", async () => {
    const open = vi.fn();
    (window as unknown as { runtime: unknown }).runtime = { BrowserOpenURL: open };
    render(<Markdown text={"see [the docs](https://example.com/a?b=1&c=2)"} />);
    await userEvent.click(screen.getByRole("link", { name: "the docs" }));
    expect(open).toHaveBeenCalledWith("https://example.com/a?b=1&c=2");
  });
});
