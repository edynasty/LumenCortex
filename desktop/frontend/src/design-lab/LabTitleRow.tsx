/*
 * One title-row specimen: the production toolbar classes, IconButton, TitleNav and TabStrip (or, with
 * the IDE in front, the production IdeTopbar), with the native traffic lights drawn where AppKit puts
 * them for the chosen configuration (docs/desktop-2.0/research/DEVIN_AX_MEASUREMENTS.md §3). Optional
 * guides mark the controls' centre line and the lights' centre line, so a misalignment is visible and
 * labelled in pixels.
 */
import { useState, type CSSProperties, type ReactNode } from "react";
import { IdeTopbar } from "../components/ide/IdeTopbar";
import { Icon } from "../components/primitives/Icon";
import { IconButton } from "../components/primitives/IconButton";
import { TitleNav } from "../components/app-shell/WorkspaceTopbar";
import { copy } from "../lib/i18n/app-copy";
import { TabStrip, type TabStripLabels, type TabView } from "../workbench/tabs/TabStrip";

/** Fixture: the IDE following a session that works in its own worktree. */
const LAB_PLACE = { path: "/Users/me/LumenCortex-Desktop", name: "LumenCortex-Desktop", loose: false };
const LAB_CHECKOUT = {
  place: LAB_PLACE,
  checkout: { key: "/Users/me/LumenCortex-Desktop/.lumencortex/worktrees/s1", session: "s1", branch: "lc/tether-fix" },
  tether: { followed: "s1", pinned: null },
  error: "",
  sessionIds: [],
  sessionTitle: () => "Fix the tether",
  onPin: () => undefined,
};

/** AppKit title-bar configurations measured on this Mac: the lights' first button x and centre y. */
export const LIGHTS = {
  none: { x: 9, y: 16, name: "无工具栏" },
  compact: { x: 12, y: 20, name: "统一紧凑工具栏" },
  unified: { x: 19, y: 26, name: "统一工具栏" },
} as const;
export type Lights = keyof typeof LIGHTS;

const labels = copy["zh-CN"];
const TAB_LABELS: TabStripLabels = {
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
};

/** Titles of the kind the product shows (thread goals, pages); they carry no one's data. */
export const SAMPLE_TABS: TabView[] = [
  { id: "home", title: "首页", icon: "project", pinned: false, closable: false },
  { id: "t1", title: "Provider 设置重构", icon: "discussion", pinned: true, closable: true },
  { id: "t2", title: "Improve review diff rendering", icon: "discussion", pinned: false, closable: true },
  { id: "t3", title: "会话标签迁移", icon: "discussion", pinned: false, closable: true, attention: "warning", status: "等待审批" },
  { id: "t4", title: "Upgrade the SQLite driver and rerun the migration tests", icon: "discussion", pinned: false, closable: true, attention: "danger", status: "失败" },
  { id: "t5", title: "设置", icon: "settings", pinned: false, closable: true },
];

type Props = {
  /** Row height in px (the --toolbar-h override). */
  height: number;
  lights: Lights;
  /** The mode selector candidate; omitted for none. */
  mode?: ReactNode;
  tabs?: TabView[];
  active?: string;
  /** A class on the specimen that overrides tokens (a tab shape, a past release). */
  variant?: string;
  guides?: boolean;
  /** Fixed specimen width; the row lays out as a window this wide would. */
  width?: number;
  /** Room under the row for an open menu. */
  tall?: boolean;
  caption: ReactNode;
  /** The IDE is in front: the title row holds the command center, not tabs (LC-D03). */
  ide?: boolean;
};

export function LabTitleRow({ height, lights, mode, tabs = SAMPLE_TABS, active = "t2", variant = "", guides = false, width, tall = false, caption, ide = false }: Props) {
  const [order, setOrder] = useState(tabs);
  const [current, setCurrent] = useState(active);
  const light = LIGHTS[lights];
  const delta = Math.abs(height / 2 - light.y);
  const style = { "--toolbar-h": `${height}px`, width } as CSSProperties;
  const move = (id: string, toIndex: number) => setOrder((list) => {
    const tab = list.find((item) => item.id === id);
    if (!tab) return list;
    const rest = list.filter((item) => item.id !== id);
    return [...rest.slice(0, toIndex), tab, ...rest.slice(toIndex)];
  });
  return (
    <figure className="lab-specimen">
      <div className={`lab-window ${variant}`} style={style}>
        <header className="toolbar">
          <span className="lab-lights" style={{ left: light.x, top: light.y - 7 }} aria-hidden="true"><i /><i /><i /></span>
          <div className="toolbar-lead lab-lead">
            <IconButton icon={<Icon name="sidebar" />} label={labels.toggleSidebar} />
            {mode}
            {!ide && <TitleNav labels={labels} canGoBack canGoForward={false} onBack={() => undefined} onForward={() => undefined} />}
          </div>
          {ide ? (
            <IdeTopbar place={LAB_PLACE} checkout={LAB_CHECKOUT} terminalOpen={false} agentPanelOpen labels={labels} onQuickOpen={() => undefined} onOpenPalette={() => undefined} onToggleTerminal={() => undefined} onToggleAgentPanel={() => undefined} />
          ) : (
          <div className="toolbar-main">
            <TabStrip
              tabs={order}
              activeId={current}
              panelId="lab-panel"
              canReopen
              labels={TAB_LABELS}
              onActivate={setCurrent}
              onClose={(id) => setOrder((list) => list.filter((item) => item.id !== id))}
              onCloseOthers={() => undefined}
              onCloseToRight={() => undefined}
              onCloseAll={() => undefined}
              onPin={() => undefined}
              onUnpin={() => undefined}
              onReopen={() => setOrder(tabs)}
              onMove={move}
              onNew={() => undefined}
              newLabel={labels.newTask}
            />
            <div className="toolbar-spacer lab-reserve" aria-hidden="true" />
            <div className="toolbar-actions">
              <IconButton icon={<Icon name="search" />} label={labels.commandPalette} />
              <IconButton icon={<Icon name="shell" />} label={labels.terminalToggle} />
              <IconButton icon={<Icon name="panel" />} label={labels.inspector} />
            </div>
          </div>
          )}
        </header>
        <div className={`lab-sheet${tall ? " is-tall" : ""}`} id="lab-panel" />
        {guides && (
          <>
            <span className="lab-guide is-controls" style={{ top: height / 2 }} aria-hidden="true" />
            <span className="lab-guide is-lights" style={{ top: light.y }} aria-hidden="true" />
          </>
        )}
      </div>
      <figcaption className="lab-caption">
        {caption}
        {guides && <span className={`lab-delta${delta > 0 ? " is-off" : ""}`}>{`行高 ${height} · ${light.name} 交通灯中心 y=${light.y} · 控件中心 y=${height / 2} · 偏差 ${delta}px`}</span>}
      </figcaption>
    </figure>
  );
}
