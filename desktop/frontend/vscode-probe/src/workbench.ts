// The lazy workbench chunk: the only module that imports @codingame/monaco-vscode-*. The shell never
// loads it until start(), so its bytes and load time are attributable to "first IDE entry".

import "@codingame/monaco-vscode-theme-defaults-default-extension";

import {
  getService,
  initialize as initializeServices,
  ICommandService,
  IEditorService,
  IPaneCompositePartService,
  IWorkbenchLayoutService,
  IWorkbenchThemeService,
} from "@codingame/monaco-vscode-api";
import { Color } from "@codingame/monaco-vscode-api/vscode/vs/base/common/color";
import { URI } from "@codingame/monaco-vscode-api/vscode/vs/base/common/uri";
import { KeyCodeUtils } from "@codingame/monaco-vscode-api/vscode/vs/base/common/keyCodes";
import { KeybindingsRegistry } from "@codingame/monaco-vscode-api/vscode/vs/platform/keybinding/common/keybindingsRegistry";
import type { IKeybindingItem } from "@codingame/monaco-vscode-api/vscode/vs/platform/keybinding/common/keybindingsRegistry";
import { IEditorWorkerService } from "@codingame/monaco-vscode-api/vscode/vs/editor/common/services/editorWorker.service";

import getBaseServiceOverride from "@codingame/monaco-vscode-base-service-override";
import getConfigurationServiceOverride from "@codingame/monaco-vscode-configuration-service-override";
import getEnvironmentServiceOverride from "@codingame/monaco-vscode-environment-service-override";
import getExtensionServiceOverride from "@codingame/monaco-vscode-extensions-service-override";
import getFilesServiceOverride, {
  FileSystemProviderCapabilities,
  FileSystemProviderError,
  FileSystemProviderErrorCode,
  FileType,
  registerFileSystemOverlay,
} from "@codingame/monaco-vscode-files-service-override";
import getHostServiceOverride from "@codingame/monaco-vscode-host-service-override";
import getLifecycleServiceOverride from "@codingame/monaco-vscode-lifecycle-service-override";
import getModelServiceOverride from "@codingame/monaco-vscode-model-service-override";
import getNotificationsServiceOverride from "@codingame/monaco-vscode-notifications-service-override";
import getStorageServiceOverride from "@codingame/monaco-vscode-storage-service-override";
import getThemeServiceOverride from "@codingame/monaco-vscode-theme-service-override";
import getExplorerServiceOverride from "@codingame/monaco-vscode-explorer-service-override";
import getStatusBarServiceOverride from "@codingame/monaco-vscode-view-status-bar-service-override";
import getWorkspaceTrustServiceOverride from "@codingame/monaco-vscode-workspace-trust-service-override";
import getUserDataProfileServiceOverride from "@codingame/monaco-vscode-user-data-profile-service-override";
import getViewsServiceOverride, {
  Parts,
  ViewContainerLocation,
  isPartVisibile,
  registerCustomView,
  renderActivitybarPar,
  renderEditorPart,
  renderPanelPart,
  renderSidebarPart,
  renderStatusBarPart,
  setPartVisibility,
} from "@codingame/monaco-vscode-views-service-override";

import EditorWorker from "monaco-editor/esm/vs/editor/editor.worker.js?worker";
import ExtensionHostWorkerUrl from "@codingame/monaco-vscode-api/workers/extensionHost.worker?worker&url";

import { DEFAULT_KEYBINDINGS } from "../../src/workbench/commands/default-keybindings";
import { normalizeChord } from "../../src/workbench/commands/keymap";
import type { LedgerEntry, LedgerSource, ProbeBridge } from "./types";

const PROBE_ROOT = "/lc-probe";
const PROBE_ROOT_URI = URI.file(PROBE_ROOT);
const WORKSPACE_REL = PROBE_ROOT;

const internals = window.__lcProbeInternals;

type BridgeDirEntry = { name: string; path: string; kind: string; size?: number };
type DirListingLike = { entries: BridgeDirEntry[]; truncated?: boolean };

const bridgeApp = (): ProbeBridge | null => window.go?.main?.App ?? null;

function logLedger(op: string, path: string, source: LedgerSource, startedAt: number, error?: string, detail?: string): void {
  const entry: LedgerEntry = {
    seq: 0,
    at: performance.now(),
    op,
    path,
    source,
    ok: error == undefined,
    ms: Math.round((performance.now() - startedAt) * 100) / 100,
    error,
    detail,
  };
  internals.appendLedger(entry);
}

// ---- fixture content (CORE-REQ-02 is pending: Core has no file-content API) ----------------------

const FIXTURE_NOTICE = "// [探针夹具] 内容来自内存夹具，不是磁盘上的真实文件（CORE-REQ-02 未决）。\n";

