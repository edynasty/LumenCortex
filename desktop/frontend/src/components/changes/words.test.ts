import { describe, expect, it } from "vitest";
import { wordMarks } from "./words";

const marked = (before: string, after: string) => {
  const marks = wordMarks(before, after);
  return marks && [marks.before.map(([a, b]) => before.slice(a, b)), marks.after.map(([a, b]) => after.slice(a, b))];
};

describe("wordMarks", () => {
  it("marks the words one side has, whole", () => {
    expect(marked("const limit = readLimit(config);", "const limit = readLimits(config, 5);")).toEqual([["readLimit"], ["readLimits", ", 5"]]);
  });

  it("marks Chinese by the character, not by the sentence", () => {
    expect(marked("保留上一个版本的安装包", "保留最近两个版本的安装包")).toEqual([["上一"], ["最近两"]]);
  });

  it("never cuts a surrogate pair", () => {
    expect(marked("ok 😀 done here", "ok 😁 done here")).toEqual([["😀"], ["😁"]]);
  });

  it("says nothing about a rewrite, equal lines or a line too long to compare", () => {
    expect(wordMarks("return cache.get(key);", "throw new Error(\"missing\");")).toBeNull();
    expect(wordMarks("same", "same")).toBeNull();
    expect(wordMarks("x".repeat(100_000), `${"x".repeat(100_000)}y`)).toBeNull();
  });
});
