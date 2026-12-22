// UI probe runner: launches a packaged probe build in the background with an isolated home, drives it
// through the in-app probe inbox, takes window screenshots, and always shuts down what it started.
// Node >= 22, standard library only. See README.md.
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, statSync, writeFileSync, renameSync, copyFileSync } from "node:fs";
import { dirname, join, resolve, basename } from "node:path";
import { fileURLToPath } from "node:url";
import { startFakeModel } from "./fake-model.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, "../..");
const args = process.argv.slice(2);
const flag = (name) => { const i = args.indexOf(name); return i >= 0 ? args[i + 1] : undefined; };
const has = (name) => args.includes(name);

const scenarioDir = resolve(flag("--scenario") ?? join(here, "scenarios/smoke"));
// Canonical, so it matches the executable path macOS launches (/tmp/... runs as /private/tmp/...).
const appBundlePath = resolve(flag("--app") ?? join(repo, "build/probe/LumenCortex Desktop Probe.app"));
const appBundle = existsSync(appBundlePath) ? realpathSync(appBundlePath) : appBundlePath;
const keep = has("--keep");
const stamp = new Date().toISOString().replace(/[:.]/g, "-");
const runDir = resolve(flag("--out") ?? `/tmp/lcx-ui-probe/${stamp}`);
const dirs = { home: join(runDir, "home"), project: join(runDir, "project"), project2: join(runDir, "project2"), probe: join(runDir, "probe"), artifacts: join(runDir, "artifacts") };
// The app reaches Core only through its bundled lcx-go daemon (DT-08). The run gives it a private daemon
// instance: runtime and state directories and the client identity file under a short root in /tmp
// (macOS limits a Unix socket path to 104 bytes), created when the app is first launched and stopped
// on every exit path (normal end, failure, signal, process exit).
const daemonBin = join(appBundle, "Contents/MacOS/lcx-go");
const daemon = { root: null, runtime: null, state: null, clientFile: null, stopped: false };
const started = Date.now();
const log = (...m) => console.error(`[probe ${((Date.now() - started) / 1000).toFixed(1)}s]`, ...m);

// `owned`: processes the app started (seen as its descendants by a `host` action), by pid with the
// command seen then; only these may be signalled, only while the pid still runs that command (a pid can
// be reused), and those still alive at the end are ended with the app.
const cleanup = { app: null, fake: null, appPid: null, owned: new Map() };
const report = { scenario: scenarioDir, bundle: appBundle, runDir, startedAt: new Date(started).toISOString(), steps: [], screenshots: "unknown", rendering: null, hasFocus: null };
const RENDER_GATE_MESSAGE = "probe window is not being rendered (occluded or hidden); screenshots would not show the app";

function sh(cmd, argv, opts = {}) {
  return execFileSync(cmd, argv, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], ...opts }).trim();
}

function setupProject(root = dirs.project, label = "fixture") {
  mkdirSync(join(root, "src/lib"), { recursive: true });
  mkdirSync(join(root, "docs"), { recursive: true });
  const files = {
    "README.md": "# Fixture project\n\nDeterministic content for the UI probe.\n",
    "src/app.ts": "export const app = () => 'probe';\n",
    "src/lib/util.ts": "export const add = (a: number, b: number) => a + b;\n",
    "docs/notes.md": "Notes for the probe fixture.\n",
  };
  for (const [name, body] of Object.entries(files)) writeFileSync(join(root, name), body);
  const git = (...a) => sh("git", ["-C", root, ...a]);
  git("init", "-q", "-b", "main");
  git("config", "user.email", "probe@example.invalid");
  git("config", "user.name", "UI Probe");
  git("add", ".");
  git("commit", "-q", "-m", label);
  writeFileSync(join(root, "src/app.ts"), "export const app = () => 'probe changed';\n");
  writeFileSync(join(root, "scratch.txt"), "untracked\n");
  return realpathSafe(root);
}

function realpathSafe(p) {
  return sh("/usr/bin/python3", ["-c", "import os,sys;print(os.path.realpath(sys.argv[1]))", p]);
}