const FIXTURE_CONTENT: Record<string, string> = {
  "README.md": `<!-- [探针夹具] 内容来自内存夹具，不是磁盘上的真实文件（CORE-REQ-02 未决）。 -->
# 探针夹具项目

这个项目由 UI 探针运行器创建；目录结构来自 Core 的 ListDir，文件内容来自这里的夹具。
`,
  "src/app.ts": `${FIXTURE_NOTICE}export interface Task {
  id: string;
  title: string;
}

export function greet(name: string): string {
  // 中文注释：夹具内容用于编辑器渲染与输入法 UAT。
  return \`你好，\${name}\`;
}

export const tasks: Task[] = [
  { id: "t1", title: "验证 WKWebView 里的工作台" },
  { id: "t2", title: "验证中文输入法" },
];
`,
  "src/lib/util.ts": `${FIXTURE_NOTICE}export function add(a: number, b: number): number {
  return a + b;
}

export function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max);
}
`,
  "docs/notes.md": `<!-- [探针夹具] 内容来自内存夹具，不是磁盘上的真实文件（CORE-REQ-02 未决）。 -->
# 探针记录

- 目录列表：Core ListDir（桥接）
- 文件内容：内存夹具
`,
  "scratch.txt": `${FIXTURE_NOTICE}untracked fixture file
`,
};

const FIXTURE_DIRS: Record<string, string[]> = {
  "": ["README.md", "docs", "scratch.txt", "src"],
  docs: ["notes.md"],
  src: ["app.ts", "lib"],
  "src/lib": ["util.ts"],
};

function fixtureEntries(rel: string): BridgeDirEntry[] {
  const names = FIXTURE_DIRS[rel];
  if (!names) return [];
  return names.map((name) => {
    const child = rel === "" ? name : `${rel}/${name}`;
    const isDir = child in FIXTURE_DIRS;
    return {
      name,
      path: child,
      kind: isDir ? "dir" : "file",
      size: isDir ? 0 : new TextEncoder().encode(FIXTURE_CONTENT[child] ?? "").length,
    };
  });
}

function placeholderContent(rel: string): string {
  return `${FIXTURE_NOTICE}// 这个文件出现在 Core 的目录列表中，但探针没有它的内容（CORE-REQ-02 未决）：${rel}\n`;
}

// ---- file system provider: listings through the real bridge, contents from the labelled fixture ---

type ListingResult = { listing: DirListingLike; source: LedgerSource; error?: string };

async function listDirectory(rel: string): Promise<ListingResult> {
  const startedAt = performance.now();
  const app = bridgeApp();
  if (app) {
    try {
      const listing = await app.ListDir(rel);
      logLedger("readDirectory", rel === "" ? PROBE_ROOT : `${PROBE_ROOT}/${rel}`, "bridge", startedAt, undefined, `${listing.entries.length} 项`);
      return { listing, source: "bridge" };
    } catch (error) {
      const message = String(error);
      logLedger("readDirectory", rel === "" ? PROBE_ROOT : `${PROBE_ROOT}/${rel}`, "fixture-fallback", startedAt, message);
      return { listing: { entries: fixtureEntries(rel) }, source: "fixture-fallback", error: message };
    }
  }
  logLedger("readDirectory", rel === "" ? PROBE_ROOT : `${PROBE_ROOT}/${rel}`, "fixture", startedAt, undefined, "no Wails bridge");
  return { listing: { entries: fixtureEntries(rel) }, source: "fixture" };
}

function relativePath(resource: { path: string }): string {
  if (!resource.path.startsWith(PROBE_ROOT)) {
    throw FileSystemProviderError.create(`outside the probe root: ${resource.path}`, FileSystemProviderErrorCode.FileNotFound);
  }
  return resource.path.slice(PROBE_ROOT.length + 1);
}

const listingCache = new Map<string, ListingResult>();

async function cachedListing(rel: string): Promise<ListingResult> {
  const cached = listingCache.get(rel);
  if (cached) return cached;
  const result = await listDirectory(rel);
  listingCache.set(rel, result);
  return result;
}

function statOfEntry(entry: BridgeDirEntry): { type: FileType; ctime: number; mtime: number; size: number } {
  return {
    type: entry.kind === "dir" ? FileType.Directory : FileType.File,
    ctime: 0,
    mtime: 0,
    size: entry.kind === "dir" ? 0 : entry.size ?? 0,
  };
}

const unusedFileChange = () => ({ dispose: () => undefined });

class LCProbeFileSystemProvider {
  readonly capabilities =
    FileSystemProviderCapabilities.FileReadWrite | FileSystemProviderCapabilities.PathCaseSensitive;
  readonly onDidChangeCapabilities = unusedFileChange;
  readonly onDidChangeFile = unusedFileChange;

