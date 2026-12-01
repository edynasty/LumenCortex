package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// The native menu bar owns the app's window-level commands on macOS. Every custom item emits exactly
// one "menu:command" event carrying its item id; the frontend maps the id to a keymap command
// (lib/native-menu.ts) and runs it through the same dispatcher as the keyboard. While SetMenuLocale
// reports this menu installed, the webview does not handle the keys these items own, so each command
// fires once. No item calls the window directly: ⌘W emits close-tab, and the frontend hides the window
// through HideWindow when no tab can be closed.
//
// The items, their order, separators, titles and accelerators are declared once in
// frontend/src/workbench/contributions/native-menu.json, which the frontend reads as well
// (WORKBENCH_EXTENSION_DESIGN.md §4.2, DT-01b). Accelerators use the keymap's chord syntax.
const (
	menuCommandEvent  = "menu:command"
	defaultMenuLocale = "zh-CN"
)

//go:embed frontend/src/workbench/contributions/native-menu.json
var nativeMenuJSON []byte

type nativeMenuLabels struct {
	ZhCN string `json:"zh-CN"`
	En   string `json:"en"`
}

// label picks the title for a locale. Anything that is not English is the default language.
func (l nativeMenuLabels) label(locale string) string {
	if locale == "en" {
		return l.En
	}
	return l.ZhCN
}

type nativeMenuItem struct {
	ID              string           `json:"id"`
	Command         string           `json:"command"`
	Accelerator     *string          `json:"accelerator"`
	Labels          nativeMenuLabels `json:"labels"`
	SeparatorBefore bool             `json:"separatorBefore"`
}

type nativeMenuGroup struct {
	ID     string           `json:"id"`
	Labels nativeMenuLabels `json:"labels"`
	Items  []nativeMenuItem `json:"items"`
}

type nativeMenuSpec struct {
	Menus []nativeMenuGroup `json:"menus"`
}

// nativeMenu is the parsed declaration. It is compiled into the binary, so a malformed file is a
// build defect: the package refuses to start rather than show a partial menu.
var nativeMenu = mustParseNativeMenu(nativeMenuJSON)

func mustParseNativeMenu(raw []byte) nativeMenuSpec {
	var spec nativeMenuSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		panic(fmt.Sprintf("native-menu.json: %v", err))
	}
	if len(spec.Menus) == 0 {
		panic("native-menu.json: no menus")
	}
	seen := map[string]bool{}
	for _, group := range spec.Menus {
		if group.ID == "" || group.Labels.ZhCN == "" || group.Labels.En == "" {
			panic(fmt.Sprintf("native-menu.json: menu %q needs an id and both labels", group.ID))
		}
		for _, item := range group.Items {
			if item.ID == "" || item.Command == "" || item.Labels.ZhCN == "" || item.Labels.En == "" {
				panic(fmt.Sprintf("native-menu.json: item %q needs an id, a command and both labels", item.ID))
			}
			if seen[item.ID] {
				panic(fmt.Sprintf("native-menu.json: duplicate item %q", item.ID))
			}
			seen[item.ID] = true
			if item.Accelerator != nil {
				if _, err := parseMenuAccelerator(*item.Accelerator); err != nil {
					panic(fmt.Sprintf("native-menu.json: item %q: %v", item.ID, err))
				}
			}
		}
	}
	return spec
}

// menuModifierOrder is the order the menu bar draws modifiers in (⌃⌘…, ⌘⇧…), whatever order the chord
// spells them in.
var menuModifierOrder = []keys.Modifier{keys.ControlKey, keys.CmdOrCtrlKey, keys.OptionOrAltKey, keys.ShiftKey}

// parseMenuAccelerator turns a keymap chord ("shift+mod+t", "ctrl+cmd+1") into a Wails accelerator.
// "mod" and "cmd" are both ⌘: the menu is installed on macOS only.
func parseMenuAccelerator(chord string) (*keys.Accelerator, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(chord)), "+")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, fmt.Errorf("accelerator %q has no key", chord)
	}
	present := map[keys.Modifier]bool{}
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "mod", "cmd":
			present[keys.CmdOrCtrlKey] = true
		case "ctrl":
			present[keys.ControlKey] = true
		case "alt":
			present[keys.OptionOrAltKey] = true
		case "shift":
			present[keys.ShiftKey] = true
		default:
			return nil, fmt.Errorf("accelerator %q has unknown modifier %q", chord, part)
		}
	}
	accelerator := &keys.Accelerator{Key: parts[len(parts)-1]}
	for _, modifier := range menuModifierOrder {
		if present[modifier] {
			accelerator.Modifiers = append(accelerator.Modifiers, modifier)
		}
	}
	return accelerator, nil
}

// buildMenu returns the application menu: App (About, Hide, Quit), then the declared menus with the
// system Edit menu after the first, then Window. emit receives the item id of each custom item when it
// is chosen. Wails v2.16 builds the App, Edit and Window menus natively with fixed English titles, so
// only the declared menus follow the app language.
func buildMenu(locale string, emit func(command string)) *menu.Menu {
	items := []*menu.MenuItem{menu.AppMenu()}
	for index, group := range nativeMenu.Menus {
		sub := menu.NewMenu()
		for _, item := range group.Items {
			if item.SeparatorBefore && len(sub.Items) > 0 {
				sub.AddSeparator()
			}
			var accelerator *keys.Accelerator
			if item.Accelerator != nil {
				accelerator, _ = parseMenuAccelerator(*item.Accelerator) // validated at startup
			}
			id := item.ID
			sub.AddText(item.Labels.label(locale), accelerator, func(*menu.CallbackData) { emit(id) })
		}
		items = append(items, menu.SubMenu(group.Labels.label(locale), sub))
		if index == 0 {
			items = append(items, menu.EditMenu())
		}
	}
	items = append(items, menu.WindowMenu())
	return menu.NewMenuFromItems(items[0], items[1:]...)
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