// trusted lists the projects the global file trusts (a scenario's setup asks with `trustProjects: true`):
// Core 1.7 refuses git writes, worktree attach, hub control and shell in an untrusted workspace.
function writeConfig(modelBaseURL, trusted = []) {
  const configDir = join(dirs.home, ".config/lumencortex");
  mkdirSync(configDir, { recursive: true });
  const config = {
    $schema: "https://example.invalid/lumencortex.schema.json",
    model: "probe/model",
    providers: {
      probe: {
        name: "Probe",
        package: "openai-compatible",
        settings: { baseURL: `${modelBaseURL}/v1`, apiKey: "{env:LCX_PROBE_API_KEY}", timeoutSeconds: 30 },
        // With an 8,000 window Core left 278 tokens for a turn's newest group, and a "[slow] [tool]"
        // reply plus README.md overflowed (window.overflow; m2-a7, 2026-11-28).
        models: { model: { name: "Probe model", modelID: "probe-model", limit: { context: 32000, output: 1000 } } },
      },
    },
  };
  if (trusted.length) config.trustedWorkspaces = trusted;
  writeFileSync(join(configDir, "lumencortex.json"), JSON.stringify(config, null, 2) + "\n");
}

// The app's own executable only: the bundled lcx-go daemon runs from the same Contents/MacOS.
function findAppPid(launchedAt) {
  const out = spawnSync("/bin/ps", ["-axo", "pid=,lstart=,command="], { encoding: "utf8" }).stdout;
  const exe = `${appBundle}/Contents/MacOS/LumenCortex`;
  for (const line of out.split("\n")) {
    const command = line.trim().split(/\s+/).slice(6).join(" ");
    if (command !== exe && !command.startsWith(`${exe} `)) continue;
    const pid = Number(line.trim().split(/\s+/)[0]);
    const lstart = Date.parse(line.trim().split(/\s+/).slice(1, 6).join(" "));
    if (pid && (Number.isNaN(lstart) || lstart >= launchedAt - 2000)) return pid;
  }
  return null;
}

function setupDaemonInstance() {
  if (daemon.root) return;
  daemon.root = realpathSync(mkdtempSync("/tmp/lcxp-"));
  daemon.runtime = join(daemon.root, "r");
  daemon.state = join(daemon.root, "s");
  daemon.clientFile = join(daemon.root, "client.json");
  report.daemon = { executable: daemonBin, runtimeDir: daemon.runtime, stateDir: daemon.state };
}

// Stops the run's daemon instance (lcx-go daemon stop --confirm) and waits for its process to exit,
// SIGKILL after 10 s only while that pid still runs this instance's `daemon serve`. Synchronous, so it
// also runs from the process "exit" handler; only the first call acts.
function stopDaemon() {
  if (!daemon.root || daemon.stopped) return;
  daemon.stopped = true;
  const env = { ...process.env, HOME: dirs.home, XDG_CONFIG_HOME: join(dirs.home, ".config") };
  delete env.LCX_DAEMON_TOKEN;
  const result = { stopped: true };
  if (existsSync(join(daemon.runtime, "daemon.lock")) && existsSync(daemonBin)) {
    const r = spawnSync(daemonBin, ["daemon", "stop", "--confirm", "--runtime-dir", daemon.runtime, "--state-dir", daemon.state],
      { encoding: "utf8", env, timeout: 15000 });
    let pid = null;
    try { pid = JSON.parse(r.stdout).pid ?? null; } catch { /* nothing was running */ }
    if (r.status !== 0) result.stopError = (r.stderr || "").trim().split("\n")[0] || `exit ${r.status}`;
    if (pid) {
      result.pid = pid;
      const until = Date.now() + 10000;
      while (alive(pid) && Date.now() < until) spawnSync("/bin/sleep", ["0.2"]);
      if (alive(pid) && commandOf(pid).includes(daemon.runtime)) {
        try { process.kill(pid, "SIGKILL"); } catch { /* gone */ }
        result.killed = true;
      }
      result.stopped = !alive(pid);
    }
  }
  if (report.daemon) report.daemon.shutdown = result;
  if (!keep) rmSync(daemon.root, { recursive: true, force: true });
}

function alive(pid) {
  try { process.kill(pid, 0); return true; } catch { return false; }
}

