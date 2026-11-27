/*
 * The IDE Agent panel's frame (docs/desktop-2.0/module-3-ide/DESIGN.md §3.2): a head of conversation
 * tabs with New, Recent, More and Close, over the conversation it is given. It holds no conversation
 * state: the app maps sessions to tabs and menu items and wires the callbacks.
 */
import { useState, type MouseEvent, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { TabStrip, type TabView } from "../../workbench/tabs/TabStrip";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import "./agent-panel.css";

export const AGENT_PANEL_BODY_ID = "agent-panel-body";

type Menu = { kind: "recent" | "more"; at: { x: number; y: number } };

type Props = {
  tabs: TabView[];
  activeTabId: string;
  /** The project's recent conversations, newest first. */
  recent: ContextMenuItem[];
  /** Shows the conversation in front as a tab of the Agents workspace; omitted for a new conversation. */
  onOpenInAgents?: () => void;
  labels: AppCopy;
  newLabel: string;
  onActivate: (tabId: string) => void;
  onClose: (tabId: string) => void;
  onCloseOthers: (tabId: string) => void;
  onCloseToRight: (tabId: string) => void;
  onCloseAll: () => void;
  onNew: () => void;
  onClosePanel: () => void;
  children: ReactNode;
};

export function AgentPanelFrame({
  tabs, activeTabId, recent, onOpenInAgents, labels, newLabel,
  onActivate, onClose, onCloseOthers, onCloseToRight, onCloseAll, onNew, onClosePanel, children,
}: Props) {
  const [menu, setMenu] = useState<Menu | null>(null);
  const openMenu = (kind: Menu["kind"]) => (event: MouseEvent<HTMLButtonElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    setMenu({ kind, at: { x: rect.left, y: rect.bottom + 4 } });
  };
  const closable = tabs.filter((tab) => tab.closable);
  const moreItems: ContextMenuItem[] = [
    ...(onOpenInAgents ? [{ id: "open-in-agents", label: labels.openInAgents, icon: "modeAgents" as const, run: onOpenInAgents }] : []),
    ...(onOpenInAgents && closable.length > 0 ? [{ kind: "separator" as const }] : []),
    ...(closable.some((tab) => tab.id !== activeTabId)
      ? [{ id: "close-others", label: labels.tabCloseOthers, run: () => onCloseOthers(activeTabId) }] : []),
    ...(closable.length > 0 ? [{ id: "close-all", label: labels.tabCloseAll, run: onCloseAll }] : []),
  ];
  const recentItems: ContextMenuItem[] = recent.length > 0
    ? recent
    : [{ id: "none", label: labels.noSessions, disabled: true, run: () => undefined }];

  return (
    <aside className="sheet agent-panel" aria-label={labels.agentPanel}>
      <div className="agent-panel-head">
        <TabStrip
          tabs={tabs}
          activeId={activeTabId}
          panelId={AGENT_PANEL_BODY_ID}
          canReopen={false}
          labels={{
            tabs: labels.agentPanelTabs,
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
          onActivate={onActivate}
          onClose={onClose}
          onCloseOthers={onCloseOthers}
          onCloseToRight={onCloseToRight}
          onCloseAll={onCloseAll}
          onReopen={() => undefined}
          onNew={onNew}
          newLabel={newLabel}
        />
        <div className="agent-panel-actions">
          <IconButton
            icon={<Icon name="history" />}
            label={labels.agentPanelRecent}
            aria-haspopup="menu"
            aria-expanded={menu?.kind === "recent"}
            onClick={openMenu("recent")}
          />
          {moreItems.length > 0 && (
            <IconButton
              icon={<Icon name="more" />}
              label={labels.agentPanelMore}
              aria-haspopup="menu"
              aria-expanded={menu?.kind === "more"}
              onClick={openMenu("more")}
            />
          )}
          <IconButton icon={<Icon name="close" />} label={labels.agentPanelClose} onClick={onClosePanel} />
        </div>
      </div>
      <div className="agent-panel-body" id={AGENT_PANEL_BODY_ID} role="tabpanel" aria-labelledby={`tab-${activeTabId}`}>
        {children}
      </div>
      <ContextMenu
        open={menu?.kind === "recent"}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={labels.agentPanelRecent}
        items={recentItems}
        onClose={() => setMenu(null)}
      />
      <ContextMenu
        open={menu?.kind === "more"}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={labels.agentPanelMore}
        items={moreItems}
        onClose={() => setMenu(null)}
      />
    </aside>
  );
}

export type RecentConversation = { id: string; title: string; detail: string };

/** A new conversation's shortcuts: the project's latest conversations, opened in the panel. */
export function RecentConversations({ label, items, onOpen }: { label: string; items: RecentConversation[]; onOpen: (id: string) => void }) {
  if (items.length === 0) return null;
  return (
    <section className="agent-panel-recent" aria-label={label}>
      <h3>{label}</h3>
      <ul>
        {items.map((item) => (
          <li key={item.id}>
            <button type="button" onClick={() => onOpen(item.id)}>
              <span className="agent-panel-recent-title">{item.title}</span>
              <span className="agent-panel-recent-detail">{item.detail}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
