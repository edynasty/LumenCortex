/*
 * The words of Settings that the app copy does not hold: the navigation's groups, the island's section
 * and the short labels of the shared rows. One entry per language, the same keys in both.
 */
import type { Locale } from "../../lib/i18n/app-copy";

const zh = {
  groupApp: "应用",
  groupAgent: "Agent",
  groupConnections: "连接",
  groupSystem: "系统",
  moreAbout: "了解更多：{title}",
  opensModels: "在“模型与提供商”中更改",
  island: "灵动岛",
  islandShow: "显示灵动岛",
  islandShowHint: "显示运行中、需要你和已完成的对话；LumenCortex 在前台时隐藏。",
  islandDisplay: "显示位置",
  islandFront: "跟随前台窗口",
  islandMain: "主显示器",
  islandPointer: "跟随鼠标",
  islandPreview: "灵动岛预览：运行中、需要你、已完成",
  islandRunning: "运行中",
  islandWaiting: "需要你",
  islandDone: "已完成",
  versionTitle: "版本",
  projectFile: "项目位置",
  aboutConcurrency: "上限怎么算",
  daemonHow: "关闭窗口后会怎样",
  toolsSearch: "筛选工具",
  toolsNone: "没有匹配的工具",
  overrides: "已停用 {count} 个",
  deleteNamed: "删除“{name}”？",
};

export type SettingsCopy = Record<keyof typeof zh, string>;

const en: SettingsCopy = {
  groupApp: "App",
  groupAgent: "Agent",
  groupConnections: "Connections",
  groupSystem: "System",
  moreAbout: "More about {title}",
  opensModels: "Change it in Models & providers",
  island: "Dynamic Island",
  islandShow: "Show the island",
  islandShowHint: "Threads that run, need you or are done. Hides while LumenCortex is in front.",
  islandDisplay: "Display",
  islandFront: "Front window",
  islandMain: "Main display",
  islandPointer: "Pointer",
  islandPreview: "Island preview: running, needs you, done",
  islandRunning: "Running",
  islandWaiting: "Needs you",
  islandDone: "Done",
  versionTitle: "Version",
  projectFile: "Project location",
  aboutConcurrency: "how the limits count",
  daemonHow: "what happens when a window closes",
  toolsSearch: "Filter tools",
  toolsNone: "No tool matches",
  overrides: "{count} off",
  deleteNamed: "Delete “{name}”?",
};

export const settingsCopy: Record<Locale, SettingsCopy> = { "zh-CN": zh, en };
