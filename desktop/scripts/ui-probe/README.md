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
- Window screenshots of the packaged app.

## Step files

A step is `NN-name.js`, run in order, as the body of an async function. Directives in its leading comments:

- `// @screenshot <name>`: after the step succeeds, the window is captured to `artifacts/<NN>-<name>.png`.
- `// @timeout <ms>`: step timeout, default 15000.
- `// @reload`: the step reloads the page; the runner waits for readiness, re-injects the prelude and runs the rendering gate before the next step.
- `// @restart`: after the step succeeds the runner quits the app (SIGTERM, then SIGKILL after 5 s), launches the same bundle again with the same environment, home, projects and probe directory, and runs the readiness and rendering gates. The fake model keeps running. The old and new pids and the seconds taken are recorded in `report.json` under `restarts`.

Tokens substituted in step files, JSON-encoded:

- `__PROJECT__`: the first fixture project (a git repository with one commit, one modified file and one untracked file).
- `__PROJECT2__`: a second fixture project, created the same way with one commit.

If the app exits on its own during a run (a crash or a quit), the run fails and the last 40 lines of `app.stderr` are reported.

## What it does not prove

- **Key events are not real.** Real key equivalents cannot be posted without Accessibility permission.
  `probe.key(...)` dispatches DOM `KeyboardEvent`s inside the page, and `probe.menu(name)` calls the same
  Go path a native menu item takes after AppKit. Native key equivalents of the menu bar are not exercised.
- Pointer events are synthetic DOM events, not hardware input.
- Screenshots need screen-capture permission for this process; if capture fails the step records why.
- **The probe window is not the active window.** `document.hasFocus()` is false (recorded in the report). Focus rings and anything gated on window focus may not render as they do in real use.

## Isolation

The runner passes `HOME`, `CFFIXED_USER_HOME` and `XDG_CONFIG_HOME` to the app. This isolates
Core's configuration: `GlobalDir` is `$XDG_CONFIG_HOME/lumencortex` (see Core `config/dir.go`), so the
owner's `~/.config/lumencortex` is not read. It does not isolate WebKit storage by itself: the probe build's
bundle identifier (`com.wails.lumencortex-desktop.probe`) keys its WebKit and cache data, and with
`HOME` changed that data lands under `<run>/home/Library/`. The probe's own credential store lives in the
isolated config directory. Projects are a throwaway fixture under `<run>/project/`.

The API key is an environment reference (`{env:LCX_PROBE_API_KEY}`), because the schema rejects literal keys.
