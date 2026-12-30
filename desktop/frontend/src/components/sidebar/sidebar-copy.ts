/* The words of the sidebar and of the project picker. */
import type { Locale } from "../../lib/i18n/app-copy";
import type { ListedThread, ProjectMark } from "../../lib/projects";
import { toolVerb } from "../../lib/tool-verbs";

type SidebarCopy = {
  pinned: string;
  projects: string;
  /** Conversations that belong to no project: the section, the picker's choice. */
  loose: string;
  looseHint: string;
  filter: string;
  addProject: string;
  /** A new conversation in a project. */
  newIn: (project: string) => string;
  newLoose: string;
  projectMenu: (project: string) => string;
  sessionsOf: string;
  importHere: string;
  importPosition: string;
  pinToFooter: string;
  returnToNav: string;
  reveal: string;
  copyPath: string;
  moveUp: string;
  moveDown: string;
  remove: string;
  missing: string;
  unreadable: string;
  more: (n: number) => string;
  fewer: string;
  noThreads: string;
  /** What a running thread says while it is between steps. */
  working: string;
  waiting: string;
  child: (parent: string) => string;
  unseen: string;
  marks: Record<ProjectMark, string>;
  pickProject: string;
  searchProjects: string;
  openFolder: string;
  noProjects: string;
};

export const sidebarCopy: Record<Locale, SidebarCopy> = {
  "zh-CN": {
    pinned: "已固定",
    projects: "项目",
    loose: "无项目",
    looseHint: "使用单独的对话目录，工具权限不变",
    filter: "筛选对话",
    addProject: "打开项目…",
    newIn: (project) => `在 ${project} 中新建对话`,
    newLoose: "新建无项目对话",
    projectMenu: (project) => `${project} 的更多操作`,
    sessionsOf: "查看全部会话",
    importHere: "导入会话到此项目…",
    importPosition: "拖动调整位置，或按 Shift+F10 打开位置菜单",
    pinToFooter: "固定到底部",
    returnToNav: "移回导航栏",
    reveal: "在访达中显示",
    copyPath: "复制路径",
    moveUp: "上移",
    moveDown: "下移",
    remove: "从列表移除",
    missing: "文件夹不在了",
    unreadable: "读不到这个项目的对话",
    more: (n) => `显示其余 ${n} 个`,
    fewer: "收起",
    noThreads: "开始第一个对话",
    working: "正在处理",
    waiting: "等你批准",
    child: (parent) => `来自 ${parent}`,
    unseen: "有新结果",
    marks: { gate: "有对话等你批准", failed: "有对话失败了", running: "有对话在运行", unseen: "有新结果" },
    pickProject: "选择项目",
    searchProjects: "搜索项目",
    openFolder: "打开其他文件夹…",
    noProjects: "没有匹配的项目",
  },
  en: {
    pinned: "Pinned",
    projects: "Projects",
    loose: "No project",
    looseHint: "Uses a separate folder with the same tool permissions",
    filter: "Filter threads",
    addProject: "Open project…",
    newIn: (project) => `New thread in ${project}`,
    newLoose: "New thread with no project",
    projectMenu: (project) => `More actions for ${project}`,
    sessionsOf: "Show all sessions",
    importHere: "Import sessions into this project…",
    importPosition: "Drag to move, or press Shift+F10 for placement options",
    pinToFooter: "Pin to bottom",
    returnToNav: "Move back to navigation",
    reveal: "Reveal in Finder",
    copyPath: "Copy path",
    moveUp: "Move up",
    moveDown: "Move down",
    remove: "Remove from list",
    missing: "Folder is gone",
    unreadable: "Can't read this project's threads",
    more: (n) => `Show ${n} more`,
    fewer: "Show fewer",
    noThreads: "Start the first thread",
    working: "Working",
    waiting: "Waiting for your approval",
    child: (parent) => `From ${parent}`,
    unseen: "New result",
    marks: { gate: "A thread needs your approval", failed: "A thread failed", running: "A thread is running", unseen: "New result" },
    pickProject: "Choose a project",
    searchProjects: "Search projects",
    openFolder: "Open another folder…",
    noProjects: "No matching project",
  },
};

/** A thread's second line: what its run is on, or where a child belongs. Quiet threads have none. */
export function threadNote(thread: ListedThread, locale: Locale): string {
  const copy = sidebarCopy[locale];
  if (thread.phase === "running") {
    return thread.step ? [toolVerb(thread.step.tool, locale), thread.step.target].filter(Boolean).join(" ") : copy.working;
  }
  if (thread.parent) return copy.child(thread.parent);
  return thread.phase === "gate" ? copy.waiting : "";
}

const SPANS: [number, string, string][] = [
  [7 * 86_400, "周", "w"],
  [86_400, "天", "d"],
  [3_600, "小时", "h"],
  [60, "分钟", "m"],
];

/** "18分钟" / "18m": how long ago, in as little room as a row has. */
export function age(iso: string, now: number, locale: Locale): string {
  const time = Date.parse(iso);
  if (Number.isNaN(time)) return "";
  const seconds = Math.max(0, (now - time) / 1000);
  const span = SPANS.find(([size]) => seconds >= size);
  if (!span) return locale === "zh-CN" ? "刚刚" : "now";
  return `${Math.floor(seconds / span[0])}${locale === "zh-CN" ? span[1] : span[2]}`;
}