// The app exiting on its own (a crash or a quit) ends the run: nothing after that point is evidence.
function assertAppRunning(context) {
  if (cleanup.appPid && !alive(cleanup.appPid)) {
    const stderr = existsSync(join(dirs.artifacts, "app.stderr"))
      ? readFileSync(join(dirs.artifacts, "app.stderr"), "utf8").split("\n").slice(-40).join("\n")
      : "(no stderr)";
    throw new Error(`the app exited on its own (pid ${cleanup.appPid}) ${context}\n--- last 40 lines of app.stderr ---\n${stderr}`);
  }
}

function stopPid(pid) {
  if (!pid) return;
  try { process.kill(pid, "SIGTERM"); } catch { return; }
  const until = Date.now() + 3000;
  while (Date.now() < until) {
    try { process.kill(pid, 0); } catch { return; }
    spawnSync("/bin/sleep", ["0.2"]);
  }
  try { process.kill(pid, "SIGKILL"); } catch { /* gone */ }
}

// Quits the app the runner started: SIGTERM, wait up to 5 s for it to exit, then SIGKILL.
async function stopApp() {
  const pid = cleanup.appPid;
  if (!pid) return;
  try { process.kill(pid, "SIGTERM"); } catch { /* already gone */ }
  const until = Date.now() + 5000;
  while (Date.now() < until && alive(pid)) await new Promise((r) => setTimeout(r, 200));
  if (alive(pid)) {
    try { process.kill(pid, "SIGKILL"); } catch { /* gone */ }
  }
  cleanup.appPid = null;
}

// Process ids under the app (children, grandchildren, ...), from one `ps` listing.
function descendantsOf(root) {
  const out = spawnSync("/bin/ps", ["-axo", "pid=,ppid="], { encoding: "utf8" }).stdout;
  const children = new Map();
  for (const line of out.split("\n")) {
    const [pid, ppid] = line.trim().split(/\s+/).map(Number);
    if (!pid) continue;
    if (!children.has(ppid)) children.set(ppid, []);
    children.get(ppid).push(pid);
  }
  const found = new Set();
  const queue = [root];
  while (queue.length) for (const child of children.get(queue.shift()) ?? []) if (!found.has(child)) { found.add(child); queue.push(child); }
  return found;
}

function commandOf(pid) {
  const r = spawnSync("/bin/ps", ["-o", "command=", "-p", String(pid)], { encoding: "utf8" });
  return r.status === 0 ? r.stdout.trim() : "";
}

// A step's `host` actions, run by the runner after the step: `{ action: "alive", pid }` says whether a
// process exists and its command (any pid: a detached program is no longer under the app);
// `{ action: "find", program }` lists the processes running that absolute program path, with whether each
// is under the app (Core does not report the pid of a program a debugger launched: only an attach sets
// `targetPid`); `{ action: "kill", pid, signal }` signals a process only when the app started it (a
// descendant now, or seen as one by an earlier action) and it still runs the command seen then;
// `{ action: "release" }` lets the fake model's next held answer go (see fake-model.mjs). Results reach
// the next step as `__HOST__`.
async function runHost(actions) {
  const under = descendantsOf(cleanup.appPid);
  for (const pid of under) if (!cleanup.owned.has(pid)) cleanup.owned.set(pid, commandOf(pid));
  const results = [];
  for (const action of actions) {
    const pid = Number(action.pid);
    const known = Number.isInteger(pid) && pid > 1;
    if (action.action === "alive") {
      results.push({ action: "alive", pid, alive: known && alive(pid), command: known ? commandOf(pid) : "", underApp: under.has(pid) });
    } else if (action.action === "find") {
      const program = String(action.program ?? "");
      // The path as given and as the debugger may have resolved it (/tmp → /private/tmp).
      const paths = program.startsWith("/") ? [...new Set([program, existsSync(program) ? realpathSync(program) : program])] : [];
      const listing = paths.length ? spawnSync("/bin/ps", ["-axo", "pid=,command="], { encoding: "utf8" }).stdout ?? "" : "";
      const pids = listing.split("\n").map((line) => line.trim().match(/^(\d+)\s+(.*)$/)).filter(Boolean)
        .filter(([, , command]) => paths.some((path) => command === path || command.startsWith(`${path} `)))
        .map(([, id, command]) => ({ pid: Number(id), command, underApp: under.has(Number(id)) }));
      results.push({ action: "find", program, pids });
    } else if (action.action === "kill") {
      const command = known ? commandOf(pid) : "";
      if (!known || !cleanup.owned.has(pid) || !command || cleanup.owned.get(pid) !== command) {
        results.push({ action: "kill", pid, ok: false, error: "not a process the app started" });
        continue;
      }
      try {
        process.kill(pid, action.signal ?? "SIGKILL");
        results.push({ action: "kill", pid, ok: true, command, signal: action.signal ?? "SIGKILL" });
      } catch (err) {
        results.push({ action: "kill", pid, ok: false, command, error: String(err.message || err) });
      }
    } else if (action.action === "release") {
      results.push({ action: "release", ok: true, wasWaiting: cleanup.fake.release() });
    } else {
      results.push({ action: action.action, ok: false, error: "unknown host action" });
    }
  }
  log("host", JSON.stringify(results));
  return results;
}

