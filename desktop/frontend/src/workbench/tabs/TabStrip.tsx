/*
 * The workbench's tab strip. It knows nothing about threads or Core: the app maps its resources onto
 * TabView and wires the callbacks to the workbench store.
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { ContextMenu, type ContextMenuItem } from "../../components/primitives/ContextMenu";
import { Icon } from "../../components/primitives/Icon";
import { IconButton } from "../../components/primitives/IconButton";
import type { IconName } from "../../components/primitives/icons";
import "./tabs.css";

export type TabView = {
  id: string;
  title: string;
  icon: IconName;
  pinned: boolean;
  /** False for the permanent first tab. */
  closable: boolean;
  /** Shows the running mark in place of the icon. */
  running?: boolean;
  /** The running mark itself; the strip stays free of the app's components. */
  runningMark?: ReactNode;
  attention?: "warning" | "danger";
  /** Spoken after the title, e.g. "运行中". */
  status?: string;
};

export type TabStripLabels = {
  tabs: string;
  close: string;
  closeOthers: string;
  closeToRight: string;
  closeAll: string;
  pin: string;
  unpin: string;
  pinned: string;
  reopenClosed: string;
  allTabs: string;
};

type Props = {
  tabs: TabView[];
  activeId: string;
  /** Id of the element with role="tabpanel". */
  panelId: string;
  canReopen: boolean;
  labels: TabStripLabels;
  onActivate: (id: string) => void;
  onClose: (id: string) => void;
  onCloseOthers: (id: string) => void;
  onCloseToRight: (id: string) => void;
  onCloseAll: () => void;
  onPin: (id: string) => void;
  onUnpin: (id: string) => void;
  onReopen: () => void;
  /** The trailing "+" in the title row: a new thread. Omitted where there is no new-thread action. */
  onNew?: () => void;
  newLabel?: string;
};

type Point = { x: number; y: number };

// A pinned tab keeps its place in the strip, so its title is shortened to fit.
const PINNED_TITLE_CHARS = 8;

