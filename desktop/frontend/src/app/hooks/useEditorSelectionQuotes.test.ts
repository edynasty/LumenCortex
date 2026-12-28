import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
  composeQuotedInput,
  QUOTE_MAX,
  QUOTE_MAX_BYTES,
  QUOTE_MAX_LINES,
  quoteSelection,
  quoteStatus,
  quoteTargetOf,
  useComposerQuotes,
  useEditorSelectionQuotes,
  type EditorSelection,
  type QuoteSource,
} from "./useEditorSelectionQuotes";

const selection = (text: string, startLine = 10): EditorSelection => ({
  path: "src/a.go", revision: "0123456789abcdef", startLine, endLine: startLine + text.split("\n").length - 1, text,
});
const copy = { header: "H", source: "{checkout} @ {revision}", sourceDiff: "{checkout} diff", truncated: "cut" };
const at = (checkoutLabel: string, checkoutKey = ""): QuoteSource => ({ workspace: "/repo", checkoutKey, checkoutLabel });

describe("quoteSelection", () => {
  it("quotes nothing for an empty or blank selection", () => {
    expect(quoteSelection(selection(""), at("Project checkout"))).toBeNull();
    expect(quoteSelection(selection("  \n\t"), at("Project checkout"))).toBeNull();
  });

  it("keeps the lines, revision and checkout of a selection within the bounds", () => {
    const quote = quoteSelection(selection("a\nb\nc"), at("feat/x"))!;
    expect(quote).toMatchObject({ path: "src/a.go", startLine: 10, endLine: 12, revision: "0123456789abcdef", checkoutLabel: "feat/x", snippet: "a\nb\nc", truncated: false });
  });

  it("cuts at the line bound and ends the range on the last line kept", () => {
    const text = Array.from({ length: QUOTE_MAX_LINES + 5 }, (_, i) => `l${i}`).join("\n");
    const quote = quoteSelection(selection(text, 1), at("p"))!;
    expect(quote.truncated).toBe(true);
    expect(quote.snippet.split("\n")).toHaveLength(QUOTE_MAX_LINES);
    expect(quote.endLine).toBe(QUOTE_MAX_LINES);
  });

  it("cuts at the byte bound on a whole line", () => {
    const line = "x".repeat(1000);
    const quote = quoteSelection(selection(Array(20).fill(line).join("\n"), 1), at("p"))!;
    expect(quote.truncated).toBe(true);
    expect(new TextEncoder().encode(quote.snippet).length).toBeLessThanOrEqual(QUOTE_MAX_BYTES);
    expect(quote.snippet.split("\n").every((kept) => kept === line)).toBe(true);
    expect(quote.endLine).toBe(quote.snippet.split("\n").length);
  });

  it("cuts a single over-long line without splitting a character", () => {
    const quote = quoteSelection(selection("汉".repeat(5000), 7), at("p"))!;
    const size = new TextEncoder().encode(quote.snippet).length;
    expect(quote.truncated).toBe(true);
    expect(size).toBeLessThanOrEqual(QUOTE_MAX_BYTES);
    expect(size % 3).toBe(0);
    expect([quote.startLine, quote.endLine]).toEqual([7, 7]);
  });
});

describe("composeQuotedInput", () => {
  it("sends the text alone without quotes", () => {
    expect(composeQuotedInput("do it", [], copy)).toBe("do it");
  });

  it("fences code longer than any backtick run inside it, and says when a quote was cut", () => {
    const quote = { ...quoteSelection(selection("a ``` b ```` c"), at("p"))!, truncated: true };
    expect(composeQuotedInput("why", [quote], copy)).toBe("why\n\nH\n\nsrc/a.go:10 (p @ 0123456789ab; cut)\n`````go\na ``` b ```` c\n`````");
  });
});

describe("useEditorSelectionQuotes", () => {
  it("consumes only the submitted quotes if a new draft has already been started", () => {
    const { result } = renderHook(() => useEditorSelectionQuotes(useComposerQuotes(), "thread-a"));
    const first = quoteSelection(selection("first", 1), at("p"))!;
    const second = quoteSelection(selection("second", 2), at("p"))!;
    act(() => { result.current.add(first); });
    const sent = result.current.clear;
    act(() => { result.current.add(second); });
    act(() => sent());
    expect(result.current.quotes).toEqual([second]);
  });
  it("adds a selection once and refuses past the limit, answering at once", () => {
    const { result } = renderHook(() => useEditorSelectionQuotes(useComposerQuotes(), "thread-a"));
    const quote = (line: number) => quoteSelection(selection("x", line), at("p"))!;
    act(() => {
      expect(result.current.add(quote(1))).toBe("added");
      expect(result.current.add(quote(1))).toBe("present");
      for (let line = 2; line <= QUOTE_MAX; line += 1) expect(result.current.add(quote(line))).toBe("added");
      expect(result.current.add(quote(QUOTE_MAX + 1))).toBe("full");
    });
    expect(result.current.quotes).toHaveLength(QUOTE_MAX);
    act(() => result.current.remove(quote(1).id));
    expect(result.current.quotes).toHaveLength(QUOTE_MAX - 1);
    act(() => result.current.clear());
    expect(result.current.quotes).toEqual([]);
  });
});

describe("quote identity (CP-F03)", () => {
  it("tells checkouts apart by key, not by the name they show", () => {
    const one = quoteSelection(selection("x"), at("feat/x", "/a/feat-x"))!;
    const two = quoteSelection(selection("x"), at("feat/x", "/b/feat-x"))!;
    expect(one.id).not.toBe(two.id);
    const target = { workspace: "/repo", checkoutKey: "/a/feat-x", label: "feat/x", id: "/repo\n/a/feat-x" };
    expect(quoteStatus(one, target)).toBe("match");
    expect(quoteStatus(two, target)).toBe("mismatch");
  });

  it("gives a new worktree, and each new-conversation key, a target of its own", () => {
    const labels = { scmCheckout: "Project checkout", quoteTargetNewWorktree: "new worktree", quoteTargetUnknown: "unknown" };
    const local = quoteTargetOf({ workspace: "/repo", runtimeKind: "local", draftKey: "" }, labels);
    const fresh = quoteTargetOf({ workspace: "/repo", runtimeKind: "worktree", draftKey: "" }, labels);
    const panel = quoteTargetOf({ workspace: "/repo", runtimeKind: "worktree", draftKey: "panel:new" }, labels);
    expect(local).toMatchObject({ checkoutKey: "", label: "Project checkout" });
    expect(fresh).toMatchObject({ checkoutKey: null, label: "new worktree" });
    expect(new Set([local.id, fresh.id, panel.id]).size).toBe(3);
  });
});
