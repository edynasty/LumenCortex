import { describe, expect, it } from "vitest";
import { initialIde, reduceIde } from "../store/ide-reducer";
import type { IdeAction, IdeState } from "../store/types";
import { ideTabCommand } from "./ide-commands";

function ide(...files: string[]): IdeState {
  return files.reduce<IdeState>((state, key) => reduceIde(state, { type: "ideOpen", ref: { kind: "file", key } } as IdeAction), initialIde());
}

describe("ideTabCommand", () => {
  it("steps through the active group's editors in display order and wraps", () => {
    // Opened a, b, c: c (e4) is active and last.
    const state = ide("a", "b", "c");
    expect(ideTabCommand(state, "workbench.tab.next")).toEqual({ kind: "apply", action: { type: "ideActivate", editorId: "e2" }, focusGroup: "g1" });
    expect(ideTabCommand(state, "workbench.tab.previous")).toEqual({ kind: "apply", action: { type: "ideActivate", editorId: "e3" }, focusGroup: "g1" });
    expect(ideTabCommand(ide("a"), "workbench.tab.next")).toEqual({ kind: "pass" });
  });

  it("⌘1 focuses the first editor group, even an empty one; a group that does not exist passes", () => {
    expect(ideTabCommand(ide(), "workbench.tab.goTo.1")).toEqual({ kind: "apply", action: undefined, focusGroup: "g1" });
    expect(ideTabCommand(ide("a"), "workbench.tab.goTo.1")).toEqual({ kind: "apply", action: { type: "ideActivate", editorId: "e2" }, focusGroup: "g1" });
    expect(ideTabCommand(ide("a"), "workbench.tab.goTo.2")).toEqual({ kind: "pass" });
  });

  it("leaves commands that are not about tabs to the window", () => {
    expect(ideTabCommand(ide("a"), "workbench.view.toggleSidebar")).toBeNull();
    expect(ideTabCommand(ide("a"), "workbench.tab.new")).toBeNull();
    expect(ideTabCommand(ide("a"), "workbench.tab.nextRecent")).toBeNull();
  });
});