// Scripts are dropped into inbox/ and their results read from outbox/. A script that runs before the
// page is ready is lost, so readiness retries with fresh ids until an answer arrives.
let counter = 0;
function runScript(body, timeoutMs) {
  const id = `s${String(++counter).padStart(4, "0")}-${Date.now()}`;
  const inbox = join(dirs.probe, "inbox", `${id}.js`);
  writeFileSync(`${inbox}.tmp`, body);
  renameSync(`${inbox}.tmp`, inbox);
  const result = join(dirs.probe, "outbox", `${id}.json`);
  const until = Date.now() + timeoutMs;
  return new Promise((resolveResult, reject) => {
    const poll = () => {
      if (existsSync(result)) {
        try { return resolveResult(JSON.parse(readFileSync(result, "utf8"))); } catch { /* partial, retry */ }
      }
      if (Date.now() > until) return reject(new Error(`no answer from the app within ${timeoutMs} ms`));
      setTimeout(poll, 100);
    };
    poll();
  });
}

// A window that is hidden or occluded runs no frames, so nothing it draws is evidence. The gate runs
// before every scenario step set, and again after every reload, and the run stops if it fails.
async function renderingGate(timeoutMs = 10000) {
  const until = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < until) {
    try {
      const answer = await runScript("return await probe.rendered();", 3000);
      if (answer.ok) {
        last = answer.value;
        if (last.visibility === "visible" && last.raf === true) {
          report.rendering = { ok: true, ...last, at: new Date().toISOString() };
          return;
        }
      }
    } catch { /* retry */ }
    await new Promise((r) => setTimeout(r, 300));
  }
  report.rendering = { ok: false, ...(last ?? {}), at: new Date().toISOString() };
  throw new Error(RENDER_GATE_MESSAGE);
}

// Where the window sits; the app places it by the global layout of every display (ProbePlace), since
// Wails' WindowSetPosition is relative to whichever display the window is on. "parked": only its left
// 16pt on a display, at the right edge of one (the rightmost that renders, see parkRendering), and the
// pointer passes through it, so it stays out of the owner's way with any arrangement of displays; a
// sliver on a screen keeps WebKit rendering, a window wholly off-screen counts as occluded. "shown": the
// top-right of the menu-bar display, taking clicks, only while a step's real mouse input runs (runNative).
let parkedDisplay = 0;
async function placeWindow(mode, display = parkedDisplay) {
  const answer = await runScript(`const frame = await probe.api.ProbePlace(${mode === "shown"}, ${display});
    return { frame, hasFocus: document.hasFocus() };`, 5000);
  if (!answer.ok) throw new Error(answer.error);
  await new Promise((r) => setTimeout(r, 150));
  report.hasFocus ??= answer.value.hasFocus;
  report.window = { ...answer.value.frame, mode, ...(mode === "parked" ? { display } : {}) };
  return answer.value.frame;
}

