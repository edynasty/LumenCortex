import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import { DesktopUpdateProvider } from "./components/settings/SoftwareUpdate";
import type { UpdateState } from "./types";
import { applyThemePreference, initialThemePreference } from "./lib/theme";
import { deliveryFixture } from "./visual/delivery-fixture";
import { visualApp } from "./visual/app-stub";
import { pausedDebugging } from "./visual/debug-fixture";
import { visualBuildInfo, visualEvents } from "./visual/fixture-data";
import "./app-styles";

// Visual QA entry: the production App over the in-memory Core in visual/app-stub.ts.
// ?locale=en|zh-CN  ?theme=light|dark  ?project=none (welcome)  ?sessions=none (a project with no sessions)  ?sidebar=collapsed  ?tabs=keep (keep workbench tabs across loads)
const params = new URLSearchParams(window.location.search);
// Each load starts from a clean preference state so screenshots are deterministic. The rail's
// plugin visibility survives always; a project's workbench tabs survive only with ?tabs=keep, the
// flag a test that reloads to verify tab persistence opens with.
const keepTabs = params.get("tabs") === "keep";
const kept = Object.keys(localStorage)
  .filter((key) => key === "lcx-rail-plugins" || key === "lcx-sidebar-import-placement" || key === "lcx-effort-style" || key === "lcx-palette" || (keepTabs && key.startsWith("lcx-workbench:")))
  .map((key) => [key, localStorage.getItem(key)!] as const);
localStorage.clear();
for (const [key, value] of kept) localStorage.setItem(key, value);
localStorage.setItem("lcx-locale", params.get("locale") === "en" ? "en" : "zh-CN");
const theme = params.get("theme");
if (theme === "light" || theme === "dark") localStorage.setItem("lcx-theme", theme);
if (params.get("sidebar") === "collapsed") localStorage.setItem("lcx-layout", JSON.stringify({ sidebarCollapsed: true }));
// The Archive entry is reported missing by the stub, so the greyed recent row is visible. With
// ?project=none it comes first: the project last worked in has been removed, so the app's launch
// reopen fails quietly and the welcome screen stays, as it does in the real app.
const recent = ["/Users/demo/Projects/lumencortex", "/Users/demo/Projects/runtime", "/Users/demo/Archive/old-prototype", "/Users/demo/Projects/payments-api"];
const gone = recent.filter((path) => path.includes("/Archive/"));
localStorage.setItem("lcx-recent-projects", JSON.stringify(params.get("project") === "none" ? [...gone, ...recent.filter((path) => !gone.includes(path))] : recent));
// ?harness=live|permission|large|legacy|missing|auth_required|setup_required|untrusted|protocol_error: pick an executor in a new thread.
// ?live=1: the running thread writes an answer (visual/live-fixture.ts).
const app = visualApp(params.get("project") !== "none", params.get("sessions") !== "none", params.get("harness") ?? "", params.get("live") === "1");
if (params.has("delivery")) Object.assign(app, deliveryFixture());
// Read-only layout fixtures: no network, installer or daemon actions in the visual harness.
const update = params.get("update");
if (update === "available" || update === "downloading" || update === "ready" || update === "error") {
  const snapshot: UpdateState = {
    revision: 1, currentVersion: visualBuildInfo.appVersion, version: "0.2.0", phase: update,
    notes: "Improved session recovery and image handling.",
    ...(update === "downloading" ? { downloaded: 36 << 20, total: 80 << 20 } : {}),
    ...(update === "ready" ? { needsConfirmation: true, active: 2 } : {}),
    ...(update === "error" ? { error: "permission" } : {}),
  };
  Object.assign(app, {
    GetUpdateState: async () => snapshot,
    UpdateAction: async () => { throw new Error("unsupported"); },
  });
}
// ?menu=native pretends the macOS menu bar is installed: the webview's own ⌘K ⌘, ⌘N ⌘B stand down.
if (params.get("menu") === "native") app.SetMenuLocale = async () => true;
// ?debug=paused: a project opened with debugger discovery and a program paused at a breakpoint
// (fixture data, visual/debug-fixture.ts); without it the project has no debugger.
if (params.get("debug") === "paused") pausedDebugging(app);
// ?notebook=on: Core's execution runtimes are on (as with LCX_EVAL_ENABLED=1), so a session tab offers
// its Notebook view over the fixture notebook; without it execution is off, the host default.
if (params.get("notebook") === "on") app.GetEvalConfig = async () => ({ enabled: true, python: "", javascript: "", pythonExplicit: false, javascriptExplicit: false });
// Every call the App makes into Core, by method name, in order (window.__lcxCalls), so a test can see
// what an action asked of Core, a workspace switch for one (it must ask nothing).
const calls: string[] = [];
Object.defineProperty(window, "__lcxCalls", { configurable: true, value: calls });
const logged = new Proxy(app, {
  get(target, name, receiver) {
    const value = Reflect.get(target, name, receiver);
    if (typeof value !== "function" || typeof name !== "string") return value;
    return (...args: unknown[]) => {
      calls.push(name);
      return value.apply(target, args);
    };
  },
});
Object.defineProperty(window, "go", { configurable: true, value: { main: { App: logged } } });
// Runtime events arrive once, shortly after start, to whichever listeners are subscribed then
// (the app resubscribes when its handlers change, as with the real Wails runtime). The app answers some
// of them with reads (GetState), so a test that counts calls waits for window.__lcxEventsDelivered.
// Like Go's emitRuntimeEvent (app.go), each carries the workspace generation it was emitted under;
// the app drops an event of another generation. The stub's own read is not logged in __lcxCalls.
const listeners = new Map<string, Set<(event: unknown) => void>>();
const forName = (name: string) => listeners.get(name) ?? listeners.set(name, new Set()).get(name)!;
window.setTimeout(async () => {
  const workspaceGeneration = (await app.GetState()).workspaceGeneration ?? 0;
  visualEvents.forEach((event) => forName("runtime:event").forEach((listener) => listener({ ...event, workspaceGeneration })));
  Object.defineProperty(window, "__lcxEventsDelivered", { configurable: true, value: true });
}, 400);
// Tests send a native menu command the way Go's EventsEmit does.
Object.defineProperty(window, "__lcxEmit", { configurable: true, value: (name: string, payload: unknown) => forName(name).forEach((listener) => listener(payload)) });
Object.defineProperty(window, "runtime", {
  configurable: true,
  value: {
    EventsOn: (name: string, callback: (event: unknown) => void) => {
      forName(name).add(callback);
      return () => forName(name).delete(callback);
    },
  },
});
if (params.get("chrome") === "mac-inset") document.documentElement.dataset.chrome = "mac-inset";

applyThemePreference(initialThemePreference());

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <DesktopUpdateProvider><App /></DesktopUpdateProvider>
  </React.StrictMode>
);
