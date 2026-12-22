import { describe, expect, it } from "vitest";
import { namePattern, rankPaths } from "./quick-open";

describe("namePattern", () => {
  it("makes the last segment a case-insensitive contains glob", () => {
    expect(namePattern("Tok")).toBe("*[tT][oO][kK]*");
    expect(namePattern("  src/app/Vi ")).toBe("*[vV][iI]*");
    expect(namePattern("a.ts")).toBe("*[aA].[tT][sS]*");
  });

  it("escapes glob syntax the person typed", () => {
    expect(namePattern("a*?[]\\")).toBe("*[aA]\\*\\?\\[\\]\\\\*");
  });

  it("keeps characters without a one-letter case pair as written", () => {
    expect(namePattern("设计")).toBe("*设计*");
    expect(namePattern("ß")).toBe("*ß*");
  });

  it("is empty when there is no name to look for", () => {
    expect(namePattern("")).toBe("");
    expect(namePattern("  / ")).toBe("");
  });
});

describe("rankPaths", () => {
  const paths = [
    "frontend/src/styles/tokens.css",
    "docs/tokens.md",
    "frontend/src/lib/token-budget.ts",
    "tokens",
    "frontend/src/app/WorkspaceView.tsx",
  ];

  it("puts an exact name first, then a prefix, then a contained match, shorter paths first", () => {
    expect(rankPaths(paths, "TOKENS", 10)).toEqual(["tokens", "docs/tokens.md", "frontend/src/styles/tokens.css"]);
    expect(rankPaths(paths, "token", 10)).toEqual(["tokens", "docs/tokens.md", "frontend/src/styles/tokens.css", "frontend/src/lib/token-budget.ts"]);
  });

  it("requires a query with a slash to appear in the path", () => {
    expect(rankPaths(paths, "styles/tok", 10)).toEqual(["frontend/src/styles/tokens.css"]);
    expect(rankPaths(paths, "/app/work", 10)).toEqual(["frontend/src/app/WorkspaceView.tsx"]);
  });

  it("returns Core's order, capped, for an empty query, and caps a ranked list", () => {
    expect(rankPaths(paths, " ", 2)).toEqual(paths.slice(0, 2));
    expect(rankPaths(paths, "token", 1)).toEqual(["tokens"]);
  });
});