export function TabStrip({
  tabs, activeId, panelId, canReopen, labels,
  onActivate, onClose, onCloseOthers, onCloseToRight, onCloseAll, onPin, onUnpin, onReopen, onNew, newLabel,
}: Props) {
  const listRef = useRef<HTMLDivElement>(null);
  const [overflowing, setOverflowing] = useState(false);
  const [tabMenu, setTabMenu] = useState<{ id: string; at: Point } | null>(null);
  const [allTabsAt, setAllTabsAt] = useState<Point | null>(null);
  // Set by a key that closes or activates from inside the strip; the active tab takes focus after the update.
  const focusActive = useRef(false);

  const revealActive = useCallback(() => {
    listRef.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, []);
  const measure = useCallback(() => {
    const list = listRef.current;
    if (list) setOverflowing(list.scrollWidth > list.clientWidth);
  }, []);
  useLayoutEffect(measure, [tabs, measure]);
  useLayoutEffect(() => {
    const list = listRef.current;
    if (!list || typeof ResizeObserver === "undefined") return;
    // A resize can push the active tab out of view, so it is brought back in as the list changes size.
    const observer = new ResizeObserver(() => {
      measure();
      revealActive();
    });
    observer.observe(list);
    return () => observer.disconnect();
  }, [measure, revealActive]);

  useEffect(revealActive, [activeId, revealActive]);

  useEffect(() => {
    if (!focusActive.current) return;
    focusActive.current = false;
    listRef.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus();
  });

  const moveTo = (target: TabView) => {
    document.getElementById(`tab-${target.id}`)?.focus();
    onActivate(target.id);
  };

  const closesInBulk = (tab: TabView) => tab.closable && !tab.pinned;

  function tabMenuItems(tab: TabView): ContextMenuItem[] {
    const index = tabs.indexOf(tab);
    const run = (action: () => void) => () => {
      focusActive.current = true;
      action();
    };
    const groups: ContextMenuItem[][] = [
      [
        ...(tab.closable ? [{ id: "close", label: labels.close, icon: "close" as const, run: run(() => onClose(tab.id)) }] : []),
        ...(tabs.some((other) => other.id !== tab.id && closesInBulk(other))
          ? [{ id: "closeOthers", label: labels.closeOthers, run: run(() => onCloseOthers(tab.id)) }] : []),
        ...(tabs.slice(index + 1).some(closesInBulk)
          ? [{ id: "closeToRight", label: labels.closeToRight, run: run(() => onCloseToRight(tab.id)) }] : []),
        ...(tabs.some(closesInBulk)
          ? [{ id: "closeAll", label: labels.closeAll, run: run(onCloseAll) }] : []),
      ],
      tab.closable
        ? [tab.pinned
          ? { id: "unpin", label: labels.unpin, icon: "pin" as const, run: () => onUnpin(tab.id) }
          : { id: "pin", label: labels.pin, icon: "pin" as const, run: () => onPin(tab.id) }]
        : [],
      canReopen ? [{ id: "reopen", label: labels.reopenClosed, icon: "history" as const, run: onReopen }] : [],
    ];
    return groups
      .filter((group) => group.length > 0)
      .flatMap((group, i): ContextMenuItem[] => (i === 0 ? group : [{ kind: "separator" }, ...group]));
  }

  const allTabsItems: ContextMenuItem[] = tabs.map((tab) => ({
    id: tab.id,
    label: tab.title,
    icon: tab.icon,
    checked: tab.id === activeId,
    run: () => {
      focusActive.current = true;
      onActivate(tab.id);
    },
  }));

  const menuTab = tabs.find((tab) => tab.id === tabMenu?.id);

  function onTabKeyDown(event: KeyboardEvent<HTMLDivElement>, index: number, tab: TabView) {
    if ((event.shiftKey && event.key === "F10") || event.key === "ContextMenu") {
      event.preventDefault();
      const rect = event.currentTarget.getBoundingClientRect();
      setTabMenu({ id: tab.id, at: { x: rect.left, y: rect.bottom } });
      return;
    }
    switch (event.key) {
      case "ArrowLeft":
      case "ArrowRight": {
        event.preventDefault();
        const next = tabs[index + (event.key === "ArrowRight" ? 1 : -1)];
        if (next) moveTo(next);
        break;
      }
      case "Home":
        event.preventDefault();
        moveTo(tabs[0]);
        break;
      case "End":
        event.preventDefault();
        moveTo(tabs[tabs.length - 1]);
        break;
      case "Delete":
        if (!tab.closable) break;
        event.preventDefault();
        focusActive.current = true;
        onClose(tab.id);
        break;
    }
  }

  return (
    <div className="tabstrip">
      <div ref={listRef} className="tabstrip-list" role="tablist" aria-label={labels.tabs} aria-orientation="horizontal">
        {tabs.map((tab, index) => {
          const active = tab.id === activeId;
          const shortTitle = tab.pinned && [...tab.title].length > PINNED_TITLE_CHARS
            ? `${[...tab.title].slice(0, PINNED_TITLE_CHARS).join("")}…`
            : tab.title;
          const name = [tab.title, tab.status, tab.pinned ? labels.pinned : ""].filter(Boolean).join(", ");
          return (
            <div
              key={tab.id}
              id={`tab-${tab.id}`}
              role="tab"
              aria-selected={active}
              aria-controls={panelId}
              aria-label={name}
              tabIndex={active ? 0 : -1}
              title={tab.title}
              className={`tab${active ? " is-active" : ""}${tab.pinned ? " is-pinned" : ""}`}
              onClick={() => onActivate(tab.id)}
              onMouseDown={(event) => {
                // A middle press closes the tab; the browser's autoscroll on that press is not wanted.
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1 || !tab.closable) return;
                event.preventDefault();
                onClose(tab.id);
              }}
              onContextMenu={(event) => {
                event.preventDefault();
                setTabMenu({ id: tab.id, at: { x: event.clientX, y: event.clientY } });
              }}
              onKeyDown={(event) => onTabKeyDown(event, index, tab)}
            >
              <span className="tab-icon">
                {tab.running && tab.runningMark ? tab.runningMark : <Icon name={tab.icon} size={14} />}
                {tab.attention && <span className={`tab-dot is-${tab.attention}`} aria-hidden="true" />}
              </span>
              <span className="tab-title">{shortTitle}</span>
              {tab.pinned ? (
                <Icon name="pin" size={12} className="tab-pin" />
              ) : tab.closable ? (
                <span
                  className="tab-close"
                  aria-hidden="true"
                  onClick={(event) => {
                    // The glyph closes; it must not also activate the tab underneath it.
                    event.stopPropagation();
                    onClose(tab.id);
                  }}
                >
                  <Icon name="close" size={12} />
                </span>
              ) : null}
            </div>
          );
        })}
      </div>
      {onNew && (
        <IconButton
          className="tabstrip-new no-drag"
          icon={<Icon name="plus" />}
          label={newLabel ?? "New"}
          onClick={onNew}
        />
      )}
      {overflowing && (
        <IconButton
          className="no-drag"
          icon={<Icon name="list" />}
          label={labels.allTabs}
          aria-haspopup="menu"
          aria-expanded={allTabsAt !== null}
          onClick={(event) => {
            const rect = event.currentTarget.getBoundingClientRect();
            setAllTabsAt({ x: rect.left, y: rect.bottom });
          }}
        />
      )}
      <ContextMenu
        open={menuTab !== undefined}
        at={tabMenu?.at ?? { x: 0, y: 0 }}
        label={labels.tabs}
        items={menuTab ? tabMenuItems(menuTab) : []}
        onClose={() => setTabMenu(null)}
      />
      <ContextMenu
        open={allTabsAt !== null}
        at={allTabsAt ?? { x: 0, y: 0 }}
        label={labels.allTabs}
        items={allTabsItems}
        onClose={() => setAllTabsAt(null)}
      />
    </div>
  );
}
