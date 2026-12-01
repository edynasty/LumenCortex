import type { AppCopy } from "../lib/i18n/app-copy";
import type { CommandId } from "../workbench/commands/default-keybindings";
import { COMMAND_META, type CommandCategory } from "../workbench/contributions/commands";

export type { CommandCategory };

/** The title a command shows in the keyboard shortcuts pane. */
export function commandTitle(id: CommandId, labels: AppCopy): string {
  return COMMAND_META[id].title(labels);
}

/** The group a command sits under in the keyboard shortcuts pane. */
export function commandCategory(id: CommandId): CommandCategory {
  return COMMAND_META[id].category;
}