// Parks the window on the first display, rightmost first, where it renders, and requires rendering. A
// display that shows another app's full-screen Space hides a window parked there, so the sliver moves
// to the next display (on its free edge, see ProbePlace); each attempt that did not render is kept in
// the report.
async function parkRendering() {
  for (let display = 0; ; display += 1) {
    const frame = await placeWindow("parked", display);
    const last = display + 1 >= frame.displays;
    if (frame.noEdge) {
      (report.parkAttempts ??= []).push({ display, noEdge: true });
      if (last) throw new Error(RENDER_GATE_MESSAGE);
      continue;
    }
    try {
      await renderingGate(last ? 10000 : 3000);
      parkedDisplay = display;
      return;
    } catch (err) {
      (report.parkAttempts ??= []).push({ display, window: report.window, rendering: report.rendering });
      if (last) throw err;
    }
  }
}
async function waitReady(timeoutMs = 30000) {
  const until = Date.now() + timeoutMs;
  while (Date.now() < until) {
    try {
      const answer = await runScript("return typeof window.go !== 'undefined';", 2000);
      if (answer.ok && answer.value === true) return;
    } catch { /* not yet */ }
    await new Promise((r) => setTimeout(r, 300));
  }
  throw new Error("the app did not become ready within 30 s");
}

function prelude() {
  return readFileSync(join(here, "prelude.js"), "utf8");
}

function screenshot(name) {
  const path = join(dirs.artifacts, `${name}.png`);
  try {
    if (!cleanup.windowTool) return { path: null, note: "window tool unavailable" };
    const id = sh(cleanup.windowTool, [String(cleanup.appPid)]);
    sh("/usr/sbin/screencapture", ["-x", "-o", `-l${id}`, path]);
    const size = existsSync(path) ? statSync(path).size : 0;
    return size > 0 ? { path, bytes: size } : { path: null, note: "empty capture" };
  } catch (err) {
    return { path: null, note: `capture failed: ${String(err.message || err).split("\n")[0]}` };
  }
}

// The page's own rendering from WebKit (ProbeSnapshot): needs no screen-recording permission and no other
// window can cover it, but it shows the web content only, not the native traffic lights.
async function webSnapshot(name) {
  const path = join(dirs.artifacts, `${name}.web.png`);
  try {
    const answer = await runScript(`await probe.api.ProbeSnapshot(${JSON.stringify(path)}); return true;`, 15000);
    if (!answer.ok) return { path: null, note: `snapshot failed: ${String(answer.error).split("\n")[0]}` };
    const size = existsSync(path) ? statSync(path).size : 0;
    return size > 0 ? { path, bytes: size } : { path: null, note: "empty snapshot" };
  } catch (err) {
    return { path: null, note: `snapshot failed: ${String(err.message || err).split("\n")[0]}` };
  }
}

// A step may return { native: [...] }: real input the runner then performs through the window server
// (native-input.swift), so AppKit is in the path. Its results are the following steps' __NATIVE__.
// Mouse input needs the window on screen: it is shown for the duration and parked again afterwards. A
// real press activates the app, as a person's would; afterwards the app hands activation back.
async function runNative(requests) {
  if (!cleanup.nativeTool) throw new Error(`native input unavailable: ${report.nativeToolError ?? "not built"}`);
  const mouse = requests.some((request) => request.action === "click" || request.action === "rightClick" || request.action === "drag");
  const results = [];
  if (mouse) await placeWindow("shown");
  try {
    for (const request of requests) {
      const pid = String(cleanup.appPid);
      let argv;
      if (request.action === "drag") argv = ["drag", pid, ...[request.x, request.y, request.dx, request.dy].map(String)];
      else if (request.action === "click") argv = ["click", pid, String(request.x), String(request.y)];
      else if (request.action === "rightClick") argv = ["rightclick", pid, String(request.x), String(request.y)];
      else if (request.action === "key") argv = ["key", pid, request.key, (request.modifiers ?? []).join(",")];
      else if (request.action === "bounds") argv = ["bounds", pid];
      else throw new Error(`unknown native action ${request.action}`);
      const out = spawnSync(cleanup.nativeTool, argv, { encoding: "utf8" });
      let result;
      try { result = JSON.parse(out.stdout); } catch { result = { ok: false, error: (out.stderr || "no output").trim() }; }
      if (!result.ok) throw new Error(`native ${request.action} failed: ${result.error}${result.coveredBy ? ` (covered by ${result.coveredBy})` : ""}`);
      results.push({ request, ...result });
    }
  } finally {
    if (mouse) {
      await runScript("await probe.api.ProbeDeactivate(); return true;", 5000).catch(() => undefined);
      await placeWindow("parked").catch(() => undefined);
    }
  }
  return results;
}

