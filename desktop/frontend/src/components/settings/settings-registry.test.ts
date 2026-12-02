import { describe, expect, it } from "vitest";
import type { Locale } from "../../lib/i18n/app-copy";
import { searchSettings, settingsEntries } from "./settings-registry";

const LOCALES: Locale[] = ["en", "zh-CN"];

// module-1-shell DESIGN §7.10: every item is found by its title, in either language, and by each of
// its keywords, whatever the interface language.
describe("the settings registry", () => {
  it.each(LOCALES)("finds every item by each of its titles and keywords (%s interface)", (locale) => {
    const entries = settingsEntries(locale);
    for (const entry of entries) {
      for (const text of [...entry.titles, ...entry.keywords]) {
        expect(searchSettings(entries, text).map((found) => found.id), `${entry.id} by "${text}"`).toContain(entry.id);
      }
    }
  });

  it("gives every item a unique id, and every anchored item a unique anchor", () => {
    const entries = settingsEntries("en");
    expect(new Set(entries.map((entry) => entry.id)).size).toBe(entries.length);
    const anchors = entries.flatMap((entry) => (entry.anchor ? [entry.anchor] : []));
    expect(new Set(anchors).size).toBe(anchors.length);
  });

  it("puts a title match before a keyword match, and the closer of two equal matches first", () => {
    const entries = settingsEntries("en");
    const ids = (query: string) => searchSettings(entries, query).map((entry) => entry.id);
    // "Agents" (the pane) is the closer prefix of "agent" than "Agent concurrency".
    expect(ids("agent").slice(0, 2)).toEqual(["agents", expect.stringMatching(/^shortcut\./)]);
    expect(ids("agent").indexOf("agents")).toBeLessThan(ids("agent").indexOf("general.concurrency"));
    // A title prefix outranks a word inside a title, which outranks a keyword.
    expect(ids("model")).toEqual(["models", "shortcut.composer.pickModel", "general.defaultModel", "mcp"]);
    // Either language finds the same item, by title or by keyword.
    expect(ids("主题")[0]).toBe("general.theme");
    expect(ids("appearance")[0]).toBe("general.theme");
    // Every word must match: "dark model" finds nothing that is about both.
    expect(ids("dark model")).toEqual([]);
  });

  it("reads a query the way a user types it: case, width and surrounding space do not matter", () => {
    const entries = settingsEntries("en");
    expect(searchSettings(entries, "  LANGUAGE ")[0].id).toBe("general.language");
    // Full-width Latin (a Chinese input method's default) is normalised.
    expect(searchSettings(entries, "ＭＣＰ")[0].id).toBe("mcp");
    expect(searchSettings(entries, "   ")).toEqual([]);
  });
});
