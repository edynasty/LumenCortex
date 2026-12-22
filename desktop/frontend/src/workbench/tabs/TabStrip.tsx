/*
 * The workbench's tab strip. It knows nothing about threads or Core: the app maps its resources onto
 * TabView and wires the callbacks to the workbench store.
 */
import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { ContextMenu, type ContextMenuItem } from "../../components/primitives/ContextMenu";
import { Icon } from "../../components/primitives/Icon";
import { IconButton } from "../../components/primitives/IconButton";
import type { IconName } from "../../components/primitives/icons";
import { AllTabsPopover } from "./AllTabsPopover";
import { useCloseWidthLock } from "./useCloseWidthLock";
import { useTabListScroll } from "./useTabListScroll";
import { useTabReorder } from "./useTabReorder";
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
  /** Unsaved edits: a dot in the close glyph's place until hover or keyboard focus. */
  unsaved?: boolean;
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
  /** The All Tabs list's filter field. */
  allTabsFilter: string;
  allTabsEmpty: string;
  moveLeft: string;
  moveRight: string;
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
  /** Pinning; omitted where tabs cannot be pinned (the IDE's Agent panel). */
  onPin?: (id: string) => void;
  onUnpin?: (id: string) => void;
  onReopen: () => void;
  /** Moves a tab to `toIndex` among the other tabs (the store's move). Omitted: tabs keep their order. */
  onMove?: (id: string, toIndex: number) => void;
  /** The trailing "+" in the title row: a new thread. Omitted where there is no new-thread action. */
  onNew?: () => void;
  newLabel?: string;
};

type Point = { x: number; y: number };

// A pinned tab keeps its place in the strip, so its title is shortened to fit.
const PINNED_TITLE_CHARS = 8;
// Moving the focused tab one place; the same keys move a line in JetBrains IDEs, turned sideways.
const MOVE_KEYS = { left: "⌥⇧←", right: "⌥⇧→" };