function directives(text) {
  const out = { screenshot: null, timeout: 15000, reload: false, restart: false, shown: false };
  for (const line of text.split("\n")) {
    const m = line.match(/^\/\/\s*@(\w+)\s*(.*)$/);
    if (!m) continue;
    if (m[1] === "screenshot") out.screenshot = m[2].trim();
    if (m[1] === "timeout") out.timeout = Number(m[2]);
    if (m[1] === "reload") out.reload = true;
    if (m[1] === "restart") out.restart = true;
    // The window sits wholly on screen (still not activated) while the step runs: WebKit's tiled
    // layers may paint only what is in view, so a frame-time measurement on the parked sliver could
    // leave most of the page's painting out.
    if (m[1] === "shown") out.shown = true;
  }
  return out;
}

async function main() {
  mkdirSync(dirs.artifacts, { recursive: true });
  mkdirSync(join(dirs.probe), { recursive: true });
  mkdirSync(dirs.home, { recursive: true });
  if (!existsSync(join(appBundle, "Contents/MacOS"))) throw new Error(`no app bundle at ${appBundle}`);
  if (!existsSync(daemonBin)) throw new Error(`the bundle has no lcx-go daemon at ${daemonBin} (build it with scripts/build-probe-macos.sh)`);

  // Window tool: compiled once per run from scripts/ui-probe/window-id.swift.
  const tool = join(runDir, "window-id");
  const compiled = spawnSync("/usr/bin/swiftc", [join(here, "window-id.swift"), "-o", tool], { encoding: "utf8" });
  if (compiled.status === 0) cleanup.windowTool = tool;
  else report.windowToolError = (compiled.stderr || "").split("\n").slice(0, 3).join(" ");
  const nativeTool = join(runDir, "native-input");
  const nativeBuilt = spawnSync("/usr/bin/swiftc", [join(here, "native-input.swift"), "-o", nativeTool], { encoding: "utf8" });
  if (nativeBuilt.status === 0) cleanup.nativeTool = nativeTool;
  else report.nativeToolError = (nativeBuilt.stderr || "").split("\n").slice(0, 3).join(" ");

  const projectPath = setupProject(dirs.project, "fixture");
  const project2Path = setupProject(dirs.project2, "fixture 2");
  report.projectPath = projectPath;
  report.project2Path = project2Path;
  // A scenario's own fixture (e.g. a program to debug): `setup.mjs` in the scenario directory, default
  // export `({ project, project2, sh }) => value`, run once before the app starts; its value is reported.
  // A value with `appEnv` (name -> string) adds those variables to the app's environment, for a host
  // switch the scenario exercises (LCX_EVAL_ENABLED=1 for the Notebook view); they are reported too.
  // `trustProjects: true` writes both fixture projects as trusted into the global configuration.
  let appEnv = {};
  if (existsSync(join(scenarioDir, "setup.mjs"))) {
    const { default: setup } = await import(join(scenarioDir, "setup.mjs"));
    report.setup = await setup({ project: projectPath, project2: project2Path, sh });
    appEnv = report.setup?.appEnv ?? {};
    log("setup", JSON.stringify(report.setup));
  }

  const fake = await startFakeModel({ logFile: join(dirs.artifacts, "fake-model.log") });
  cleanup.fake = fake;
  writeConfig(`http://127.0.0.1:${fake.port}`, report.setup?.trustProjects === true ? [projectPath, project2Path] : []);
  report.fakeModelPort = fake.port;

  const bundleVersion = sh(join(appBundle, "Contents/MacOS/LumenCortex"), ["--version"]);
  report.bundleVersion = JSON.parse(bundleVersion);
  report.macos = sh("/usr/bin/sw_vers", ["-productVersion"]);

  // Launches the bundle with the isolated environment and waits until it renders. Used for the first
  // start and again after every @restart, always with the same home, projects and probe directory.
  // `open` passes this process's environment on, so a ZDOTDIR set here would send the terminal's zsh to
  // the owner's startup files whatever HOME says: it is pointed at the isolated home too. For the same
  // reason the daemon executable and instance are set explicitly and an inherited daemon token is
  // cleared. The daemon the app starts inherits this environment (HOME, configuration, the probe API key
  // and the scenario's appEnv) and outlives an @restart; shutdown stops it.
  async function launchApp(label) {
    setupDaemonInstance();
    const launchedAt = Date.now();
    sh("/usr/bin/open", [
      "-g", "-n", "-a", appBundle,
      "--env", `HOME=${dirs.home}`,
      "--env", `CFFIXED_USER_HOME=${dirs.home}`,
      "--env", `XDG_CONFIG_HOME=${join(dirs.home, ".config")}`,
      "--env", `ZDOTDIR=${dirs.home}`,
      "--env", `LCX_UI_PROBE_DIR=${dirs.probe}`,
      "--env", "LCX_PROBE_API_KEY=probe-only-not-a-secret",
      "--env", `LCX_WAVE0_DAEMON=${daemonBin}`,
      "--env", `LCX_DESKTOP_DAEMON_RUNTIME_DIR=${daemon.runtime}`,
      "--env", `LCX_DESKTOP_DAEMON_STATE_DIR=${daemon.state}`,
      "--env", `LCX_DESKTOP_DAEMON_CLIENT_FILE=${daemon.clientFile}`,
      "--env", "LCX_DAEMON_TOKEN=",
      ...Object.entries(appEnv).flatMap(([name, value]) => ["--env", `${name}=${value}`]),
      "--stdout", join(dirs.artifacts, "app.stdout"),
      "--stderr", join(dirs.artifacts, "app.stderr"),
    ]);
    log(label, basename(appBundle));
    let pid = null;
    for (let i = 0; i < 60 && !pid; i++) {
      pid = findAppPid(launchedAt);
      if (!pid) await new Promise((r) => setTimeout(r, 250));
    }
    if (!pid) throw new Error("could not find the launched app's PID");
    cleanup.appPid = pid;
    cleanup.app = pid;
    await waitReady();
    await runScript(prelude(), 5000);
    // Keep the window on top (it is never activated) and parked, then require real rendering.
    await runScript("await probe.api.ProbeFloat(true); return true;", 5000);
    await parkRendering();
    return pid;
  }

  report.appPid = await launchApp("launched");
  report.restarts = [];
  log("ready", `pid ${cleanup.appPid}`, "rendering ok");

  const steps = readdirSync(scenarioDir).filter((f) => /^\d+-.*\.js$/.test(f)).sort();
  let lastNative = null;
  let lastHost = null;
  for (const file of steps) {
    const raw = readFileSync(join(scenarioDir, file), "utf8");
    const dir = directives(raw);
    const id = file.replace(/\.js$/, "");
    const body = raw.replaceAll("__PROJECT2__", JSON.stringify(project2Path)).replaceAll("__PROJECT__", JSON.stringify(projectPath))
      .replaceAll("__NATIVE__", JSON.stringify(lastNative)).replaceAll("__HOST__", JSON.stringify(lastHost));
    const t0 = Date.now();
    const entry = { id, ok: false, durationMs: 0, value: null, screenshot: null };
    try {
      assertAppRunning(`before ${id}`);
      if (dir.shown) await placeWindow("shown");
      let answer;
      try {
        answer = await runScript(body, dir.timeout);
      } finally {
        if (dir.shown) await placeWindow("parked");
      }
      entry.durationMs = Date.now() - t0;
      if (!answer.ok) throw new Error(answer.error);
      entry.value = answer.value;
      if (answer.value && typeof answer.value === "object" && answer.value.pass === false) {
        throw new Error("step returned pass: false");
      }
      // The capture shows the state the step checked, so it comes before the step's native input, which
      // is the next step's transition.
      if (dir.screenshot) {
        const name = `${id.split("-")[0]}-${dir.screenshot}`;
        entry.screenshot = screenshot(name);
        entry.snapshot = await webSnapshot(name);
      }
      if (answer.value && typeof answer.value === "object" && Array.isArray(answer.value.native)) {
        entry.native = await runNative(answer.value.native);
        lastNative = entry.native;
      }
      if (answer.value && typeof answer.value === "object" && Array.isArray(answer.value.host)) {
        entry.host = await runHost(answer.value.host);
        lastHost = entry.host;
      }
      entry.ok = true;
      assertAppRunning(`during ${id}`);
      if (dir.restart) {
        const from = cleanup.appPid;
        const t0r = Date.now();
        await stopApp();
        const pid = await launchApp("restarted");
        const restart = { fromPid: from, toPid: pid, seconds: (Date.now() - t0r) / 1000, afterStep: id };
        report.restarts.push(restart);
        log("restart", `pid ${from} -> ${pid}`, `${restart.seconds.toFixed(1)}s`);
      }
      if (dir.reload) {
        await waitReady();
        await runScript(prelude(), 5000);
        await runScript("await probe.api.ProbeFloat(true); return true;", 5000);
        await parkRendering();
      }
    } catch (err) {
      entry.durationMs = Date.now() - t0;
      entry.error = String(err.message || err);
      entry.failureScreenshot = screenshot(`${id}-failure`);
      entry.failureSnapshot = await webSnapshot(`${id}-failure`);
      report.steps.push(entry);
      throw err;
    }
    report.steps.push(entry);
    log("step", id, entry.ok ? "ok" : "FAILED");
  }
  report.result = "pass";
}

