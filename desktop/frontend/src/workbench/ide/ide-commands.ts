/*
 * The window's tab commands while the IDE is in front (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-04,
 * LC-D03). They act on the IDE's editors as VS Code's do and never on the Agents tabs behind it:
 * ⌘W closes the active editor (with none open the window hides, as with the permanent Agents tab),
 * ⇧⌘T reopens the editor closed last, ⌥⌘→ / ⌥⌘← step through the active group, ⌘1…⌘8 focus editor
 * group N. The Agents-only commands (tab history, pinning, ⌘9) do nothing here, so their keys reach
 * the focused control. Pure: the caller applies the effect.
 */
import type { CommandId } from "../commands/default-keybindings";
import { activeGroup } from "../store/ide-reducer";
import type { IdeAction, IdeState } from "../store/types";

export type IdeCommandEffect =
  /** Dispatch `action` (if any), then move the keyboard into `focusGroup` (if any). */
  | { kind: "apply"; action?: IdeAction; focusGroup?: string }
  | { kind: "hideWindow" }
  /** Not handled: the key goes on to whatever has focus. */
  | { kind: "pass" };

const GO_TO: Partial<Record<CommandId, number>> = {
  "workbench.tab.goTo.1": 0,
  "workbench.tab.goTo.2": 1,
  "workbench.tab.goTo.3": 2,
  "workbench.tab.goTo.4": 3,
  "workbench.tab.goTo.5": 4,
  "workbench.tab.goTo.6": 5,
  "workbench.tab.goTo.7": 6,
  "workbench.tab.goTo.8": 7,
};

/** The effect of a tab or navigation command on the IDE; null for any other command. */
export function ideTabCommand(ide: IdeState, command: CommandId): IdeCommandEffect | null {
  const group = activeGroup(ide);
  const { editors, activeEditorId } = group;
  switch (command) {
    case "workbench.tab.close":
      return activeEditorId ? { kind: "apply", action: { type: "ideClose", editorId: activeEditorId } } : { kind: "hideWindow" };
    case "workbench.tab.reopenClosed":
      return ide.closed.length > 0 ? { kind: "apply", action: { type: "ideReopen" } } : { kind: "pass" };
    case "workbench.tab.next":
    case "workbench.tab.previous": {
      if (editors.length < 2) return { kind: "pass" };
      const at = editors.findIndex((editor) => editor.id === activeEditorId);
      const step = command === "workbench.tab.next" ? 1 : -1;
      const target = editors[(at + step + editors.length) % editors.length];
      return { kind: "apply", action: { type: "ideActivate", editorId: target.id }, focusGroup: group.id };
    }
    case "workbench.tab.goTo.1":
    case "workbench.tab.goTo.2":
    case "workbench.tab.goTo.3":
    case "workbench.tab.goTo.4":
    case "workbench.tab.goTo.5":
    case "workbench.tab.goTo.6":
    case "workbench.tab.goTo.7":
    case "workbench.tab.goTo.8": {
      const target = ide.groups[GO_TO[command] ?? -1];
      if (!target) return { kind: "pass" };
      const action: IdeAction | undefined = target.activeEditorId ? { type: "ideActivate", editorId: target.activeEditorId } : undefined;
      return { kind: "apply", action, focusGroup: target.id };
    }
    case "workbench.tab.goToLast":
    case "workbench.tab.closeOthers":
    case "workbench.tab.closeToRight":
    case "workbench.tab.closeAll":
    case "workbench.tab.pin":
    case "workbench.tab.unpin":
    case "workbench.navigate.back":
    case "workbench.navigate.forward":
      return { kind: "pass" };
    default:
      return null;
  }
}

/** The MRU cycle (Control+Tab) over the active group's editors: the order and where the cycle starts. */
export function ideCycleOrder(ide: IdeState): string[] {
  return activeGroup(ide).mru;
}
