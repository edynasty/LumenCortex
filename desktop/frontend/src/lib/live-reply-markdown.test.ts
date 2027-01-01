import { describe, expect, it } from "vitest";
import type { Token } from "marked";
import { growBlocks, healMarkdown, lexMarkdown, NO_BLOCKS, visibleBlocks, type GrowingBlocks } from "./live-reply-markdown";

const ANSWER = `# Plan

I read **the config** and *two* tests, see [the docs](https://example.org/a_(b)) and \`mergeScopes()\`.
它把**项目设置：**放在全局之上，***很重要***。

- keep \`global\` first
- [x] merge **project** over it
  - nested item

1. one
2. two ~~three~~

\`\`\`ts
const a = "**not bold**";
\`\`\`

| Scope | Wins |
| --- | :-: |
| project | **yes** |
| global | no |

> quoted *words*

Done.
`;

/** What a reader sees, code aside: the text of every leaf. */
function seen(tokens: readonly Token[]): string {
  return tokens.map((token): string => {
    if (token.type === "code" || token.type === "codespan") return "";
    if (token.type === "table") {
      return [...token.header, ...token.rows.flat()].map((cell: { tokens: Token[] }) => seen(cell.tokens)).join(" ");
    }
    if (token.type === "list") return token.items.map((item: { tokens: Token[] }) => seen(item.tokens)).join("\n");
    if ("tokens" in token && token.tokens?.length) return seen(token.tokens);
    return "text" in token && typeof token.text === "string" ? token.text : token.raw;
  }).join("\n");
}

const blocksOf = (grown: GrowingBlocks) => [...grown.closed, ...grown.tail];

describe("healMarkdown", () => {
  it("shows no raw mark at any point while an answer is written", () => {
    for (let end = 1; end <= ANSWER.length; end += 1) {
      const text = seen(lexMarkdown(healMarkdown(ANSWER.slice(0, end))));
      expect(text, JSON.stringify(ANSWER.slice(Math.max(0, end - 40), end))).not.toMatch(/\*|~~|`|\]\(|\||^\s*(#|>|[-+]$)/m);
    }
  });

  it("closes what is open around the words that are there, and holds back what says nothing yet", () => {
    expect(healMarkdown("a **bold wor")).toBe("a **bold wor**");
    expect(healMarkdown("a **bold ")).toBe("a **bold** ");
    expect(healMarkdown("a **")).toBe("a ");
    expect(healMarkdown("a ***x")).toBe("a ***x***");
    expect(healMarkdown("run `go te")).toBe("run `go te`");
    expect(healMarkdown("see [the docs](https://exa")).toBe("see the docs");
    expect(healMarkdown("see ![a chart](https://exa")).toBe("see ");
    expect(healMarkdown("text\n\n``")).toBe("text\n\n");
    expect(healMarkdown("text\n\n```ty")).toBe("text\n\n");
    expect(healMarkdown("```ts\nlet a\n``")).toBe("```ts\nlet a");
    expect(healMarkdown("| a | b |\n| --")).toBe("");
  });

  it("leaves marks that are only characters as they are", () => {
    for (const text of ["2 * 3 = 6 and more", "a snake_case_name here", "x < y and more", "list[0] is first", "done: `a` and `b`", "```\n**x\n"]) {
      expect(healMarkdown(text)).toBe(text);
    }
  });
});

describe("growBlocks", () => {
  it("ends with the blocks a whole parse gives, whatever the pieces, and never takes a closed one back", () => {
    for (const step of [1, 7, 40]) {
      let grown = NO_BLOCKS;
      for (let end = step; end < ANSWER.length + step; end += step) {
        const next = growBlocks(grown, ANSWER.slice(0, end));
        expect(next.closed.slice(0, grown.closed.length)).toEqual(grown.closed);
        grown = next;
      }
      expect(blocksOf(grown).map((token) => token.raw.trim())).toEqual(visibleBlocks(lexMarkdown(ANSWER)).map((token) => token.raw.trim()));
      expect(grown.closed.length).toBeGreaterThan(5);
    }
  });

  it("closes blocks after code indented with tabs, so that a long answer is not parsed again and again", () => {
    const part = "## Step\n\n```go\nfunc main() {\n\tif ok {\n\t\trun()\n\t}\n}\n```\n\n- a\n\t- b\n\nText.\n\n";
    const text = part.repeat(6);
    let grown = NO_BLOCKS;
    for (let end = 5; end < text.length + 5; end += 5) {
      grown = growBlocks(grown, text.slice(0, end));
      expect(grown.tail.length).toBeLessThan(5);
    }
    expect(blocksOf(grown).map((token) => token.raw.trim())).toEqual(visibleBlocks(lexMarkdown(text)).map((token) => token.raw.trim()));
  });

  it("keeps a list open for the item that may still follow a blank line", () => {
    const grown = growBlocks(growBlocks(NO_BLOCKS, "- a\n\n-"), "- a\n\n- b");
    expect(blocksOf(grown).map((token) => token.type)).toEqual(["list"]);
  });

  it("D-07: a last block followed only by whitespace remains in the tail", () => {
    const text = "## First\n\nText here.\n\n";
    const grown = growBlocks(NO_BLOCKS, text);
    expect(grown.closed.map(token => token.raw)).toEqual(["## First\n\n"]);
    expect(grown.tail.map(token => token.raw)).toEqual(["Text here."]);
    expect(grown.prefix).toBe("## First\n\n");
    expect(grown.end).toBe(grown.prefix.length);

    const next = growBlocks(grown, text + "## Next\n\n");
    expect(next.closed.map(token => token.raw)).toEqual(["## First\n\n", "Text here."]);
    expect(next.tail.map(token => token.raw)).toEqual(["## Next\n\n"]);
    expect(next.prefix).toBe("## First\n\nText here.");
  });

  it("D-07: a long structured arrival closes exactly the earlier blocks and preserves append boundaries", () => {
    const text = Array.from({ length: 800 }, (_, i) => `## Part ${i}\n\nResult ${i} is ready.\n\n`).join("");
    const all = visibleBlocks(lexMarkdown(text));
    expect(all).toHaveLength(1600);
    const grown = growBlocks(NO_BLOCKS, text);
    expect(grown.closed).toEqual(all.slice(0, -1));
    expect(grown.tail).toEqual(all.slice(-1));
    expect(grown.prefix).toBe(text.slice(0, grown.end));

    const appended = text + "## Next\n\nDone.\n\n";
    const next = growBlocks(grown, appended);
    expect(next.closed.slice(0, grown.closed.length)).toEqual(grown.closed);
    expect(blocksOf(next)).toEqual(visibleBlocks(lexMarkdown(appended)));
    expect(next.prefix).toBe(appended.slice(0, next.end));
  });

  it("starts over for a text that is not the same one grown", () => {
    const grown = growBlocks(NO_BLOCKS, "one\n\ntwo\n\nthree");
    expect(blocksOf(growBlocks(grown, "other")).map((token) => token.raw)).toEqual(["other"]);
  });
});
