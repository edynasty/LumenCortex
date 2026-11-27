/*
 * The design lab's plates. Each compares candidates for one decision in
 * docs/desktop-2.0/DESIGN_DECISIONS.md; the shipped candidate is the production component untouched,
 * the others are the same components under the token overrides in lab.css, or (for designs LC does not
 * ship: Devin's dropdown, Carbon's accent segments) small lab-only renderings of the measured shape.
 */
import type { ReactNode } from "react";
import { LumenIndicator } from "../components/primitives/LumenIndicator";
import { Icon } from "../components/primitives/Icon";
import { ActivityMatrix, CANDIDATES, Indicator, type Candidate } from "./ActivityLab";
import { copy } from "../lib/i18n/app-copy";
import { ModeSwitch, type ModeSwitchLabels } from "../workbench/mode/ModeSwitch";
import { summarizePulse, type PulseKind } from "../workbench/pulse/focus-pulse";
import type { WorkbenchMode } from "../workbench/store/types";
import { TabStrip, type TabView } from "../workbench/tabs/TabStrip";
import { LabTitleRow, SAMPLE_TABS } from "./LabTitleRow";

export const PLATES = ["heights", "tabs", "modes", "r2r3", "activity"] as const;
export type PlateId = (typeof PLATES)[number];

const labels = copy["zh-CN"];
const KIND_WORDS: Record<PulseKind, string> = { approval: "待审批", failed: "失败", blocked: "受阻", breakpoint: "断点", ready: "可交付" };
const MODE_LABELS: ModeSwitchLabels = {
  group: labels.modeGroup,
  agents: labels.modeAgents,
  ide: labels.modeIde,
  pulse: (pulse) => labels.modePulse(pulse.total, Object.entries(pulse.counts).filter(([, n]) => n > 0).map(([kind, n]) => `${n} ${KIND_WORDS[kind as PulseKind]}`).join("，")),
  views: { agents: labels.modeAgentsView, ide: labels.modeIdeView },
};
const agentsWaiting = summarizePulse([
  { id: "s1", kind: "approval", mode: "agents", title: "会话标签迁移" },
  { id: "s2", kind: "failed", mode: "agents", title: "Upgrade SQLite driver" },
], "agents");

function C({ mode = "agents", compact = false, waiting = false }: { mode?: WorkbenchMode; compact?: boolean; waiting?: boolean }) {
  return (
    <ModeSwitch
      mode={mode}
      compact={compact}
      labels={MODE_LABELS}
      shortcuts={{ agents: "⌃⌘1", ide: "⌃⌘2" }}
      pulse={waiting ? { agents: agentsWaiting } : {}}
      onChange={() => undefined}
    />
  );
}

/** Candidate A, Devin's measured dropdown: 84×28, a menu of two rows 172×30. */
function Dropdown({ open = false }: { open?: boolean }) {
  return (
    <span className="lab-dropdown">
      <button type="button" className="lab-dropdown-btn" aria-haspopup="menu" aria-expanded={open}>
        <span>{labels.modeAgents}</span>
        <Icon name="collapse" size={12} />
      </button>
      {open && (
        <span className="lab-dropdown-menu" role="menu">
          <span role="menuitemradio" aria-checked="true" className="is-checked"><Icon name="checkmark" size={14} />{labels.modeAgentsView}</span>
          <span role="menuitemradio" aria-checked="false"><span className="lab-dropdown-gap" />{labels.modeIdeView}</span>
        </span>
      )}
    </span>
  );
}

/** Candidate B, Carbon's segments: 116×26, the selected segment in the accent, a 6px static dot. */
function CarbonSegments({ dot = false }: { dot?: boolean }) {
  return (
    <span className="lab-carbon" role="radiogroup" aria-label={labels.modeGroup}>
      <span role="radio" aria-checked="true" className="is-on">{labels.modeAgents}</span>
      <span role="radio" aria-checked="false">{labels.modeIde}{dot && <i className="lab-carbon-dot" />}</span>
    </span>
  );
}

/** One tab in one state; the capture script forces :hover / :active / :focus-visible on data-force. */
function StateTab({ label, tab, active = false, force }: { label: string; tab: TabView; active?: boolean; force?: "hover" | "active" | "focus-visible" }) {
  return (
    <figure className="lab-state" data-force={force}>
      <div className="lab-state-strip">
        <TabStrip
          tabs={[tab]}
          activeId={active ? tab.id : ""}
          panelId="lab-panel"
          canReopen={false}
          labels={{ tabs: label, close: labels.tabClose, closeOthers: "", closeToRight: "", closeAll: "", pin: "", unpin: "", pinned: labels.tabPinned, reopenClosed: "", allTabs: labels.tabAllTabs, allTabsFilter: labels.tabAllTabsFilter, allTabsEmpty: labels.tabAllTabsEmpty, moveLeft: "", moveRight: "" }}
          onActivate={() => undefined}
          onClose={() => undefined}
          onCloseOthers={() => undefined}
          onCloseToRight={() => undefined}
          onCloseAll={() => undefined}
          onPin={() => undefined}
          onUnpin={() => undefined}
          onReopen={() => undefined}
        />
      </div>
      <figcaption>{label}</figcaption>
    </figure>
  );
}

