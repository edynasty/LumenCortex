# Scenario m1-s0 — tabs, navigation, keys, rail, project switch (Module 1, slice S0)

Runs in the packaged probe app against the real Go adapter and Core, with the local fake model.
Each step returns the facts it observed and `pass`. The acceptance ids are those of
`docs/desktop-2.0/LC_DESKTOP_ACCEPTANCE_CRITERIA.md`; results are recorded in
`docs/desktop-2.0/module-1-shell/ACCEPTANCE.md`.

Keys: the macOS menu bar owns ⌘W, ⌘T, ⇧⌘T, ⌘N, ⌘K, ⌘B, ⌘J and ⌘, in the packaged app, so the web
listener must stand down for them. Steps therefore send those commands through `probe.menu(...)`
(the path a menu item takes after AppKit) and separately assert that a synthetic key for the same
chord is *not* handled by the page. Keys the page owns (⌘1–9, ⌘[ ⌘], ⌃Tab, ⌥⌘←/→, ⌃`) are sent as
synthetic DOM key events. Real key presses through AppKit are not exercised here.
