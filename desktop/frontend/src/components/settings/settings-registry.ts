/*
 * The settings registry (module-1-shell DESIGN §7.7): what Settings holds, where each item lives and
 * what it is found by. Metadata only — every value is still read and written through its pane's own
 * interface. Shortcut rows come from the keymap, so the registry never lists a key the app lacks.
 */
import { commandCategory, commandTitle, type CommandCategory } from "../../app/command-titles";
import { copy, type AppCopy, type Locale } from "../../lib/i18n/app-copy";
import { normalizeQuery } from "../../lib/search-text";
import { DEFAULT_KEYBINDINGS, keysFor, type CommandId } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { paletteNames, settingsCopy, type SettingsCopy } from "./settings-copy";
import type { SettingsPane } from "./SettingsView";

/** Where a value is kept: this Mac's app data, the global configuration shared with the CLI, or the project. */
export type SettingScope = "local" | "global" | "project";
/** When a saved value is used (§7.8). No setting needs the app restarted; a debugger setting needs the project opened again. */
export type SettingEffect = "now" | "nextRun" | "mcpNextStart" | "nextOpen";

type TitleKey = {
  [K in keyof AppCopy]: AppCopy[K] extends string ? K : never;
}[keyof AppCopy];

type Definition = {
  id: string;
  pane: SettingsPane;
  /** The item's `data-setting` value on its pane; none when the entry is the whole pane. */
  anchor?: string;
  title: TitleKey | { own: keyof SettingsCopy };
  /** Words it is found by besides its title, in both languages whatever the interface language. */
  keywords: readonly string[];
  scopes: readonly SettingScope[];
  effect?: SettingEffect;
};

export type SettingEntry = Omit<Definition, "title" | "keywords"> & {
  /** The title in the interface language. */
  title: string;
  /** Normalised match text: the titles in both languages, then the keywords. */
  titles: readonly string[];
  keywords: readonly string[];
};