  watch(resource: { path: string }): { dispose(): void } {
    const startedAt = performance.now();
    logLedger("watch", resource.path, "fixture", startedAt, undefined, "watch is a no-op in the probe");
    return { dispose: () => undefined };
  }

  async stat(resource: { path: string }) {
    const startedAt = performance.now();
    const rel = relativePath(resource);
    if (rel === "") {
      logLedger("stat", PROBE_ROOT, "bridge", startedAt, undefined, "workspace root");
      return { type: FileType.Directory, ctime: 0, mtime: 0, size: 0 };
    }
    const parent = rel.includes("/") ? rel.slice(0, rel.lastIndexOf("/")) : "";
    const name = rel.includes("/") ? rel.slice(rel.lastIndexOf("/") + 1) : rel;
    const result = await cachedListing(parent);
    const entry = result.listing.entries.find((candidate) => candidate.name === name);
    if (!entry) {
      logLedger("stat", resource.path, result.source, startedAt, "条目不在父目录列表里");
      throw FileSystemProviderError.create(`not found: ${resource.path}`, FileSystemProviderErrorCode.FileNotFound);
    }
    logLedger("stat", resource.path, result.source, startedAt, undefined, entry.kind);
    return statOfEntry(entry);
  }

  async readdir(resource: { path: string }) {
    const startedAt = performance.now();
    const rel = relativePath(resource);
    const result = await cachedListing(rel);
    const entries = result.listing.entries.map((entry) => [entry.name, entry.kind === "dir" ? FileType.Directory : FileType.File] as [string, FileType]);
    logLedger("readdir", resource.path, result.source, startedAt, undefined, `${entries.length} 项`);
    return entries;
  }

  async readFile(resource: { path: string }): Promise<Uint8Array> {
    const startedAt = performance.now();
    const rel = relativePath(resource);
    const fixture = FIXTURE_CONTENT[rel];
    const content = fixture ?? placeholderContent(rel);
    logLedger("readFile", resource.path, "fixture", startedAt, undefined, fixture ? "fixture content" : "placeholder (no Core content API)");
    return new TextEncoder().encode(content);
  }

  async writeFile(): Promise<void> {
    throw FileSystemProviderError.create("read-only probe provider", FileSystemProviderErrorCode.NoPermissions);
  }

  mkdir(): Promise<void> {
    throw FileSystemProviderError.create("read-only probe provider", FileSystemProviderErrorCode.NoPermissions);
  }

  delete(): Promise<void> {
    throw FileSystemProviderError.create("read-only probe provider", FileSystemProviderErrorCode.NoPermissions);
  }

  rename(): Promise<void> {
    throw FileSystemProviderError.create("read-only probe provider", FileSystemProviderErrorCode.NoPermissions);
  }
}

// ---- colour theme generated from LC tokens --------------------------------------------------------

// Colour ids chosen from the parts the probe mounts. Values are CSS custom properties in tokens.css,
// read for the active html[data-theme]; nothing is a stock VS Code colour.
const TOKEN_COLORS: Record<string, string> = {
  foreground: "--fg",
  descriptionForeground: "--fg-3",
  "editor.background": "--surface-content-solid",
  "editor.foreground": "--fg",
  "editorLineNumber.foreground": "--fg-4",
  "editorLineNumber.activeForeground": "--fg-2",
  "editorCursor.foreground": "--accent",
  "editor.selectionBackground": "--state-selected",
  "editor.lineHighlightBackground": "--state-hover",
  "editorIndentGuide.background1": "--line",
  "editorGutter.background": "--surface-content-solid",
  "editorGroupHeader.tabsBackground": "--bg-window",
  "editorGroupHeader.tabsBorder": "--line",
  "tab.activeBackground": "--surface-content-solid",
  "tab.activeForeground": "--fg",
  "tab.inactiveBackground": "--bg-window",
  "tab.inactiveForeground": "--fg-3",
  "tab.border": "--line",
  "tab.activeBorderTop": "--accent",
  "tab.unfocusedActiveForeground": "--fg-2",
  "activityBar.background": "--bg-window",
  "activityBar.foreground": "--fg",
  "activityBar.inactiveForeground": "--fg-3",
  "activityBar.border": "--line",
  "activityBarBadge.background": "--accent",
  "activityBarBadge.foreground": "--fg-on-accent",
  "sideBar.background": "--bg-window",
  "sideBar.foreground": "--fg-2",
  "sideBar.border": "--line",
  "sideBarTitle.foreground": "--fg",
  "sideBarSectionHeader.background": "--bg-window",
  "sideBarSectionHeader.foreground": "--fg-2",
  "sideBarSectionHeader.border": "--line",
  "panel.background": "--surface-content-solid",
  "panel.border": "--line",
  "panelTitle.activeForeground": "--fg",
  "panelTitle.inactiveForeground": "--fg-3",
  "panelTitle.activeBorder": "--accent",
  "statusBar.background": "--bg-window",
  "statusBar.foreground": "--fg-2",
  "statusBar.border": "--line",
  "statusBarItem.hoverBackground": "--state-hover",
  "list.activeSelectionBackground": "--state-selected",
  "list.activeSelectionForeground": "--fg",
  "list.inactiveSelectionBackground": "--state-selected",
  "list.hoverBackground": "--state-hover",
  "list.focusOutline": "--focus-ring",
  "list.highlightForeground": "--accent",
  "input.background": "--surface-control",
  "input.foreground": "--fg",
  "input.border": "--line",
  "focusBorder": "--focus-ring",
  "menu.background": "--surface-float-solid",
  "menu.foreground": "--fg",
  "menu.border": "--line",
  "menu.selectionBackground": "--state-selected",
  "quickInput.background": "--surface-float-solid",
  "quickInput.foreground": "--fg",
  "editorWidget.background": "--surface-float-solid",
  "editorWidget.border": "--line",
  "editorHoverWidget.background": "--surface-float-solid",
  "editorHoverWidget.border": "--line",
  "badge.background": "--accent",
  "badge.foreground": "--fg-on-accent",
  "button.background": "--accent",
  "button.foreground": "--fg-on-accent",
  "button.hoverBackground": "--accent-hover",
  "progressBar.background": "--accent",
  "textLink.foreground": "--accent-fg",
  "errorForeground": "--bad",
  "warningForeground": "--warn",
  "sash.hoverBorder": "--accent",
  "scrollbar.shadow": "--line-strong",
  "widget.border": "--line",
  "selection.background": "--state-selected",
  "editorGroup.border": "--line",
  "editorGroup.dropBackground": "--accent-soft",
  "titleBar.activeBackground": "--bg-window",
  "titleBar.activeForeground": "--fg-2",
  "breadcrumb.background": "--surface-content-solid",
  "breadcrumb.foreground": "--fg-3",
  "breadcrumb.focusForeground": "--fg",
};

