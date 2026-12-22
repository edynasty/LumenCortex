import { describe, expect, it } from "vitest";
import { languageFromPath, normalizeLanguage } from "./code-language";
import { canHighlight } from "./highlight";

describe("languageFromPath", () => {
  it("names a grammar the highlighter has, from the extension or the file name", () => {
    for (const [path, language] of [
      ["main.go", "go"], ["src/App.tsx", "tsx"], ["a/b.ts", "typescript"], ["x.mjs", "javascript"],
      ["tool.py", "python"], ["lib.rs", "rust"], ["run.sh", "shellscript"], ["c.yml", "yaml"],
      ["Dockerfile", "dockerfile"], ["docs/README.md", "markdown"], ["q.sql", "sql"],
    ] as const) {
      expect(languageFromPath(path)).toBe(language);
      expect(canHighlight(language)).toBe(true);
    }
  });

  it("shows an unknown or extension-less file plain", () => {
    expect(languageFromPath("LICENSE")).toBe("text");
    expect(languageFromPath("a.unknown")).toBe("text");
    expect(languageFromPath(".env")).toBe("text");
    expect(canHighlight("text")).toBe(false);
  });
});

describe("normalizeLanguage", () => {
  it("maps fence names to grammars and keeps an unknown name as its label", () => {
    expect(normalizeLanguage("TS")).toBe("typescript");
    expect(normalizeLanguage("bash")).toBe("shellscript");
    expect(normalizeLanguage("golang")).toBe("go");
    expect(normalizeLanguage("brainfuck")).toBe("brainfuck");
    expect(normalizeLanguage("")).toBe("text");
    expect(canHighlight(normalizeLanguage("brainfuck"))).toBe(false);
  });
});
