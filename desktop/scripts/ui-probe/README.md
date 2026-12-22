# UI probe (M1-S1)

Drives and inspects the **packaged** app without Accessibility permission. A probe build (Go build tag
`uiprobe`) polls an inbox directory and runs each script inside the real WKWebView against the real Go
adapter and Core. The runner takes window screenshots with `screencapture`.

## Run

    scripts/build-probe-macos.sh                                  # build/probe/LumenCortex Desktop Probe.app
    node scripts/ui-probe/run.mjs --scenario scripts/ui-probe/scenarios/smoke

Options: `--app <bundle>`, `--out <dir>`, `--keep` (keep `home/` and `project/`; `artifacts/` and `probe/`
are always kept). Results: `<run>/artifacts/report.md` and `report.json`.

## What it proves

- The packaged app starts under an isolated home and a probe bundle identifier.
- Scripts execute in the real WKWebView and results come back through the bound Go method.
- The app reads only the isolated configuration (the one probe model), with no paid model call: the
  configured provider is a local fake OpenAI-compatible server.
- Window screenshots of the packaged app: the web view's own rendering (`ProbeSnapshot`), and a window capture when screen recording is allowed and the window is on screen.
- Real input through the window server, for steps that ask for it (below): AppKit's menu key equivalents, title-row window dragging, tab drags, activation.

## Step files

A step is `NN-name.js`, run in order, as the body of an async function. Directives in its leading comments:

- `// @screenshot <name>`: after the step succeeds, the window is captured to `artifacts/<NN>-<name>.png` and the web view's own rendering to `artifacts/<NN>-<name>.web.png`.
- `// @timeout <ms>`: step timeout, default 15000.
- `// @reload`: the step reloads the page; the runner waits for readiness, re-injects the prelude and runs the rendering gate before the next step.
- `// @restart`: after the step succeeds the runner quits the app (SIGTERM, then SIGKILL after 5 s), launches the same bundle again with the same environment, home, projects and probe directory, and runs the readiness and rendering gates. The fake model keeps running. The old and new pids and the seconds taken are recorded in `report.json` under `restarts`.

A step may return `{ native: [...] }`: real input the runner performs after the step with `native-input.swift`
(`{ action: "key", key, modifiers }`, `{ action: "click", x, y }`, `{ action: "rightClick", x, y }` (the secondary
button: WebKit's `contextmenu`), `{ action: "drag", x, y, dx, dy }`,
`{ action: "bounds" }`; points are window points, which are the page's client coordinates). The results reach
the next step as `__NATIVE__`. Needs the Accessibility (post-event) permission for the process running the
runner.

A step may also return `{ host: [...] }`: process checks the runner makes after the step (after `native`).
`{ action: "find", program }` lists the processes running that absolute program path, each marked whether it
is under the app (a debuggee Core does not report the pid of). `{ action: "alive", pid }` reports whether the
process exists and its command, for any pid (a detached debuggee is no longer under the app).
`{ action: "kill", pid, signal }` (default `SIGKILL`) signals a
process only if the app started it: a descendant of the app when an action ran, still running the command
seen then (a pid can be reused); anything else is refused. The results reach the next step as `__HOST__`.
Processes the app started that are still alive when the run ends are stopped with the app.
`{ action: "release" }` lets the fake model's next held answer go: a user message with
`[hold] [call <tool> <json>]` keeps that tool call back so the Agent's run stays alive between two calls
(see `fake-model.mjs`); one still held when the run ends is dropped unanswered with the fake model.

A scenario directory may hold `setup.mjs`, default export `async ({ project, project2, sh }) => value`,
run once after the fixture projects are created and before the app starts (for example to compile a
program to debug into the fixture). Its value is reported as `setup`. A value with `appEnv` adds those
variables to the app's environment; `trustProjects: true` writes both fixture projects as trusted into the
global configuration (Core 1.7 refuses git writes, worktree attach, hub control and shell in an untrusted
workspace).

Tokens substituted in step files, JSON-encoded:

- `__PROJECT__`: the first fixture project (a git repository with one commit, one modified file and one untracked file).
- `__PROJECT2__`: a second fixture project, created the same way with one commit.
- `__HOST__`: the previous step's `host` results (see above), or `null`.

If the app exits on its own during a run (a crash or a quit), the run fails and the last 40 lines of `app.stderr` are reported.

## What it does not prove

- **`probe.key(...)` and `probe.click(...)` are synthetic DOM events** inside the page; `probe.menu(name)` calls
  the Go path a native menu item takes after AppKit. Only `native` input goes through AppKit.
- **`native` keys skip the HID layer.** They are posted to the app's process, so AppKit matches menu key
  equivalents and the web view gets the rest, but global shortcuts of the system or other apps, and input
  methods, are not in the path. Native mouse events do go through the HID event tap (and are refused unless
  the press would reach the app's own window).
- Window captures need screen-recording permission for the process running the runner; without it (the
  case on 2026-11-25) every capture fails and the WebKit snapshot is the record.
- **The probe window is usually not the active window.** `document.hasFocus()` is false (recorded in the report)
  and native keys arrive with the app inactive; a native mouse press activates it and the runner hands
  activation back afterwards. Anything gated on window focus may differ from real use.

## Isolation

The runner passes `HOME`, `CFFIXED_USER_HOME` and `XDG_CONFIG_HOME` to the app. This isolates
Core's configuration: `GlobalDir` is `$XDG_CONFIG_HOME/lumencortex` (see Core `config/dir.go`), so the
owner's `~/.config/lumencortex` is not read. It does not isolate WebKit storage by itself: the probe build's
bundle identifier (`com.wails.lumencortex-desktop.probe`) keys its WebKit and cache data, and with
`HOME` changed that data lands under `<run>/home/Library/`. The probe's own credential store lives in the
isolated config directory. Projects are a throwaway fixture under `<run>/project/`. `open` passes the runner's
environment on, so `ZDOTDIR` is pointed at the isolated home as well: otherwise the terminal's zsh runs the
owner's startup files whatever `HOME` says.

The app reaches Core only through its bundled daemon `Contents/MacOS/lcx-go` (DT-08). The runner sets
`LCX_WAVE0_DAEMON` to that executable and points `LCX_DESKTOP_DAEMON_RUNTIME_DIR`,
`LCX_DESKTOP_DAEMON_STATE_DIR` and `LCX_DESKTOP_DAEMON_CLIENT_FILE` at a private short root `/tmp/lcxp-*`
(macOS limits a socket path to 104 bytes), and clears `LCX_DAEMON_TOKEN`. The daemon the app starts
inherits the app's environment (isolated home, `LCX_PROBE_API_KEY`, the scenario's `appEnv`) and keeps
running across `@restart`. On every exit path (normal end, failure, SIGINT/SIGTERM/SIGHUP, process exit)
the runner stops it with `lcx-go daemon stop --confirm`, waits for the process to exit and removes the
root (kept with `--keep`); `report.json` records it under `daemon`.

The API key is an environment reference (`{env:LCX_PROBE_API_KEY}`), because the schema rejects literal keys.