// Workbench transient colours must be Color instances: the theme service hands them to CSS
// participants that call methods like color.transparent(), so a raw string throws.
const colorProbe = document.createElement("span");
colorProbe.hidden = true;
document.body.append(colorProbe);
function tokenColor(name: string): Color | null {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  if (!value || value.startsWith("var(") || value.includes("gradient(")) return null;
  colorProbe.style.color = "";
  colorProbe.style.color = value;
  const resolved = getComputedStyle(colorProbe).color;
  return Color.Format.CSS.parse(resolved) ?? null;
}

function colorsFromTokens(): Record<string, Color> {
  const colors: Record<string, Color> = {};
  for (const [id, token] of Object.entries(TOKEN_COLORS)) {
    const value = tokenColor(token);
    if (value) colors[id] = value;
  }
  return colors;
}

// ---- host measurement ------------------------------------------------------------------------------

function rectOf(selector: string): { x: number; y: number; width: number; height: number } | null {
  const element = document.querySelector(selector);
  if (!element) return null;
  const rect = element.getBoundingClientRect();
  return { x: Math.round(rect.x), y: Math.round(rect.y), width: Math.round(rect.width), height: Math.round(rect.height) };
}

function partRootOf(host: Element): HTMLElement | null {
  return host.querySelector<HTMLElement>(".monaco-workbench-part") ?? host.querySelector<HTMLElement>(".part");
}

function measureSlot(slot: string) {
  const host = document.querySelector(`#host-${slot}`);
  if (!host) return null;
  const part = partRootOf(host);
  const child = part?.firstElementChild ?? null;
  const innerEditor = host.querySelector<HTMLElement>(".monaco-editor");
  const partRect = part?.getBoundingClientRect();
  return {
    slot,
    host: rectOf(`#host-${slot}`),
    part: part && partRect
      ? {
          id: part.id,
          classes: part.className,
          x: Math.round(partRect.x),
          y: Math.round(partRect.y),
          width: Math.round(partRect.width),
          height: Math.round(partRect.height),
        }
      : null,
    partFirstChildHeight: child ? Math.round(child.getBoundingClientRect().height) : null,
    innerEditor: innerEditor
      ? {
          width: Math.round(innerEditor.getBoundingClientRect().width),
          height: Math.round(innerEditor.getBoundingClientRect().height),
        }
      : null,
  };
}

function editorTabs(): { title: string; active: boolean }[] {
  return Array.from(document.querySelectorAll<HTMLElement>(".tabs-container .tab")).map((tab) => ({
    title: (tab.getAttribute("aria-label") ?? tab.textContent ?? "").trim(),
    active: tab.classList.contains("active") || tab.getAttribute("aria-selected") === "true",
  }));
}

// ---- keybinding ownership --------------------------------------------------------------------------

