// Probe shell: instrumentation, LC-like slot skeleton and the in-page API the probe scenario drives.
// The VS Code workbench itself lives in ./workbench.ts and is loaded only by start(), so the shell's
// first-interactive time is measured without it and its bundle contribution is measurable separately.

import "../../src/styles/tokens.css";
import "./probe.css";
import type { LedgerEntry, ProbeApi, ProbeBridge } from "./types";

type WorkerRecord = {
  url: string;
  scheme: string;
  type: string;
  label: string;
  startedAt: number;
  messages: number;
  errors: string[];
};

type ErrorRecord = { at: number; kind: string; message: string; stack?: string };
type NetworkRecord = { url: string; scheme: string; api: string; at: number };

type ProbeState = {
  shellPaintedAt: number | null;
  startCalledAt: number | null;
  workbenchImportedAt: number | null;
  workbenchReadyAt: number | null;
  navigation: { domContentLoaded: number | null; loadEnd: number | null };
};

const probeState: ProbeState = {
  shellPaintedAt: null,
  startCalledAt: null,
  workbenchImportedAt: null,
  workbenchReadyAt: null,
  navigation: { domContentLoaded: null, loadEnd: null },
};

const ledger: LedgerEntry[] = [];
const errors: ErrorRecord[] = [];
const workers: WorkerRecord[] = [];
const network: NetworkRecord[] = [];

function recordError(kind: string, err: unknown): void {
  const e = err as { message?: string; stack?: string; reason?: unknown };
  const message = typeof e?.message === "string" ? e.message : String(err);
  errors.push({ at: performance.now(), kind, message, stack: e?.stack });
  renderHud();
}

window.addEventListener("error", (event) => recordError("error", event.error ?? event.message));
window.addEventListener("unhandledrejection", (event) => recordError("unhandledrejection", event.reason));

// Records every Worker the workbench creates: this is V1's evidence (worker type + URL scheme +
// whether a load error fired), without wrapping the worker's protocol.
const nativeWorker = window.Worker;
const WorkerCtor = function WorkerWrapper(url: string | URL, options?: WorkerOptions): Worker {
  const absolute = String(url);
  let scheme = "";
  try {
    scheme = new URL(absolute, document.baseURI).protocol;
  } catch {
    scheme = "invalid";
  }
  const record: WorkerRecord = {
    url: absolute,
    scheme,
    type: options?.type ?? "classic",
    label: options?.name ?? "",
    startedAt: performance.now(),
    messages: 0,
    errors: [],
  };
  workers.push(record);
  const worker = new nativeWorker(absolute, options);
  worker.addEventListener("message", () => {
    record.messages += 1;
  });
  worker.addEventListener("error", (event) => {
    record.errors.push((event as ErrorEvent).message || "worker error");
  });
  renderHud();
  return worker;
} as unknown as typeof Worker;
WorkerCtor.prototype = nativeWorker.prototype;
window.Worker = WorkerCtor;

const nativeFetch = window.fetch.bind(window);
window.fetch = ((input: RequestInfo | URL, init?: RequestInit) => {
  let url = "";
  try {
    url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    network.push({ url, scheme: new URL(url, document.baseURI).protocol, api: "fetch", at: performance.now() });
  } catch {
    /* not a URL we can read */
  }
  return nativeFetch(input, init);
}) as typeof window.fetch;

const nativeXhrOpen = XMLHttpRequest.prototype.open;
XMLHttpRequest.prototype.open = function open(method: string, url: string | URL, ...rest: unknown[]) {
  try {
    const href = String(url);
    network.push({ url: href, scheme: new URL(href, document.baseURI).protocol, api: "xhr", at: performance.now() });
  } catch {
    /* ignore */
  }
  return (nativeXhrOpen as unknown as (...args: unknown[]) => void).call(this, method, url, ...rest);
} as typeof XMLHttpRequest.prototype.open;

const bridge = (): ProbeBridge | null => {
  const wails = (window as unknown as { go?: { main?: { App?: ProbeBridge } } }).go;
  return wails?.main?.App ?? null;
};

function navigationTimes(): void {
  const [entry] = performance.getEntriesByType("navigation") as PerformanceNavigationTiming[];
  if (entry) {
    probeState.navigation.domContentLoaded = entry.domContentLoadedEventEnd;
    probeState.navigation.loadEnd = entry.loadEventEnd;
  }
}

navigationTimes();
document.addEventListener("DOMContentLoaded", navigationTimes, { once: true });
window.addEventListener("load", navigationTimes, { once: true });

// ---- shell ---------------------------------------------------------------------------------------

const els = {
  project: () => document.getElementById("lc-project-name")!,
  theme: () => document.getElementById("btn-theme") as HTMLButtonElement,
  start: () => document.getElementById("btn-start") as HTMLButtonElement,
  labels: () => document.getElementById("btn-labels") as HTMLButtonElement,
  hud: () => document.getElementById("probe-hud")!,
  hudSummary: () => document.getElementById("probe-hud-summary")!,
  status: () => document.getElementById("probe-status")!,
  ledgerBody: () => document.querySelector<HTMLTableSectionElement>("#probe-ledger tbody")!,
  errors: () => document.getElementById("probe-errors")!,
  workers: () => document.getElementById("probe-workers")!,
};

