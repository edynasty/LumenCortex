import { bridge } from "./bridge";
import type { Locale } from "./i18n/app-copy";
import type { CommandId } from "../workbench/commands/default-keybindings";
import { isCommandId } from "../workbench/contributions/commands";
import spec from "../workbench/contributions/native-menu.json";

// macOS shows the window's commands in the native menu bar (menu.go), and each item carries the same
// accelerator as its keymap row. While that menu is installed the webview does not handle those keys
// itself, so a command fires once; in a browser, or when the bridge reports no native menu, the keymap
// listener handles them. The menu is declared once, in native-menu.json, which Go embeds and this
// module reads (WORKBENCH_EXTENSION_DESIGN.md §4.2).
let installed = false;

export function nativeMenuInstalled(): boolean {
  return installed;
}

/** Installs the menu bar in the app language; safe to call again when the language changes. */
export async function installNativeMenu(locale: Locale): Promise<void> {
  try {
    installed = await bridge.setMenuLocale(locale);
  } catch {
    installed = false;
  }
}

export type NativeMenuItem = {
  /** What menu.go emits when the item is chosen. */
  id: string;
  menu: string;
  command: CommandId;
  /** The keymap chord the item shows; null for an item with no shortcut (reset-layout). */
  accelerator: string | null;
  labels: Record<Locale, string>;
  separatorBefore: boolean;
};

type RawItem = { id: string; command: string; accelerator: string | null; labels: Record<Locale, string>; separatorBefore?: boolean };
type RawMenu = { id: string; items: RawItem[] };

function readItems(menus: readonly RawMenu[]): NativeMenuItem[] {
  return menus.flatMap((menu) => menu.items.map((item) => {
    if (!isCommandId(item.command)) throw new Error(`native-menu.json: ${item.id} runs unknown command ${item.command}`);
    return {
      id: item.id,
      menu: menu.id,
      command: item.command,
      accelerator: item.accelerator,
      labels: item.labels,
      separatorBefore: item.separatorBefore === true,
    };
  }));
}

// The JSON module is typed from the file itself; this assignment checks it has the declared shape.
const MENUS: readonly RawMenu[] = spec.menus;

/** Every custom item of the menu bar, in menu order. */
export const NATIVE_MENU_ITEMS: readonly NativeMenuItem[] = readItems(MENUS);

const BY_ID = new Map(NATIVE_MENU_ITEMS.map((item) => [item.id, item.command]));

/** The keymap command a menu item runs; undefined for an id this build does not declare. */
export function menuCommandId(item: string): CommandId | undefined {
  return BY_ID.get(item);
}