const LC_TUPLE = (chord: string): string => {
  const parts = normalizeChord(chord).split("+");
  const mods = new Set(parts.slice(0, -1));
  const key = parts[parts.length - 1];
  return [
    mods.has("ctrl") ? "ctrl" : "",
    mods.has("alt") ? "alt" : "",
    mods.has("shift") ? "shift" : "",
    mods.has("mod") || mods.has("cmd") ? "cmd" : "",
    key,
  ].join("|");
};

function canonicalKey(name: string): string {
  const key = name.toLowerCase();
  const aliases: Record<string, string> = {
    leftarrow: "left",
    rightarrow: "right",
    uparrow: "up",
    downarrow: "down",
    arrowleft: "left",
    arrowright: "right",
    arrowup: "up",
    arrowdown: "down",
    comma: ",",
    period: ".",
    semicolon: ";",
    backquote: "`",
    slash: "/",
    minus: "-",
    equal: "=",
    backslash: "\\",
    quote: "'",
    bracketleft: "[",
    bracketright: "]",
  };
  return aliases[key] ?? key;
}

function vsCodeTuple(item: IKeybindingItem): string | null {
  const chords = item.keybinding?.chords;
  if (!chords || chords.length !== 1) return null;
  const chord = chords[0];
  if (!("keyCode" in chord)) return null;
  return [
    chord.ctrlKey ? "ctrl" : "",
    chord.altKey ? "alt" : "",
    chord.shiftKey ? "shift" : "",
    chord.metaKey ? "cmd" : "",
    canonicalKey(KeyCodeUtils.toString(chord.keyCode)),
  ].join("|");
}

function chordText(chord: { ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean; keyCode: number }): string {
  const mods = [chord.ctrlKey ? "ctrl" : "", chord.altKey ? "alt" : "", chord.shiftKey ? "shift" : "", chord.metaKey ? "cmd" : ""].filter(Boolean);
  return [...mods, canonicalKey(KeyCodeUtils.toString(chord.keyCode))].join("+");
}

function vsCodeChordText(item: IKeybindingItem): string {
  const chords = item.keybinding?.chords ?? [];
  return chords.map((chord) => ("keyCode" in chord ? chordText(chord) : "?")).join(", ");
}

// ---- start -----------------------------------------------------------------------------------------

let started = false;
let themeServiceRef: IWorkbenchThemeService | null = null;
let layoutRef: IWorkbenchLayoutService | null = null;
let baseThemeIds: { dark: string; light: string } = { dark: "", light: "" };

function installWorkers(): void {
  window.MonacoEnvironment = {
    getWorker(_moduleId, label) {
      if (label === "editorWorkerService") return new EditorWorker();
      // Anything else is deliberately not wired: the probe runs no extension host and no language
      // server. Throwing records the request in the page's worker ledger instead of silently hanging.
      throw new Error(`probe has no worker for ${label}`);
    },
  };
}

async function openOneEditor(editorService: IEditorService, relative: string): Promise<unknown> {
  return editorService.openEditor({
    resource: URI.file(`${PROBE_ROOT}/${relative}`),
    options: { pinned: true },
  });
}

async function waitFor(predicate: () => boolean, label: string, timeoutMs = 12000): Promise<boolean> {
  const deadline = performance.now() + timeoutMs;
  while (performance.now() < deadline) {
    if (predicate()) return true;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`timed out waiting for ${label}`);
}

