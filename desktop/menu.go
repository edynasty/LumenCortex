package main

import (
	"runtime"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// The native menu bar owns the app's window-level commands on macOS. Every custom item emits exactly
// one "menu:command" event carrying its command name; the frontend maps the name to a keymap command
// (lib/native-menu.ts) and runs it through the same dispatcher as the keyboard. While SetMenuLocale
// reports this menu installed, the webview does not handle the keys these items own, so each command
// fires once. No item calls the window directly: ⌘W emits close-tab, and the frontend hides the window
// through HideWindow when no tab can be closed.
const (
	menuCommandEvent = "menu:command"

	menuCommandNewThread     = "new-thread"
	menuCommandNewTab        = "new-tab"
	menuCommandCloseTab      = "close-tab"
	menuCommandReopenTab     = "reopen-tab"
	menuCommandSettings      = "settings"
	menuCommandPalette       = "palette"
	menuCommandToggleSidebar = "toggle-sidebar"
	menuCommandTogglePanel   = "toggle-panel"
	menuCommandModeAgents    = "mode-agents"
	menuCommandModeIDE       = "mode-ide"
	menuCommandQuickOpen     = "quick-open"
	menuCommandResetLayout   = "reset-layout"

	defaultMenuLocale = "zh-CN"
)

// menuLabels are the localized titles of the custom items. Wails v2.16 builds the App, Edit and
// Window menus natively with fixed English titles, so only the File and View menus follow the
// app language.
type menuLabels struct {
	file, newThread, newTab, closeTab, reopenTab, settings string
	view, palette, quickOpen, toggleSidebar, togglePanel   string
	resetLayout, modeAgents, modeIDE                       string
}

// The workspace names stay "Agents" and "IDE" in both languages: in Chinese, 智能体 already names the
// agent configuration page, and the two entries must not be confused (docs/desktop-2.0 RC-CHG-03).
func menuLabelsFor(locale string) menuLabels {
	if locale == "en" {
		return menuLabels{
			file: "File", newThread: "New Thread", newTab: "New Tab", closeTab: "Close Tab",
			reopenTab: "Reopen Closed Tab", settings: "Settings…",
			view: "View", palette: "Command Palette", quickOpen: "Go to File…",
			toggleSidebar: "Toggle Sidebar", togglePanel: "Toggle Panel", resetLayout: "Reset Layout",
			modeAgents: "Agents View", modeIDE: "IDE View",
		}
	}
	return menuLabels{
		file: "文件", newThread: "新建对话", newTab: "新建标签页", closeTab: "关闭标签页",
		reopenTab: "重新打开已关闭的标签页", settings: "设置…",
		view: "视图", palette: "命令面板", quickOpen: "转到文件…",
		toggleSidebar: "切换侧栏", togglePanel: "切换面板", resetLayout: "重置布局",
		modeAgents: "Agents 视图", modeIDE: "IDE 视图",
	}
}

// buildMenu returns the application menu: App (About, Hide, Quit), File, Edit, View and Window.
// emit receives the command name of each custom item when it is chosen.
func buildMenu(locale string, emit func(command string)) *menu.Menu {
	l := menuLabelsFor(locale)
	command := func(name string) menu.Callback {
		return func(*menu.CallbackData) { emit(name) }
	}

	file := menu.NewMenu()
	file.AddText(l.newThread, keys.CmdOrCtrl("n"), command(menuCommandNewThread))
	file.AddText(l.newTab, keys.CmdOrCtrl("t"), command(menuCommandNewTab))
	file.AddSeparator()
	file.AddText(l.closeTab, keys.CmdOrCtrl("w"), command(menuCommandCloseTab))
	file.AddText(l.reopenTab, keys.Combo("t", keys.CmdOrCtrlKey, keys.ShiftKey), command(menuCommandReopenTab))
	file.AddSeparator()
	file.AddText(l.settings, keys.CmdOrCtrl(","), command(menuCommandSettings))

	view := menu.NewMenu()
	view.AddText(l.modeAgents, keys.Combo("1", keys.ControlKey, keys.CmdOrCtrlKey), command(menuCommandModeAgents))
	view.AddText(l.modeIDE, keys.Combo("2", keys.ControlKey, keys.CmdOrCtrlKey), command(menuCommandModeIDE))
	view.AddSeparator()
	view.AddText(l.palette, keys.CmdOrCtrl("k"), command(menuCommandPalette))
	view.AddText(l.quickOpen, keys.CmdOrCtrl("p"), command(menuCommandQuickOpen))
	view.AddSeparator()
	view.AddText(l.toggleSidebar, keys.CmdOrCtrl("b"), command(menuCommandToggleSidebar))
	view.AddText(l.togglePanel, keys.CmdOrCtrl("j"), command(menuCommandTogglePanel))
	view.AddSeparator()
	view.AddText(l.resetLayout, nil, command(menuCommandResetLayout))

	return menu.NewMenuFromItems(
		menu.AppMenu(),
		menu.SubMenu(l.file, file),
		menu.EditMenu(),
		menu.SubMenu(l.view, view),
		menu.WindowMenu(),
	)
}

// emitMenuCommand forwards a chosen menu item to the frontend.
func (a *App) emitMenuCommand(command string) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, menuCommandEvent, command)
}

// hideWindow hides the app, the way ⌘H does: the window disappears and a Dock click brings it
// back. Quitting is ⌘Q's job alone, so ⌘W can never drop a run by accident. ⌘W reaches this through
// the frontend (HideWindow) when no tab can be closed.
//
// Wails v2.16 offers two primitives here. WindowHide orders the window out, but its macOS
// AppDelegate implements neither applicationShouldHandleReopen nor window restoration, so a
// window hidden that way cannot be brought back from the Dock. runtime.Hide hides the
// application ([NSApp hide:]), which AppKit reverses on a Dock click; that is the same
// user-visible result and the only one that leaves the app reachable.
func (a *App) hideWindow() {
	if a.ctx == nil {
		return
	}
	wailsruntime.Hide(a.ctx)
}

// HideWindow hides the app. The frontend calls it for ⌘W when there is no tab to close; like ⌘H it
// hides and never quits.
func (a *App) HideWindow() {
	a.hideWindow()
}

// SetMenuLocale rebuilds the native menu bar in the app language ("zh-CN" or "en") and reports
// whether a native menu is installed. It is false off macOS and before startup; the frontend then
// keeps handling those keys itself.
func (a *App) SetMenuLocale(locale string) bool {
	if runtime.GOOS != "darwin" || a.ctx == nil {
		return false
	}
	a.menuMu.Lock()
	defer a.menuMu.Unlock()
	if a.menuLocale != locale {
		wailsruntime.MenuSetApplicationMenu(a.ctx, buildMenu(locale, a.emitMenuCommand))
		a.menuLocale = locale
	}
	return true
}