export function TabStrip({
  tabs, activeId, panelId, canReopen, labels,
  onActivate, onClose, onCloseOthers, onCloseToRight, onCloseAll, onPin, onUnpin, onReopen, onMove, newLabel, onNew,
}: Props) {
  const listRef = useRef<HTMLDivElement>(null);
  const { overflowing, clip, measure } = useTabListScroll(listRef, tabs, activeId);
  const [tabMenu, setTabMenu] = useState<{ id: string; at: Point } | null>(null);
  // The All Tabs list hangs from the button's bottom-right corner.
  const [allTabsAt, setAllTabsAt] = useState<Point | null>(null);
  // The button that opened it, where Escape gives the focus back (AllTabsPopover's returnFocus).
  const allTabsButton = useRef<HTMLButtonElement | null>(null);
  // Set by a key that closes or activates from inside the strip; the active tab takes focus after the update.
  const focusActive = useRef(false);

  // Where a tab may go, counted among the other tabs: the permanent tab stays first, pinned tabs stay
  // together after it, the rest follow. The store's move() enforces the same rule.
  const moveRange = (id: string): readonly [number, number] | null => {
    const tab = tabs.find((other) => other.id === id);
    if (!tab?.closable) return null;
    const others = tabs.filter((other) => other.id !== id);
    const fixed = others.filter((other) => !other.closable).length;
    const pinned = others.filter((other) => other.pinned).length;
    return tab.pinned ? [fixed, fixed + pinned] : [fixed + pinned, others.length];
  };
  const reorder = useTabReorder(listRef, moveRange, onMove && ((id, toIndex) => {
    focusActive.current = true;
    onMove(id, toIndex);
  }));
  const closeLock = useCloseWidthLock(listRef, tabs.length);
  // A drag measures the tabs where they stand; a lock lifting under it would move them.
  useEffect(() => {
    if (reorder.draggingId) closeLock.release(false);
  }, [reorder.draggingId]);
  /** A close with the pointer: the next tab's × comes to rest under it (DESIGN §8.6). */
  const closeByPointer = (id: string) => {
    closeLock.lockFor(id);
    onClose(id);
  };
  const moveBy = (tab: TabView, index: number, step: -1 | 1): (() => void) | null => {
    const range = onMove ? moveRange(tab.id) : null;
    const to = index + step;
    if (!onMove || !range || to < range[0] || to > range[1]) return null;
    return () => {
      focusActive.current = true;
      onMove(tab.id, to);
    };
  };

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
      tab.closable && onPin && onUnpin
        ? [tab.pinned
          ? { id: "unpin", label: labels.unpin, icon: "pin" as const, run: () => onUnpin(tab.id) }
          : { id: "pin", label: labels.pin, icon: "pin" as const, run: () => onPin(tab.id) }]
        : [],
      [
        ...[moveBy(tab, index, -1)].flatMap((run) => (run ? [{ id: "moveLeft", label: labels.moveLeft, keys: MOVE_KEYS.left, run }] : [])),
        ...[moveBy(tab, index, 1)].flatMap((run) => (run ? [{ id: "moveRight", label: labels.moveRight, keys: MOVE_KEYS.right, run }] : [])),
      ],
      canReopen ? [{ id: "reopen", label: labels.reopenClosed, icon: "history" as const, run: onReopen }] : [],
    ];
    return groups
      .filter((group) => group.length > 0)
      .flatMap((group, i): ContextMenuItem[] => (i === 0 ? group : [{ kind: "separator" }, ...group]));
  }

  const menuTab = tabs.find((tab) => tab.id === tabMenu?.id);
  // A menu is a new intent: a focus still pending from an action that changed nothing must not leave it (closing it).
  const openTabMenu = (id: string, at: Point) => { focusActive.current = false; setTabMenu({ id, at }); };

  function onTabKeyDown(event: KeyboardEvent<HTMLDivElement>, index: number, tab: TabView) {
    if ((event.shiftKey && event.key === "F10") || event.key === "ContextMenu") {
      event.preventDefault();
      const rect = event.currentTarget.getBoundingClientRect();
      openTabMenu(tab.id, { x: rect.left, y: rect.bottom });
      return;
    }
    if (event.altKey && event.shiftKey && (event.key === "ArrowLeft" || event.key === "ArrowRight")) {
      event.preventDefault();
      moveBy(tab, index, event.key === "ArrowRight" ? 1 : -1)?.();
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
    <div className="tabstrip" onPointerLeave={() => closeLock.release()}>
      <div
        ref={listRef}
        className={`tabstrip-list${clip.start ? " is-clipped-start" : ""}${clip.end ? " is-clipped-end" : ""}${reorder.draggingId ? " is-reordering" : ""}`}
        role="tablist"
        aria-label={labels.tabs}
        aria-orientation="horizontal"
        onScroll={measure}
      >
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
              // Hover turns the unsaved dot into the close glyph, so the tooltip still says it.
              title={tab.unsaved && tab.status ? `${tab.title} · ${tab.status}` : tab.title}
              className={`tab${active ? " is-active" : ""}${tab.pinned ? " is-pinned" : tab.closable ? " is-closable" : ""}${reorder.draggingId === tab.id ? " is-dragging" : ""}`}
              // A press activates, as in Safari, Chrome and VS Code, then may become a drag (useTabReorder).
              // The click that follows changes nothing; it remains for assistive technology's press.
              onPointerDown={(event) => {
                if (event.button !== 0 || event.ctrlKey) return;
                onActivate(tab.id);
                reorder.press(event, tab.id);
              }}
              {...reorder.handlers}
              onClick={() => onActivate(tab.id)}
              onMouseDown={(event) => {
                // A middle press closes the tab; the browser's autoscroll on that press is not wanted.
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1 || !tab.closable) return;
                event.preventDefault();
                closeByPointer(tab.id);
              }}
              onContextMenu={(event) => {
                event.preventDefault();
                openTabMenu(tab.id, { x: event.clientX, y: event.clientY });
              }}
              onKeyDown={(event) => onTabKeyDown(event, index, tab)}
            >
              <span className="tab-icon">
                {tab.running && tab.runningMark ? tab.runningMark : <Icon name={tab.icon} size={14} />}
                {tab.attention && <span className={`tab-dot is-${tab.attention}`} aria-hidden="true" />}
              </span>
              <span className="tab-title">{shortTitle}</span>
              {tab.pinned ? (
                // A pinned tab has no close glyph: the unsaved dot takes the pin's place.
                tab.unsaved ? <span className="draft-mark tab-unsaved" /> : <Icon name="pin" size={12} className="tab-pin" />
              ) : tab.closable ? (
                <span
                  className={`tab-close${tab.unsaved ? " is-unsaved" : ""}`}
                  aria-hidden="true"
                  // The glyph closes; a press on it neither activates the tab underneath nor starts a drag.
                  onPointerDown={(event) => event.stopPropagation()}
                  onClick={(event) => {
                    event.stopPropagation();
                    closeByPointer(tab.id);
                  }}
                >
                  {tab.unsaved && <span className="draft-mark tab-unsaved" />}
                  <Icon name="close" size={12} />
                </span>
              ) : null}
            </div>
          );
        })}
        <div ref={reorder.dropRef} className="tab-drop" aria-hidden="true" hidden />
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
          aria-haspopup="dialog"
          aria-expanded={allTabsAt !== null}
          // A press on the button while the list is open is not a press outside it: the click closes it.
          onPointerDown={(event) => {
            if (allTabsAt) event.stopPropagation();
          }}
          onClick={(event) => {
            const rect = event.currentTarget.getBoundingClientRect();
            allTabsButton.current = event.currentTarget;
            setAllTabsAt(allTabsAt ? null : { x: rect.right, y: rect.bottom });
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
      {allTabsAt && (
        <AllTabsPopover
          at={allTabsAt}
          tabs={tabs}
          activeId={activeId}
          labels={labels}
          onPick={(id) => {
            focusActive.current = true;
            onActivate(id);
          }}
          onClose={() => setAllTabsAt(null)}
          returnFocus={() => {
            if (allTabsButton.current?.isConnected) allTabsButton.current.focus();
          }}
        />
      )}
    </div>
  );
}