const DEFINITIONS: readonly Definition[] = [
  {
    id: "general.theme", pane: "general", anchor: "general.theme", title: "theme", scopes: ["local"], effect: "now",
    keywords: ["appearance", "dark", "light", "dark mode", "system", "color", "colour", "外观", "深色", "浅色", "暗色", "跟随系统", "颜色"],
  },
  {
    id: "general.palette", pane: "general", anchor: "general.palette", title: { own: "palette" }, scopes: ["local"], effect: "now",
    keywords: ["accent", "colour", "theme color", "custom", "seed", "HEX", "harmony", "自定义", "种子色", "色相", "浸染", "配色", "强调色", "颜色", ...Object.values(paletteNames["zh-CN"]), ...Object.values(paletteNames.en)],
  },
  {
    id: "general.language", pane: "general", anchor: "general.language", title: "languageLabel", scopes: ["local"], effect: "now",
    keywords: ["language", "locale", "chinese", "english", "语言", "中文", "英文", "界面语言"],
  },
  {
    id: "general.island", pane: "general", anchor: "general.island", title: { own: "island" }, scopes: ["local"], effect: "now",
    keywords: ["dynamic island", "notch", "notification", "display", "screen", "menu bar", "灵动岛", "刘海", "通知", "提醒", "显示器", "屏幕"],
  },
  {
    id: "general.defaultModel", pane: "general", anchor: "general.defaultModel", title: "settingsDefaultModel", scopes: ["global", "project"], effect: "nextRun",
    keywords: ["default model", "model", "fast", "priority", "默认模型", "模型", "加速"],
  },
  {
    id: "general.concurrency", pane: "general", anchor: "general.concurrency", title: "settingsConcurrency", scopes: ["global"], effect: "nextRun",
    keywords: ["concurrency", "parallel", "max agents", "children", "subagents", "limit", "并发", "并行", "同时运行", "子智能体", "上限"],
  },
  {
    id: "models", pane: "models", title: "settingsModels", scopes: ["global", "project"], effect: "nextRun",
    keywords: [
      "provider", "model", "api key", "key", "base url", "endpoint", "openai", "anthropic", "deepseek", "openrouter",
      "fast", "prompt cache", "promptCache", "缓存", "加速",
      "context window", "reasoning", "advanced json", "yaml", "roles", "service tier", "提供商", "模型", "密钥", "接口地址", "上下文", "推理", "高级", "角色", "服务档位",
    ],
  },
  {
    id: "agents", pane: "agents", title: "settingsAgents", scopes: ["global"], effect: "nextRun",
    keywords: [
      "agent", "preset", "specialist", "instructions", "system prompt", "prompt", "effort", "delegation", "ceiling",
      "智能体", "预设", "专家", "指令", "提示词", "系统提示", "强度", "委派",
    ],
  },
  {
    id: "permissions", pane: "permissions", title: "settingsPermissions", scopes: ["global", "project"], effect: "nextRun",
    keywords: ["permission", "allow", "ask", "deny", "approve", "approval", "tool", "bash", "shell", "write", "edit", "权限", "允许", "询问", "拒绝", "审批", "工具"],
  },
  {
    id: "mcp", pane: "mcp", title: "settingsMcp", scopes: ["global", "project"], effect: "mcpNextStart",
    keywords: ["mcp", "server", "model context protocol", "stdio", "tools", "服务器", "工具"],
  },
  {
    id: "skills", pane: "skills", title: "settingsSkills", scopes: ["global", "project"], effect: "nextRun",
    keywords: ["skill", "skill.md", "技能"],
  },
  {
    id: "plugins", pane: "plugins", title: "settingsPlugins", scopes: ["global"], effect: "now",
    keywords: ["plugin", "extension", "import", "omp", "oh-my-pi", "activity bar", "rail", "插件", "扩展", "导入", "活动栏"],
  },
  {
    id: "debug.discover", pane: "debug", anchor: "debug.discover", title: "settingsDebugDiscover", scopes: ["local"], effect: "nextOpen",
    keywords: [
      "debug", "debugger", "dap", "lldb", "lldb-dap", "delve", "dlv", "debugpy", "js-debug", "breakpoint", "run and debug",
      "调试", "调试器", "断点", "运行和调试",
    ],
  },
  {
    id: "workspace", pane: "workspace", title: "settingsTrust", scopes: ["global"], effect: "nextRun",
    keywords: ["trust", "trusted", "untrusted", "security", "lumencortex.yaml", "lumencortex.yml", "lumencortex.json", "config file", "信任", "受信任", "安全", "配置文件"],
  },
  {
    id: "shortcuts", pane: "shortcuts", title: "settingsShortcuts", scopes: [],
    keywords: ["keyboard", "shortcut", "hotkey", "keybinding", "keys", "快捷键", "键位", "按键", "热键"],
  },
  {
    id: "about", pane: "about", title: "settingsAbout", scopes: [],
    keywords: ["version", "build", "about", "commit", "core", "database", "icon", "版本", "构建", "关于", "数据库", "图标"],
  },
  {
    id: "about.update", pane: "about", anchor: "about.update", title: "updateTitle", scopes: [],
    keywords: ["update", "upgrade", "download", "release notes", "更新", "升级", "下载", "版本说明"],
  },
  {
    id: "about.daemon", pane: "about", anchor: "about.daemon", title: "daemonTitle", scopes: [],
    keywords: ["daemon", "service", "background", "quiesce", "stop", "后台", "服务", "停止", "暂停"],
  },
];

/** The scope a pane shows beside its title; panes with their own scope switch, or mixed scopes, show none. */
export const PANE_SCOPE: Partial<Record<SettingsPane, SettingScope>> = {
  agents: "global",
  plugins: "global",
  workspace: "global",
};

const LOCALES = Object.keys(copy) as Locale[];

const titleIn = (title: Definition["title"], locale: Locale) =>
  typeof title === "string" ? copy[locale][title] : settingsCopy[locale][title.own];