function writeReports() {
  report.finishedAt = new Date().toISOString();
  writeFileSync(join(dirs.artifacts, "report.json"), JSON.stringify(report, null, 2) + "\n");
  const rows = report.steps.map((s) => `| ${s.id} | ${s.ok ? "ok" : "FAIL"} | ${s.durationMs} | ${s.screenshot?.path ?? s.screenshot?.note ?? "-"} | ${s.snapshot?.path ?? s.snapshot?.note ?? "-"} | ${s.error ? s.error.split("\n")[0] : ""} |`);
  const md = [
    `# UI probe report: ${basename(scenarioDir)}`,
    "",
    `- result: **${report.result ?? "fail"}**`,
    `- bundle: \`${report.bundle}\``,
    `- bundle version: \`${report.bundleVersion ? JSON.stringify(report.bundleVersion) : "unknown"}\``,
    `- macOS: ${report.macos ?? "unknown"}`,
    `- rendering gate: ${report.rendering ? `${report.rendering.ok ? "ok" : "FAILED"} (visibility ${report.rendering.visibility}, raf ${report.rendering.raf})` : "not reached"}`,
    `- document.hasFocus(): ${report.hasFocus === null ? "unknown" : report.hasFocus} (the app is not the active app; focus-gated rendering may differ)`,
    `- run directory: \`${report.runDir}\``,
    "",
    "| step | result | ms | window capture | web snapshot | error |",
    "|---|---|---|---|---|---|",
    ...rows,
    "",
  ].join("\n");
  writeFileSync(join(dirs.artifacts, "report.md"), md);
}

