/*
 * The workbench's built-in view contributions, declared once: the Agents pages (the rail) and the IDE
 * views (the activity bar). It is VS Code's declarative contribution model at the size LC needs - an
 * id, an icon, a title and the command that shows it - so the rail, the activity bar, the tab strip,
 * the command palette and the shortcuts pane read the same entry, and a view is added or renamed in
 * one place.
 *
 * Only LC's own views live here. Plugin views and commands arrive through Core's plugin contract
 * (Host Platform HP-21, declarative contributions); until it is frozen the rail shows only what Core
 * already reports for a plugin (lib/plugins.ts), and nothing here invents a plugin contribution format.
 */
import type { IconName } from "../../components/primitives/icons";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { CommandId } from "../commands/default-keybindings";
import type { IdeView } from "../store/types";

/** The pages of the Agents workspace, in the rail's order. */
export type AgentsPage = "threads" | "sessions" | "context" | "scm" | "muse";

export type ViewLabels = Pick<AppCopy, "threadsPage" | "allSessions" | "contextPage" | "sourceControl" | "botPage" | "ideExplorer" | "ideSearch" | "ideDebug">;

export type ViewContribution<Id extends string> = {
  id: Id;
  icon: IconName;
  title: (labels: ViewLabels) => string;
};

export type IdeViewContribution = ViewContribution<IdeView> & {
  /** The command that shows the view (and folds the side bar when it is already in front). */
  command: CommandId;
};

export const AGENTS_PAGES: readonly ViewContribution<AgentsPage>[] = [
  { id: "threads", icon: "discussion", title: (labels) => labels.threadsPage },
  { id: "sessions", icon: "sessions", title: (labels) => labels.allSessions },
  { id: "context", icon: "context", title: (labels) => labels.contextPage },
  { id: "scm", icon: "worktree", title: (labels) => labels.sourceControl },
  { id: "muse", icon: "subagent", title: (labels) => labels.botPage },
];

export const IDE_VIEWS: readonly IdeViewContribution[] = [
  { id: "explorer", icon: "explorer", title: (labels) => labels.ideExplorer, command: "ide.view.explorer" },
  { id: "search", icon: "search", title: (labels) => labels.ideSearch, command: "ide.view.search" },
  { id: "scm", icon: "worktree", title: (labels) => labels.sourceControl, command: "ide.view.scm" },
  { id: "debug", icon: "debug", title: (labels) => labels.ideDebug, command: "ide.view.debug" },
];

export function agentsPage(id: AgentsPage): ViewContribution<AgentsPage> {
  return AGENTS_PAGES.find((page) => page.id === id)!;
}

/** The Agents page a tab of kind "page" shows, or undefined for a key this build does not know. */
export function agentsPageFor(key: string): ViewContribution<AgentsPage> | undefined {
  return AGENTS_PAGES.find((page) => page.id === key);
}

export function ideView(id: IdeView): IdeViewContribution {
  return IDE_VIEWS.find((view) => view.id === id)!;
}

/** The IDE view a command shows, if it is one of the view commands. */
export function ideViewForCommand(command: CommandId): IdeViewContribution | undefined {
  return IDE_VIEWS.find((view) => view.command === command);
}