const plain: TabView = { id: "p", title: "Improve review diff rendering", icon: "discussion", pinned: false, closable: true };
function StateRow({ variant }: { variant: string }) {
  return (
    <div className={`lab-states lab-window ${variant}`}>
      <StateTab label="非活动" tab={plain} />
      <StateTab label="悬停" tab={plain} force="hover" />
      <StateTab label="按下" tab={plain} force="active" />
      <StateTab label="键盘焦点" tab={plain} force="focus-visible" />
      <StateTab label="活动" tab={plain} active />
      <StateTab label="固定" tab={{ ...plain, id: "pin", title: "Provider 设置重构", pinned: true }} />
      <StateTab label="运行中" tab={{ ...plain, id: "run", title: "会话标签迁移", running: true, runningMark: <LumenIndicator size={14} /> }} />
      <StateTab label="待审批" tab={{ ...plain, id: "gate", title: "会话标签迁移", attention: "warning" }} />
      <StateTab label="失败" tab={{ ...plain, id: "bad", title: "Upgrade SQLite driver", attention: "danger" }} />
      <StateTab label="长标题截断" tab={{ ...plain, id: "long", title: "Upgrade the SQLite driver and rerun the migration tests" }} />
    </div>
  );
}

/** One activity candidate where the app shows it: a running tab, sidebar rows, the plan's state line, a load. */
function ActivityInContext({ kind }: { kind: Candidate }) {
  const mark = (size: number, tone?: "accent" | "neutral") => <Indicator kind={kind} size={size} tone={tone} phase={0.08} />;
  const name = CANDIDATES.find((candidate) => candidate.kind === kind)?.name;
  return (
    <figure className="lab-activity-context">
      <figcaption><b>{name}</b></figcaption>
      <div className="lab-states lab-window">
        <StateTab label="运行中 · 活动" tab={{ ...plain, id: "run-a", title: "会话标签迁移", running: true, runningMark: mark(14) }} active />
        <StateTab label="运行中" tab={{ ...plain, id: "run-i", title: "Upgrade SQLite driver", running: true, runningMark: mark(14) }} />
        <StateTab label="普通" tab={{ ...plain, id: "idle", title: "Provider 设置重构" }} />
      </div>
      <div className="lab-activity-rows lab-window">
        <div className="thread-row is-selected">
          <span className="thread-row-glyph">{mark(14)}</span>
          <span className="thread-row-title">会话标签迁移</span>
          <span className="thread-row-time">现在</span>
          <span className="thread-row-meta"><span className="thread-row-status hint-running">运行中</span></span>
        </div>
        <div className="thread-row">
          <span className="thread-row-glyph"><Icon name="done" size={14} className="status-glyph is-ended" /></span>
          <span className="thread-row-title">Upgrade SQLite driver</span>
          <span className="thread-row-time">2 分钟</span>
          <span className="thread-row-meta"><span className="thread-row-status is-quiet">本轮已结束</span></span>
        </div>
        <div className="lab-activity-inline">
          <span className="thread-progress-state">{mark(12)}正在运行</span>
          <span className="lab-activity-load">{mark(14, "neutral")}<span>正在读取插件…</span></span>
        </div>
      </div>
    </figure>
  );
}

const MANY: TabView[] = [
  ...SAMPLE_TABS,
  { id: "t6", title: "Context X-Ray 设计", icon: "discussion", pinned: false, closable: true },
  { id: "t7", title: "Worktree tether", icon: "discussion", pinned: false, closable: true },
  { id: "t8", title: "Release checklist", icon: "discussion", pinned: false, closable: true },
];

function Plate({ id, title, verdict, children }: { id: PlateId; title: string; verdict: ReactNode; children: ReactNode }) {
  return (
    <section className="lab-plate" data-plate={id}>
      <header className="lab-plate-head">
        <h2>{title}</h2>
        <p>{verdict}</p>
      </header>
      {children}
    </section>
  );
}