export async function startWorkbench(options: { projectPath: string | null; themeMode: "light" | "dark" }) {
  if (started) return { alreadyStarted: true };
  started = true;

  const shell = document.getElementById("lc-shell");
  // Theme custom properties and part CSS are scoped to .monaco-workbench; the views mode does not add
  // the class itself (workbench.js only stores the container), so the shell root carries it.
  shell?.classList.add("monaco-workbench", "mac");

  installWorkers();

  const provider = new LCProbeFileSystemProvider();
  registerFileSystemOverlay(0, provider as unknown as Parameters<typeof registerFileSystemOverlay>[1]);

  // A panel view proves the bottom panel is a real VS Code part fed by the views API, not the LC
  // terminal (Core PTY integration is outside this probe).
  registerCustomView({
    id: "lc.probe.terminal",
    name: "终端（探针占位）",
    location: ViewContainerLocation.Panel,
    order: 1,
    renderBody(container) {
      const body = document.createElement("div");
      body.style.padding = "10px 12px";
      body.style.fontFamily = "ui-monospace, 'SF Mono', Menlo, monospace";
      body.style.fontSize = "12px";
      body.style.color = "var(--vscode-descriptionForeground, #98a4b9)";
      body.textContent = "LC 的终端由 Core PTY 实现（DESIGN §2.2）。这个面板分页只证明 VS Code 的面板部件与分页容器可用。";
      container.append(body);
      return { dispose: () => body.remove() };
    },
  });

  const constructionOptions: Parameters<typeof initializeServices>[2] = {
    workspaceProvider: {
      trusted: true,
      // eslint-disable-next-line @typescript-eslint/require-await
      open: async () => false,
      workspace: { folderUri: PROBE_ROOT_URI },
    },
    productConfiguration: {
      nameShort: "LumenCortex Probe",
      nameLong: "LumenCortex IDE probe",
      version: "0.1.0",
    },
    configurationDefaults: {
      "workbench.startupEditor": "none",
      "workbench.activityBar.location": "default",
      "window.commandCenter": false,
      "editor.fontSize": 12.5,
      "editor.fontFamily": "ui-monospace, 'SF Mono', Menlo, monospace",
      "editor.lineHeight": 1.6,
      "editor.minimap.enabled": false,
      "editor.renderWhitespace": "none",
      "editor.tabSize": 2,
      "editor.wordWrap": "off",
      "editor.cursorBlinking": "smooth",
      "editor.multiCursorModifier": "ctrlCmd",
      "files.autoSave": "off",
      "explorer.compactFolders": false,
      "workbench.tree.indent": 12,
      "workbench.editor.showTabs": "multiple",
    },
    windowIndicator: { label: "VS Code workbench probe", tooltip: "", command: "" },
  };

  await initializeServices(
    {
      ...getBaseServiceOverride(),
      ...getConfigurationServiceOverride(),
      ...getEnvironmentServiceOverride(),
      ...getExtensionServiceOverride({ enableWorkerExtensionHost: false }),
      ...getFilesServiceOverride(),
      ...getHostServiceOverride(),
      ...getLifecycleServiceOverride(),
      ...getModelServiceOverride(),
      ...getNotificationsServiceOverride(),
      ...getStorageServiceOverride(),
      ...getThemeServiceOverride(),
      ...getWorkspaceTrustServiceOverride(),
      ...getUserDataProfileServiceOverride(),
      ...getExplorerServiceOverride(),
      ...getStatusBarServiceOverride(),
      ...getViewsServiceOverride(),
    },
    document.body,
    constructionOptions,
    { userHome: URI.file("/probe-home") },
  );

  layoutRef = await getService(IWorkbenchLayoutService);
  themeServiceRef = await getService(IWorkbenchThemeService);

  const hosts = {
    activity: document.getElementById("host-activity")!,
    sidebar: document.getElementById("host-sidebar")!,
    editor: document.getElementById("host-editor")!,
    panel: document.getElementById("host-panel")!,
    status: document.getElementById("host-status")!,
  };

  renderActivitybarPar(hosts.activity);
  renderSidebarPart(hosts.sidebar);
  renderEditorPart(hosts.editor);
  renderPanelPart(hosts.panel);
  renderStatusBarPart(hosts.status);

  // Bring the slots VS Code hides by default back: the sidebar, the bottom panel and the explorer view.
  if (!isPartVisibile(Parts.SIDEBAR_PART)) setPartVisibility(Parts.SIDEBAR_PART, true);
  layoutRef.setPartHidden(false, Parts.PANEL_PART);

  const paneComposite = await getService(IPaneCompositePartService);
  await (paneComposite as unknown as { openPaneComposite(id: string, location: ViewContainerLocation, focus?: boolean): Promise<unknown> }).openPaneComposite(
    "workbench.view.explorer",
    ViewContainerLocation.Sidebar,
    true,
  );
  await (paneComposite as unknown as { openPaneComposite(id: string, location: ViewContainerLocation, focus?: boolean): Promise<unknown> }).openPaneComposite(
    "lc.probe.terminal",
    ViewContainerLocation.Panel,
    false,
  );

  const editorService = await getService(IEditorService);
  await openOneEditor(editorService, "README.md");
  await openOneEditor(editorService, "src/app.ts");
  await waitFor(() => editorTabs().length >= 2, "two editor tabs");
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

  await applyTheme(options.themeMode);

  // The editor worker must be loadable and answer a request: computeStringEditFromDiff is a pure
  // worker round trip that needs no language service.
  const workerEvidence = await exerciseEditorWorker();

  // A second, bare module worker for the extension-host script records whether a wss://... scheme
  // worker loads at all; the probe never starts an extension host (DESIGN §2.2).
  const extensionWorkerEvidence = await probeExtensionWorkerScript();

  const state = {
    projectPath: options.projectPath,
    probeRoot: PROBE_ROOT,
    placedParts: Object.fromEntries(Object.entries(hosts).map(([name, host]) => [name, partRootOf(host)?.id ?? null])),
    visibleParts: {
      activity: isPartVisibile(Parts.ACTIVITYBAR_PART),
      sidebar: isPartVisibile(Parts.SIDEBAR_PART),
      editor: isPartVisibile(Parts.EDITOR_PART),
      panel: isPartVisibile(Parts.PANEL_PART),
      statusbar: isPartVisibile(Parts.STATUSBAR_PART),
    },
    themes: baseThemeIds,
    tabs: editorTabs(),
    workerEvidence,
    extensionWorkerEvidence,
    wallClock: Date.now(),
  };
  return state;
}

