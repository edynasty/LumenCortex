/*
 * The words of Settings that the app copy does not hold: the navigation's groups, the island's section
 * and the short labels of the shared rows. One entry per language, the same keys in both.
 */
import type { Locale } from "../../lib/i18n/app-copy";
import type { Palette } from "../../lib/theme";

export const paletteNames: Record<Locale, Record<Palette, string>> = {
  "zh-CN": {
    default: "默认蓝", graphite: "石墨灰", ocean: "深海蓝", jade: "松柏绿", earth: "大地色",
    morandi: "莫兰迪", macaron: "马卡龙", pop: "波普色", aurora: "极光夜",
  },
  en: {
    default: "Default", graphite: "Graphite", ocean: "Ocean", jade: "Jade", earth: "Earth",
    morandi: "Morandi", macaron: "Macaron", pop: "Pop", aurora: "Aurora",
  },
};

const zh = {
  groupApp: "应用",
  palette: "主题色",
  pinSeed: "固定种子色", seed: "选择种子色", seedHex: "种子色 HEX", seedError: "请输入六位 HEX 色值，当前配色未改变。",
  resetPalette: "还原色系", quickSeeds: "常用种子色", vibrancy: "色彩风格", harmony: "配色关系", adjust: "微调", hue: "色相", tint: "底色浸染",
  natural: "自然", muted: "低彩度", macaron: "马卡龙", vivid: "鲜明", split: "分裂互补", analogous: "邻近色", complementary: "互补色", triadic: "三角色", monochrome: "单色阶",
  groupAgent: "Agent",
  groupConnections: "连接",
  groupSystem: "系统",
  moreAbout: "了解更多：{title}",
  opensModels: "在“模型与提供商”中更改",
  island: "灵动岛",
  islandShow: "显示灵动岛",
  islandShowHint: "仅在带刘海的屏幕上显示。LumenCortex 在后台时，将指针停在刘海处可查看会话。",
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
  palette: "Color palette",
  pinSeed: "Lock seed", seed: "Pick seed color", seedHex: "Seed HEX", seedError: "Enter a six-digit HEX color. The last valid color is still in use.",
  resetPalette: "Reset family", quickSeeds: "Quick colors", vibrancy: "Color style", harmony: "Harmony", adjust: "Fine-tune", hue: "Hue", tint: "Surface tint",
  natural: "Natural", muted: "Muted", macaron: "Macaron", vivid: "Vivid", split: "Split complement", analogous: "Analogous", complementary: "Complementary", triadic: "Triadic", monochrome: "Monochrome",
  groupAgent: "Agent",
  groupConnections: "Connections",
  groupSystem: "System",
  moreAbout: "More about {title}",
  opensModels: "Change it in Models & providers",
  island: "Dynamic Island",
  islandShow: "Show the island",
  islandShowHint: "On displays with a notch, hover over it to see sessions while LumenCortex is in the background.",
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
