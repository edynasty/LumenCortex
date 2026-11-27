import { LumenIndicator } from "../components/primitives/LumenIndicator";
import { useUnsavedPanes } from "../components/settings/unsaved-panes";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { AppCopy } from "../lib/i18n/app-copy";
import type { Session } from "../types";
import { TabStrip } from "../workbench/tabs/TabStrip";
import { keysFor } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { workbench } from "../workbench/store/store";
import type { AgentsState } from "../workbench/store/types";
import { tabViews } from "./tab-views";
import { reopenValid } from "./hooks/useWorkbenchRoute";

type Props = {
  state: AgentsState;
  groups: SidebarGroup[];
  sessions: Session[];
  selectedSessionId: string;
  running: boolean;
  workspace: string;
  labels: AppCopy;
  onNew: () => void;
};

/** The Agents workspace's title-row tab strip, wired to the workbench store. */
export function WorkspaceTabs({ state, groups, sessions, selectedSessionId, running, workspace, labels, onNew }: Props) {
  const chord = keysFor("workbench.tab.new")[0];
  const newLabel = chord ? `${labels.newTask} ${chordLabel(chord)}` : labels.newTask;
  const settingsUnsaved = useUnsavedPanes(workspace).size > 0;
  const views = tabViews({ tabs: state.tabs, groups, sessions, selectedSessionId, running, workspace, settingsUnsaved, labels }).map((view) =>
    view.running ? { ...view, runningMark: <LumenIndicator size={14} /> } : view,
  );
  const sessionIds = new Set(sessions.map((session) => session.id));
  // A thread deleted since it was closed must not come back.
  return (
    <TabStrip
      tabs={views}
      activeId={state.activeTabId}
      panelId="workbench-panel"
      canReopen={state.closed.length > 0}
      onNew={onNew}
      newLabel={newLabel}
      labels={{
        tabs: labels.tabsLabel,
        close: labels.tabClose,
        closeOthers: labels.tabCloseOthers,
        closeToRight: labels.tabCloseToRight,
        closeAll: labels.tabCloseAll,
        pin: labels.tabPin,
        unpin: labels.tabUnpin,
        pinned: labels.tabPinned,
        reopenClosed: labels.tabReopenClosed,
        allTabs: labels.tabAllTabs,
        allTabsFilter: labels.tabAllTabsFilter,
        allTabsEmpty: labels.tabAllTabsEmpty,
        moveLeft: labels.tabMoveLeft,
        moveRight: labels.tabMoveRight,
      }}
      onActivate={(tabId) => workbench.dispatch({ type: "activate", tabId })}
      onClose={(tabId) => workbench.dispatch({ type: "close", tabId })}
      onCloseOthers={(tabId) => workbench.dispatch({ type: "closeOthers", tabId })}
      onCloseToRight={(tabId) => workbench.dispatch({ type: "closeToRight", tabId })}
      onCloseAll={() => workbench.dispatch({ type: "closeAll" })}
      onPin={(tabId) => workbench.dispatch({ type: "pin", tabId })}
      onUnpin={(tabId) => workbench.dispatch({ type: "unpin", tabId })}
      onReopen={() => workbench.dispatch({ type: "reopen", valid: reopenValid(sessionIds) })}
      onMove={(tabId, toIndex) => workbench.dispatch({ type: "move", tabId, toIndex })}
    />
  );
}