const CATEGORY_ORDER: { key: CommandCategory; label: TitleKey }[] = [
  { key: "tabs", label: "shortcutsTabs" },
  { key: "navigation", label: "shortcutsNavigation" },
  { key: "view", label: "shortcutsView" },
  { key: "debug", label: "shortcutsDebug" },
  { key: "app", label: "shortcutsApp" },
];

export type ShortcutRow = { id: CommandId; title: string; keys: string[] };
export type ShortcutGroup = { key: CommandCategory; title: string; rows: ShortcutRow[] };

/** The keymap's commands with a default key, grouped for the shortcuts pane. */
export function shortcutGroups(labels: AppCopy): ShortcutGroup[] {
  const ids: CommandId[] = [];
  for (const row of DEFAULT_KEYBINDINGS) if (!ids.includes(row.command)) ids.push(row.command);
  return CATEGORY_ORDER.map(({ key, label }) => ({
    key,
    title: labels[label],
    rows: ids
      .filter((id) => commandCategory(id) === key)
      .map((id) => ({ id, title: commandTitle(id, labels), keys: keysFor(id).map(chordLabel) })),
  }));
}

/** The `data-setting` anchor of a shortcut's row in the shortcuts pane. */
export const shortcutAnchor = (id: CommandId) => `shortcut.${id}`;

/** Every searchable item, in the order the panes show them: the registry, then one row per shortcut. */
export function settingsEntries(locale: Locale): SettingEntry[] {
  const labels = copy[locale];
  const titles = (title: (locale: Locale) => string) => [...new Set(LOCALES.map((each) => normalizeQuery(title(each))))];
  const registered = DEFINITIONS.map((definition): SettingEntry => ({
    ...definition,
    title: titleIn(definition.title, locale),
    titles: titles((each) => titleIn(definition.title, each)),
    keywords: definition.keywords.map(normalizeQuery),
  }));
  const shortcuts = shortcutGroups(labels).flatMap((group) => group.rows).map((row): SettingEntry => ({
    id: shortcutAnchor(row.id),
    pane: "shortcuts",
    anchor: shortcutAnchor(row.id),
    title: row.title,
    titles: titles((each) => commandTitle(row.id, copy[each])),
    keywords: row.keys.map(normalizeQuery),
    scopes: [],
  }));
  return [...registered, ...shortcuts];
}

// A title outranks a keyword; within each, a whole match outranks a prefix, and a prefix any other match.
function score(text: string, word: string, title: boolean): number {
  const base = title ? 4 : 1;
  if (text === word) return base + 3;
  if (text.startsWith(word)) return base + 2;
  if (text.split(/[\s/·&-]+/).some((part) => part.startsWith(word))) return base + 1;
  return text.includes(word) ? base : 0;
}

/**
 * The entries every word of the query matches, best first. Among equal scores the closer match wins
 * (fewer characters beyond the query in the text that matched: "agent" puts Agents before Agent
 * concurrency), then registry order.
 */
export function searchSettings(entries: readonly SettingEntry[], query: string): SettingEntry[] {
  const words = normalizeQuery(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const ranked: { entry: SettingEntry; total: number; slack: number; order: number }[] = [];
  entries.forEach((entry, order) => {
    let total = 0;
    let slack = 0;
    for (const word of words) {
      let best = 0;
      let bestSlack = Infinity;
      const consider = (text: string, title: boolean) => {
        const value = score(text, word, title);
        const extra = text.length - word.length;
        if (value > best || (value > 0 && value === best && extra < bestSlack)) {
          best = value;
          bestSlack = extra;
        }
      };
      for (const text of entry.titles) consider(text, true);
      for (const text of entry.keywords) consider(text, false);
      if (best === 0) return;
      total += best;
      slack += bestSlack;
    }
    ranked.push({ entry, total, slack, order });
  });
  return ranked.sort((a, b) => b.total - a.total || a.slack - b.slack || a.order - b.order).map((item) => item.entry);
}