export async function setTheme(mode: "light" | "dark") {
  document.documentElement.dataset.theme = mode;
  await applyTheme(mode);
  return { mode, theme: document.documentElement.dataset.theme, colors: Object.keys(colorsFromTokens()).length };
}

async function applyTheme(mode: "light" | "dark") {
  if (!themeServiceRef) return;
  const service = themeServiceRef as unknown as {
    getColorThemes(): Promise<{ id: string; label: string; settingsId?: string }[]>;
    setColorTheme(id: string, target?: unknown): Promise<unknown>;
    registerColorThemeOverlay(getColors: () => Record<string, unknown>): { dispose(): void };
  };
  const themes = await service.getColorThemes();
  if (!baseThemeIds.dark || !baseThemeIds.light) {
    const byLabel = (pattern: RegExp) => themes.find((theme) => pattern.test(theme.label) || pattern.test(theme.settingsId ?? ""))?.id;
    baseThemeIds = {
      dark: byLabel(/dark modern/i) ?? byLabel(/dark/i) ?? themes[0]?.id ?? "",
      light: byLabel(/light modern/i) ?? byLabel(/light/i) ?? themes[themes.length - 1]?.id ?? "",
    };
    service.registerColorThemeOverlay(colorsFromTokens);
  }
  const id = mode === "dark" ? baseThemeIds.dark : baseThemeIds.light;
  if (id) await service.setColorTheme(id, undefined);
}

async function exerciseEditorWorker(): Promise<Record<string, unknown>> {
  const startedAt = performance.now();
  try {
    const workerService = await getService(IEditorWorkerService);
    const service = workerService as unknown as {
      computeStringEditFromDiff(
        original: string,
        modified: string,
        options: { maxComputationTimeMs: number },
        algorithm: string,
      ): Promise<unknown>;
    };
    const result = await service.computeStringEditFromDiff("const a = 1;\n", "const a = 2;\n", { maxComputationTimeMs: 5000 }, "advanced");
    return { ok: true, ms: Math.round((performance.now() - startedAt) * 100) / 100, result };
  } catch (error) {
    internals.recordError("editorWorker", error);
    return { ok: false, ms: Math.round((performance.now() - startedAt) * 100) / 100, error: String(error) };
  }
}

async function probeExtensionWorkerScript(): Promise<Record<string, unknown>> {
  const startedAt = performance.now();
  let worker: Worker | null = null;
  try {
    worker = new Worker(ExtensionHostWorkerUrl, { type: "module", name: "lc-probe-extension-host-script" });
    const firstMessage = await Promise.race([
      new Promise<boolean>((resolve) => {
        worker?.addEventListener("message", () => resolve(true), { once: true });
        setTimeout(() => resolve(false), 3000);
      }),
      new Promise<boolean>((resolve) => {
        worker?.addEventListener("error", () => resolve(false), { once: true });
        setTimeout(() => resolve(false), 3000);
      }),
    ]);
    return { ok: true, gotMessage: firstMessage, url: ExtensionHostWorkerUrl, ms: Math.round((performance.now() - startedAt) * 100) / 100 };
  } catch (error) {
    internals.recordError("extensionWorker", error);
    return { ok: false, error: String(error), url: ExtensionHostWorkerUrl };
  } finally {
    worker?.terminate();
  }
}

// ---- measurements exposed to the probe step -------------------------------------------------------

export function state() {
  return { started, tabs: editorTabs() };
}

export async function measureHosts() {
  const slots = ["activity", "sidebar", "editor", "panel", "status"].map(measureSlot);
  return {
    slots,
    tabs: editorTabs(),
    editorCount: document.querySelectorAll(".monaco-editor").length,
    workbenchRootClass: document.getElementById("lc-shell")?.className ?? null,
    theme: document.documentElement.dataset.theme,
    themeIds: baseThemeIds,
    cssVarsOnPart: (() => {
      const part = document.querySelector<HTMLElement>(".monaco-workbench-part");
      if (!part) return null;
      const style = getComputedStyle(part);
      return {
        background: style.getPropertyValue("--vscode-editor-background").trim() || style.backgroundColor,
        foreground: style.getPropertyValue("--vscode-foreground").trim(),
      };
    })(),
  };
}

export async function resizeHost(slot: string, _size: { width?: number; height?: number }) {
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  await new Promise((resolve) => setTimeout(resolve, 150));
  return measureSlot(slot);
}

