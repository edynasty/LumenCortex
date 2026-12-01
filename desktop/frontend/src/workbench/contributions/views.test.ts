import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { keysFor } from "../commands/default-keybindings";
import type { IdeView } from "../store/types";
import { AGENTS_PAGES, IDE_VIEWS, ideViewForCommand } from "./views";

describe("the workbench's view contributions", () => {
  it("contributes each IDE view once, in VS Code's order, each shown by its own bound command", () => {
    const views: IdeView[] = ["explorer", "search", "scm", "debug"];
    expect(IDE_VIEWS.map((view) => view.id)).toEqual(views);
    for (const view of IDE_VIEWS) {
      expect(keysFor(view.command).length).toBeGreaterThan(0);
      expect(ideViewForCommand(view.command)).toBe(view);
    }
    expect(new Set(IDE_VIEWS.map((view) => view.command)).size).toBe(IDE_VIEWS.length);
    expect(ideViewForCommand("workbench.palette.commands")).toBeUndefined();
  });

  it("names every contribution in both languages", () => {
    for (const labels of [copy.en, copy["zh-CN"]]) {
      for (const entry of [...AGENTS_PAGES, ...IDE_VIEWS]) expect(entry.title(labels).trim()).not.toBe("");
    }
  });
});