const SOURCE_LABEL: Record<string, string> = {
  bridge: "Core 桥接",
  fixture: "夹具",
  "fixture-auth": "夹具（登录态）",
  "fixture-fallback": "夹具（桥接失败回退）",
};

function setThemeMode(mode: "light" | "dark"): void {
  document.documentElement.dataset.theme = mode;
  els.theme().textContent = mode === "dark" ? "主题：深色" : "主题：浅色";
}

function setSlotLabels(visible: boolean): void {
  document.documentElement.dataset.slotLabels = visible ? "on" : "off";
}

function renderHud(): void {
  if (els.hud().hidden) return;
  const nav = probeState.navigation;
  els.status().textContent = JSON.stringify(
    {
      shellPaintedMs: probeState.shellPaintedAt,
      startCalledMs: probeState.startCalledAt,
      workbenchImportedMs: probeState.workbenchImportedAt,
      workbenchReadyMs: probeState.workbenchReadyAt,
      firstInteractiveFromNavigationStartMs: probeState.shellPaintedAt,
      totalToWorkbenchReadyMs:
        probeState.shellPaintedAt != null && probeState.workbenchReadyAt != null
          ? Math.round((probeState.workbenchReadyAt - probeState.shellPaintedAt) * 100) / 100
          : null,
      navigation: nav,
      userAgent: navigator.userAgent,
      location: location.href,
      nodeProcess: typeof (window as unknown as { process?: unknown }).process,
      requireType: typeof (window as unknown as { require?: unknown }).require,
      scheme: location.protocol,
    },
    null,
    2,
  );
  const rows = ledger.slice(-60).map((entry, index) => {
    const tr = document.createElement("tr");
    const cells = [
      String(ledger.length - Math.min(ledger.length, 60) + index + 1),
      entry.op,
      entry.path,
      SOURCE_LABEL[entry.source] ?? entry.source,
      entry.ms == null ? "-" : entry.ms.toFixed(2),
      entry.ok ? "ok" : `失败：${entry.error ?? ""}`,
    ];
    for (const cell of cells) {
      const td = document.createElement("td");
      td.textContent = cell;
      tr.append(td);
    }
    return tr;
  });
  els.ledgerBody().replaceChildren(...rows);
  els.errors().textContent = errors.length
    ? errors.map((e) => `${e.kind}: ${e.message}${e.stack ? `\n${e.stack.split("\n").slice(0, 3).join("\n")}` : ""}`).join("\n\n")
    : "（无）";
  els.workers().textContent = workers.length
    ? workers
        .map(
          (w) =>
            `${w.type} worker · scheme ${w.scheme} · messages ${w.messages} · errors ${w.errors.length ? w.errors.join("; ") : "0"}\n  ${w.url}`,
        )
        .join("\n")
    : "（尚未创建 Worker）";
  const total = ledger.length;
  const bridgeCalls = ledger.filter((e) => e.source === "bridge").length;
  const fixtures = ledger.filter((e) => e.source.startsWith("fixture")).length;
  els.hudSummary().textContent = `台账 ${total} 条（桥接 ${bridgeCalls} / 夹具 ${fixtures}）· 错误 ${errors.length} · worker ${workers.length}`;
}

function showHud(visible: boolean): void {
  els.hud().hidden = !visible;
  renderHud();
}

els.theme().addEventListener("click", () => {
  const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  void apiRef?.setTheme(next);
});
els.hud().addEventListener("click", (event) => {
  if ((event.target as HTMLElement).id === "btn-hud-close") showHud(false);
});
els.labels().addEventListener("click", () => {
  setSlotLabels(document.documentElement.dataset.slotLabels !== "on");
});
els.start().addEventListener("click", () => {
  void startProbe((window as unknown as { __probeProject?: string }).__probeProject);
});

setSlotLabels(true);

// ---- probe API -----------------------------------------------------------------------------------

let apiRef: { setTheme(mode: "light" | "dark"): Promise<unknown> } | null = null;

type WorkbenchModule = {
  startWorkbench(options: { projectPath: string | null; themeMode: "light" | "dark" }): Promise<unknown>;
  setTheme(mode: "light" | "dark"): Promise<unknown>;
  measureHosts(): Promise<unknown>;
  resizeHost(slot: string, size: { width?: number; height?: number }): Promise<unknown>;
  keybindingReport(): Promise<unknown>;
  memorySnapshot(label: string): Promise<unknown>;
  state(): unknown;
};

let workbench: WorkbenchModule | null = null;