export async function keybindingReport() {
  const defaults = KeybindingsRegistry.getDefaultKeybindings() as IKeybindingItem[];
  const byTuple = new Map<string, { command: string | null; when: string; chord: string }[]>();
  for (const item of defaults) {
    const tuple = vsCodeTuple(item);
    if (!tuple || !item.command) continue;
    const key = tuple;
    const bucket = byTuple.get(key) ?? [];
    bucket.push({ command: item.command, when: item.when?.serialize() ?? "(always)", chord: vsCodeChordText(item) });
    byTuple.set(key, bucket);
  }

  const lc = DEFAULT_KEYBINDINGS.map((binding) => ({
    key: binding.key,
    normalized: normalizeChord(binding.key),
    command: binding.command,
    when: binding.when ?? "(always)",
    native: binding.native === true,
    inTerminal: binding.inTerminal === true,
  }));

  const rows = lc.map((binding) => {
    const tuple = LC_TUPLE(binding.key);
    const vscode = byTuple.get(tuple) ?? [];
    return { ...binding, collisions: vscode };
  });

  // Highlight the chords named in the assignment/design, even if LC does not bind them.
  const spotlight = ["cmd+k", "ctrl+cmd+1", "ctrl+cmd+2", "cmd+l", "cmd+p", "cmd+w", "cmd+t", "cmd+b", "cmd+j", "shift+cmd+f", "f6", "cmd+,", "cmd+escape"].map(
    (chord) => {
      const tuple = LC_TUPLE(chord);
      const lcBinding = rows.find((row) => LC_TUPLE(row.key) === tuple);
      return {
        chord,
        tuple,
        lc: lcBinding ? { command: lcBinding.command, native: lcBinding.native, when: lcBinding.when } : null,
        vscode: byTuple.get(tuple) ?? [],
      };
    },
  );

  const dispatch = await dispatchSpotlightChords(spotlight.map((item) => item.chord));

  // VS Code's command prefix: defaults whose first chord is ⌘K, which a native menu owning bare ⌘K
  // would make unreachable. Collected from the live registry, not from a hand-written list.
  const kPrefix = defaults
    .filter((item) => {
      const first = item.keybinding?.chords[0];
      return item.keybinding != null && item.keybinding.chords.length > 1 && first != null && "keyCode" in first && chordText(first) === "cmd+k";
    })
    .map((item) => ({ command: item.command, chords: vsCodeChordText(item), when: item.when?.serialize() ?? "(always)" }));

  return {
    vscodeBindings: defaults.length,
    vscodeSingleChordBindings: Array.from(byTuple.values()).reduce((sum, bucket) => sum + bucket.length, 0),
    lcBindings: lc.length,
    collisions: rows.filter((row) => row.collisions.length > 0),
    spotlight,
    kPrefix,
    dispatch,
  };
}

async function dispatchSpotlightChords(chords: string[]): Promise<Record<string, unknown>> {
  // Synthetic key events go through the same DOM listener VS Code installs; they are not AppKit input.
  const commandService = (await getService(ICommandService)) as unknown as {
    onWillExecuteCommand: (listener: (event: { commandId: string }) => void) => { dispose(): void };
  };
  const executed: string[] = [];
  const sub = commandService.onWillExecuteCommand((event) => executed.push(event.commandId));
  const results: Record<string, unknown>[] = [];
  const activeBefore = document.activeElement?.tagName ?? null;
  const editorInput = document.querySelector<HTMLTextAreaElement>(".monaco-editor textarea");
  editorInput?.focus();
  try {
    for (const chord of chords) {
      const parts = chord.split("+");
      const key = parts.pop() ?? "";
      const mods = new Set(parts);
      const keyField = key === "comma" ? "," : key === "escape" ? "Escape" : key;
      const code = key.length === 1 ? (`Key${key.toUpperCase()}` as string) : key === "comma" ? "Comma" : /^F\d+$/.test(key) ? key : key;
      const target = document.activeElement ?? document.body;
      executed.length = 0;
      const event = new KeyboardEvent("keydown", {
        key: keyField,
        code,
        metaKey: mods.has("cmd") || mods.has("mod"),
        ctrlKey: mods.has("ctrl"),
        altKey: mods.has("alt"),
        shiftKey: mods.has("shift"),
        bubbles: true,
        cancelable: true,
        composed: true,
      });
      target.dispatchEvent(event);
      await new Promise((resolve) => setTimeout(resolve, 350));
      results.push({ chord, defaultPrevented: event.defaultPrevented, commands: executed.slice() });
    }
  } finally {
    sub.dispose();
  }
  return { activeBefore, results };
}

export async function memorySnapshot(label: string) {
  const app = bridgeApp();
  const samples = app?.ProbeWebContentStats ? await app.ProbeWebContentStats().catch((error: unknown) => ({ error: String(error) })) : null;
  return { label, wallClock: Date.now(), performanceNow: performance.now(), goStats: samples };
}