const PLATE_BODY: Record<PlateId, () => ReactNode> = {
  heights: () => (
    <Plate id="heights" title="标题行高度（RC-CHG-01 / LC-D01）" verdict="采用 40：AppKit 统一紧凑工具栏把交通灯中心放在 y=20，28px 控件与它同一中线。42、46 没有对应的原生几何，只能错位或改系统按钮的私有视图层级。">
      <LabTitleRow height={40} lights="compact" mode={<C />} guides width={1100} caption={<b>40 · 采用（R3，Devin 实测同值）</b>} />
      <LabTitleRow height={42} lights="compact" mode={<C />} guides width={1100} caption={<b>42 · Carbon 建议</b>} />
      <LabTitleRow height={46} lights="compact" mode={<C />} guides width={1100} caption={<b>46 · 折中值</b>} />
      <LabTitleRow height={52} lights="unified" mode={<C />} guides width={1100} caption={<b>52 · R2（统一工具栏）：对齐，但每屏多占 12px</b>} />
    </Plate>
  ),
  tabs: () => (
    <Plate id="tabs" title="Tab 形状与状态（RC-CHG-02 / LC-D07）" verdict="采用柔和圆角矩形 8px：胶囊在标题行里像网页筛选器，6px 在 28px 控件上偏硬；活动 = 实底 + 0.5px 描边 + 控件阴影，悬停只是浅叠层，两者不会相像。">
      {([["lab-tab-pill", "胶囊（--r-pill）"], ["", "柔和圆角 8px · 采用"], ["lab-tab-compact", "紧凑 6px（Devin 实测）"]] as const).map(([variant, name]) => (
        <div key={name} className="lab-variant">
          <LabTitleRow height={40} lights="compact" mode={<C />} variant={variant} width={1100} caption={<b>{name}</b>} />
          <StateRow variant={variant} />
        </div>
      ))}
      <LabTitleRow height={40} lights="compact" mode={<C compact />} tabs={MANY} width={560} caption={<b>560 宽 · 8 个 Tab：列表横向滚动、被裁一端渐隐、"全部标签页"出现，拖动保留区 48px 不被挤掉</b>} />
    </Plate>
  ),
  modes: () => (
    <Plate id="modes" title="模式开关（RC-CHG-03 / LC-D05 / LC-D06）" verdict="采用 C：一次点击；中性凹槽 + 凸起滑块，与活动 Tab 同材质而不用强调色，不读作第二排 Tab；28px 与 Tab 同中线；另一模式的分段承载 Focus Pulse（数字 + 形状）。">
      <LabTitleRow height={40} lights="compact" mode={<Dropdown />} width={1100} caption={<b>A · Devin 下拉（84×28）：两次点击，收起时看不到另一个模式</b>} />
      <LabTitleRow height={40} lights="compact" mode={<Dropdown open />} width={1100} tall caption={<b>A · 展开</b>} />
      <LabTitleRow height={40} lights="compact" mode={<CarbonSegments dot />} width={1100} caption={<b>B · Carbon 分段（116×26，强调色，6px 静态点）：与 28px Tab 不同高，选中段与活动 Tab 争夺注意力，提示只靠颜色</b>} />
      <LabTitleRow height={40} lights="compact" mode={<C mode="ide" waiting />} ide width={1100} caption={<b>C · 采用（IDE 在前：标题行是命令中心"项目 · 检出"；Agents 有 2 项待处理，分段上是数字 + 审批形状）</b>} />
      <LabTitleRow height={40} lights="compact" mode={<C mode="ide" compact waiting />} ide width={560} caption={<b>C · 窄窗只留图标（约 60px，比 A 的 84px 窄），计数落在图标角上</b>} />
      <LabTitleRow height={40} lights="compact" mode={<C waiting={false} />} width={1100} caption={<b>C · Agents 在前（另一模式没有待处理项时不显示计数）</b>} />
    </Plate>
  ),
  r2r3: () => (
    <Plate id="r2r3" title="R2 → R3 对照（Owner 反馈后的修订）" verdict="R3：行高 52→40，圆角按控件高度分级（Tab 10→8），活动 Tab 从仅换底色改为实底凸起；拖动保留区在任意 Tab 数量下保持 96 / 48px。">
      <LabTitleRow height={52} lights="unified" mode={<C />} tabs={MANY} variant="lab-r2" width={1100} caption={<b>R2（74b6c44）：52px，Tab 10px，活动 Tab 无描边，Tab 多时可拖动段缩到 24px</b>} />
      <LabTitleRow height={40} lights="compact" mode={<C />} tabs={MANY} width={1100} caption={<b>R3（当前）：40px，Tab 8px，活动 Tab 实底 + 描边 + 阴影，保留区 96px</b>} />
    </Plate>
  ),
  activity: () => (
    <Plate id="activity" title="活动指示（LC-D10；Owner 2026-11-25：loading 图标太丑）" verdict="采用 C · 流光环：外形始终是与状态图标同尺寸、同描边的完整圆（r10 / 1.75，与完成、失败、中断同族），运行结束时在原位从环换成勾；一束光 1.2s 匀速绕一圈、身后渐隐；只转 transform，所有实例与文档时钟同相。A1 三分转是实心渐变的品牌形，夹在线性图标里，停顿加偏心转轴读作翻滚；三点读作“正在输入”。">
      <ActivityMatrix />
      <div className="lab-activity-contexts">
        {(["a1", "arc", "comet", "comet-track", "orbit", "aperture"] as const).map((kind) => <ActivityInContext key={kind} kind={kind} />)}
      </div>
    </Plate>
  ),
};

export function Lab({ plates }: { plates: readonly PlateId[] }) {
  return (
    <main className="lab">
      {plates.map((id) => <div key={id}>{PLATE_BODY[id]()}</div>)}
    </main>
  );
}
