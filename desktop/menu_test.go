package main

import (
	"reflect"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
)

func subMenu(t *testing.T, m *menu.Menu, label string) *menu.Menu {
	t.Helper()
	for _, item := range m.Items {
		if item.Label == label && item.SubMenu != nil {
			return item.SubMenu
		}
	}
	t.Fatalf("no submenu %q", label)
	return nil
}

func accelerator(item *menu.MenuItem) string {
	if item.Accelerator == nil {
		return ""
	}
	return keys.Stringify(item.Accelerator, "darwin")
}

// The menu bar is App (system), File, Edit (system), View, Window (system). Every custom item emits
// exactly its command, and none of them calls the window directly.
func TestMenuStructureAndCommands(t *testing.T) {
	var emitted []string
	m := buildMenu("en", func(c string) { emitted = append(emitted, c) })

	var top []string
	for _, item := range m.Items {
		switch item.Role {
		case menu.AppMenuRole:
			top = append(top, "role:app")
		case menu.EditMenuRole:
			top = append(top, "role:edit")
		case menu.WindowMenuRole:
			top = append(top, "role:window")
		default:
			top = append(top, item.Label)
		}
	}
	if want := []string{"role:app", "File", "role:edit", "View", "role:window"}; !reflect.DeepEqual(top, want) {
		t.Fatalf("menu bar = %v, want %v", top, want)
	}

	type entry struct{ label, accel, command string }
	var got []entry
	for _, name := range []string{"File", "View"} {
		for _, item := range subMenu(t, m, name).Items {
			if item.IsSeparator() {
				continue
			}
			before := len(emitted)
			item.Click(&menu.CallbackData{MenuItem: item})
			if len(emitted) != before+1 {
				t.Fatalf("%q emitted %d commands, want exactly one", item.Label, len(emitted)-before)
			}
			got = append(got, entry{item.Label, accelerator(item), emitted[len(emitted)-1]})
		}
	}
	want := []entry{
		{"New Thread", "Cmd+N", "new-thread"},
		{"New Tab", "Cmd+T", "new-tab"},
		{"Close Tab", "Cmd+W", "close-tab"},
		{"Reopen Closed Tab", "Cmd+Shift+T", "reopen-tab"},
		{"Settings…", "Cmd+,", "settings"},
		{"Agents View", "Ctrl+Cmd+1", "mode-agents"},
		{"IDE View", "Ctrl+Cmd+2", "mode-ide"},
		{"Command Palette", "Cmd+K", "palette"},
		{"Go to File…", "Cmd+P", "quick-open"},
		{"Toggle Sidebar", "Cmd+B", "toggle-sidebar"},
		{"Toggle Panel", "Cmd+J", "toggle-panel"},
		{"Reset Layout", "", "reset-layout"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %+v\nwant   %+v", got, want)
	}
}

// The shortcut of the reopen item is spelled exactly as the menu bar draws it.
func TestReopenTabAcceleratorString(t *testing.T) {
	if got := keys.Stringify(keys.Combo("t", keys.CmdOrCtrlKey, keys.ShiftKey), "darwin"); got != "Cmd+Shift+T" {
		t.Fatalf("keys.Stringify(⇧⌘T) = %q, want %q", got, "Cmd+Shift+T")
	}
}

func TestMenuFollowsTheAppLanguage(t *testing.T) {
	zh := buildMenu("zh-CN", func(string) {})
	if got := subMenu(t, zh, "文件").Items[0].Label; got != "新建对话" {
		t.Fatalf("zh-CN first File item = %q", got)
	}
	if got := subMenu(t, zh, "视图").Items[len(subMenu(t, zh, "视图").Items)-1].Label; got != "重置布局" {
		t.Fatalf("zh-CN last View item = %q", got)
	}
	// Anything that is not English is the default language.
	for _, locale := range []string{"", "fr"} {
		m := buildMenu(locale, func(string) {})
		subMenu(t, m, "文件")
		subMenu(t, m, "视图")
	}
}

// The separators sit where the menu bar has always drawn them: between the thread/tab, close/reopen
// and settings groups of File, and between the mode, go-to, toggle and layout groups of View.
func TestMenuSeparators(t *testing.T) {
	m := buildMenu("en", func(string) {})
	shape := func(name string) []string {
		var out []string
		for _, item := range subMenu(t, m, name).Items {
			if item.IsSeparator() {
				out = append(out, "-")
			} else {
				out = append(out, item.Label)
			}
		}
		return out
	}
	if got, want := shape("File"), []string{"New Thread", "New Tab", "-", "Close Tab", "Reopen Closed Tab", "-", "Settings…"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("File = %v, want %v", got, want)
	}
	if got, want := shape("View"), []string{"Agents View", "IDE View", "-", "Command Palette", "Go to File…", "-", "Toggle Sidebar", "Toggle Panel", "-", "Reset Layout"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("View = %v, want %v", got, want)
	}
}

func TestParseMenuAccelerator(t *testing.T) {
	for chord, want := range map[string]string{
		"mod+n":       "Cmd+N",
		"shift+mod+t": "Cmd+Shift+T",
		"ctrl+cmd+1":  "Ctrl+Cmd+1",
		"mod+,":       "Cmd+,",
	} {
		accelerator, err := parseMenuAccelerator(chord)
		if err != nil {
			t.Fatalf("%q: %v", chord, err)
		}
		if got := keys.Stringify(accelerator, "darwin"); got != want {
			t.Errorf("%q = %q, want %q", chord, got, want)
		}
	}
	for _, bad := range []string{"", "mod+", "hyper+k"} {
		if _, err := parseMenuAccelerator(bad); err == nil {
			t.Errorf("%q parsed, want an error", bad)
		}
	}
}

// A malformed declaration stops the build's binary at startup instead of installing a partial menu.
func TestMalformedNativeMenuIsRejected(t *testing.T) {
	for name, raw := range map[string]string{
		"not json":        `{`,
		"no menus":        `{"menus":[]}`,
		"missing label":   `{"menus":[{"id":"file","labels":{"zh-CN":"文件","en":"File"},"items":[{"id":"a","command":"x","labels":{"en":"A"}}]}]}`,
		"duplicate id":    `{"menus":[{"id":"file","labels":{"zh-CN":"文件","en":"File"},"items":[{"id":"a","command":"x","labels":{"zh-CN":"甲","en":"A"}},{"id":"a","command":"y","labels":{"zh-CN":"乙","en":"B"}}]}]}`,
		"bad accelerator": `{"menus":[{"id":"file","labels":{"zh-CN":"文件","en":"File"},"items":[{"id":"a","command":"x","accelerator":"hyper+k","labels":{"zh-CN":"甲","en":"A"}}]}]}`,
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: accepted", name)
				}
			}()
			mustParseNativeMenu([]byte(raw))
		}()
	}
}

func TestWindowGroundFollowsSystemAppearance(t *testing.T) {
	cases := []struct {
		raw  string
		ok   bool
		want any
	}{
		{"Dark\n", true, windowGroundDark},
		{"dark", true, windowGroundDark},
		{"", false, windowGroundLight}, // light mode: the key is absent and the read fails
		{"Dark\n", false, windowGroundLight},
		{"Light\n", true, windowGroundLight},
	}
	for _, c := range cases {
		if got := windowGroundFor(c.raw, c.ok); got != c.want {
			t.Errorf("windowGroundFor(%q, %v) = %+v, want %+v", c.raw, c.ok, got, c.want)
		}
	}
}