async function shutdown() {
  if (cleanup.appPid) stopPid(cleanup.appPid);
  // A program the app started and left running (a detached debuggee) ends with the run.
  for (const [pid, command] of cleanup.owned) if (alive(pid) && commandOf(pid) === command) stopPid(pid);
  // After the app: a quitting app could otherwise still reach the daemon.
  stopDaemon();
  if (cleanup.fake) await cleanup.fake.close().catch(() => undefined);
  if (!keep) {
    rmSync(dirs.home, { recursive: true, force: true });
    rmSync(dirs.project, { recursive: true, force: true });
  }
}

let failed = false;
const onSignal = () => { failed = true; shutdown().finally(() => process.exit(130)); };
process.on("SIGINT", onSignal);
process.on("SIGTERM", onSignal);
process.on("SIGHUP", onSignal);
// Last resort for any other way out (an uncaught exception, process.exit): end the app and the daemon.
process.on("exit", () => { if (cleanup.appPid) stopPid(cleanup.appPid); stopDaemon(); });

try {
  await main();
} catch (err) {
  failed = true;
  report.error = String(err.message || err);
  log("FAILED:", report.error);
} finally {
  writeReports();
  await shutdown();
  log(failed ? "run failed" : "run passed", "artifacts:", dirs.artifacts);
  process.exitCode = failed ? 1 : 0;
}