async function startProbe(projectPath: string | null | undefined): Promise<unknown> {
  if (probeState.startCalledAt != null && workbench) {
    return { alreadyStarted: true, ...(workbench.state() as object) };
  }
  probeState.startCalledAt = performance.now();
  els.start().disabled = true;
  els.project().textContent = projectPath ?? "（没有项目：夹具模式）";
  const mode = (document.documentElement.dataset.theme === "light" ? "light" : "dark") as "light" | "dark";

  const bridgeApi = bridge();
  let opened: { ok: boolean; workspace?: string; error?: string } = { ok: false, error: "no Wails bridge" };
  if (bridgeApi && projectPath) {
    try {
      const state = await bridgeApi.OpenWorkspace(projectPath);
      opened = { ok: true, workspace: state?.workspace ?? projectPath };
    } catch (error) {
      opened = { ok: false, error: String(error) };
    }
  }

  // Dynamic import is the measured behavior here: V3 requires the workbench to load only on first
  // IDE entry, so the chunk boundary must stay at runtime.
  const module = await import("./workbench");
  probeState.workbenchImportedAt = performance.now();
  workbench = module as unknown as WorkbenchModule;
  const detail = await workbench.startWorkbench({ projectPath: projectPath ?? null, themeMode: mode });
  apiRef = workbench;
  probeState.workbenchReadyAt = performance.now();
  els.start().disabled = false;
  renderHud();
  window.__lcProbeStarted = true;
  return { opened, detail };
}

const api: ProbeApi = {
  version: 1,
  ready: () => bridge() != null,
  state: () => ({
    ...probeState,
    theme: document.documentElement.dataset.theme,
    ledgerCount: ledger.length,
    errors: errors.length,
    workers: workers.length,
    started: window.__lcProbeStarted === true,
  }),
  start: (options) => startProbe(options?.projectPath),
  setTheme: async (mode) => {
    setThemeMode(mode);
    if (workbench) await workbench.setTheme(mode);
    renderHud();
    return mode;
  },
  toggleTheme: async () => {
    const next = (document.documentElement.dataset.theme === "dark" ? "light" : "dark") as "light" | "dark";
    await api.setTheme(next);
    return next;
  },
  measureHosts: async () => {
    const shell = {
      activity: rectOf("#host-activity"),
      sidebar: rectOf("#host-sidebar"),
      editor: rectOf("#host-editor"),
      panel: rectOf("#host-panel"),
      agent: rectOf("#lc-agent-slot"),
      status: rectOf("#host-status"),
    };
    let parts: unknown = null;
    if (workbench) parts = await workbench.measureHosts();
    return { shell, parts, devicePixelRatio: window.devicePixelRatio };
  },
  resizeHost: async (slot, size) => {
    const host = document.getElementById(`host-${slot}`);
    if (!host) throw new Error(`no host for ${slot}`);
    if (size.width != null) host.style.width = `${size.width}px`;
    if (size.height != null) host.style.height = `${size.height}px`;
    await nextFrame();
    await nextFrame();
    await new Promise((resolve) => setTimeout(resolve, 120));
    return workbench ? workbench.resizeHost(slot, size) : { host: rectOf(`#host-${slot}`) };
  },
  keybindingReport: async () => {
    if (!workbench) throw new Error("workbench not started");
    return workbench.keybindingReport();
  },
  memorySnapshot: async (label) => {
    if (!workbench) throw new Error("workbench not started");
    return workbench.memorySnapshot(label);
  },
  ledger: () => ledger.slice(),
  errors: () => errors.slice(),
  workerRecords: () => workers.slice(),
  networkRecords: () => network.slice(),
  setHud: (visible) => {
    showHud(visible);
    return !els.hud().hidden;
  },
  setSlotLabels: (visible) => {
    setSlotLabels(visible);
    return document.documentElement.dataset.slotLabels;
  },
};

function rectOf(selector: string) {
  const el = document.querySelector(selector);
  if (!el) return null;
  const rect = el.getBoundingClientRect();
  return { x: Math.round(rect.x), y: Math.round(rect.y), width: Math.round(rect.width), height: Math.round(rect.height) };
}

function nextFrame(): Promise<void> {
  return new Promise((resolve) => requestAnimationFrame(() => resolve()));
}

function appendLedger(entry: LedgerEntry): void {
  entry.seq = ledger.length + 1;
  ledger.push(entry);
  if (!els.hud().hidden) renderHud();
}

// The workbench module needs the same ledger and instrumentation records.
window.__lcProbeInternals = {
  appendLedger,
  recordError,
  workers,
  errors,
  network,
};

(window as unknown as { __lcProbe: ProbeApi }).__lcProbe = api;

requestAnimationFrame(() => {
  requestAnimationFrame(() => {
    probeState.shellPaintedAt = performance.now();
    renderHud();
  });
});

// Keep the HUD live while the app is idle (e.g. after a scenario toggles it).
setInterval(() => {
  if (!els.hud().hidden) renderHud();
}, 750);

export type { WorkbenchModule };
