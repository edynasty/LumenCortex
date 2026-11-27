import { bridge, type MenuCommand } from "./bridge";
import type { Locale } from "./i18n/app-copy";
import type { CommandId } from "../workbench/commands/default-keybindings";

// macOS shows the window's commands in the native menu bar (menu.go), and each item carries the same
// accelerator as its keymap row. While that menu is installed the webview does not handle those keys
// itself, so a command fires once; in a browser, or when the bridge reports no native menu, the keymap
// listener handles them.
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

/** The keymap command a menu item runs. */
export function menuCommandId(command: MenuCommand): CommandId {
  switch (command) {
    case "new-thread": return "session.new";
    case "new-tab": return "workbench.tab.new";
    case "close-tab": return "workbench.tab.close";
    case "reopen-tab": return "workbench.tab.reopenClosed";
    case "settings": return "app.settings";
    case "palette": return "workbench.palette.commands";
    case "toggle-sidebar": return "workbench.view.toggleSidebar";
    case "toggle-panel": return "workbench.view.togglePanel";
    case "mode-agents": return "workbench.mode.agents";
    case "mode-ide": return "workbench.mode.ide";
    case "quick-open": return "ide.quickOpen";
    case "reset-layout": return "workbench.view.resetLayout";
  }
}
