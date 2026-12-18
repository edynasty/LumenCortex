import { describe, expect, it } from "vitest";
import { fill } from "./fill";

describe("fill (I18N-FILL-001)", () => {
  it.each([
    ["$&"],
    ["$$"],
    ["$`"],
    ["$'"],
    ["$1"],
    ["$<name>"],
    ["a$&b$$c$'d$`e"],
  ])("inserts %s verbatim, never as a replacement pattern", (value) => {
    expect(fill("before {value} after", { value })).toBe(`before ${value} after`);
  });

  it("never scans an inserted value for slots", () => {
    expect(fill("{title} has {count} runs", { title: "fix {count} bug", count: 3 })).toBe("fix {count} bug has 3 runs");
    expect(fill("{a}{b}", { a: "{b}", b: "x" })).toBe("{b}x");
  });

  it("keeps braces that are not slots", () => {
    expect(fill("{ not a slot } {} {a-b} {{n}} {n}", { n: 1 })).toBe("{ not a slot } {} {a-b} {1} 1");
  });

  it("fills every occurrence of a repeated slot", () => {
    expect(fill("{from} to {to}; next starts at {from}", { from: "A", to: "B" })).toBe("A to B; next starts at A");
  });

  it("writes numbers as text", () => {
    expect(fill("{n} of {m}", { n: 0, m: 2.5 })).toBe("0 of 2.5");
  });

  it("keeps a slot it was given no value for, and empties one given undefined", () => {
    expect(fill("{known} {unknown}", { known: "k" })).toBe("k {unknown}");
    expect(fill("[{gone}]", { gone: undefined })).toBe("[]");
  });

  it("never reads a slot from the prototype", () => {
    expect(fill("{__proto__} {constructor} {toString} {hasOwnProperty}", {})).toBe("{__proto__} {constructor} {toString} {hasOwnProperty}");
    const own = JSON.parse('{"__proto__":"p","constructor":"c"}') as Record<string, string>;
    expect(fill("{__proto__} {constructor}", own)).toBe("p c");
  });

  it("leaves a template without slots as written", () => {
    expect(fill("plain $& text", { value: "x" })).toBe("plain $& text");
  });
});
