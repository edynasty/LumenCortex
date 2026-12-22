/*
 * The IDE's code editor engine (docs/desktop-2.0/module-3-ide/DESIGN.md §2.5, LC-D16): VS Code's text
 * editor through @codingame/monaco-vscode-api, with VS Code's TextMate grammars and default themes.
 * This is the only production module that imports monaco-editor or @codingame/*; CodeView loads it
 * with import() the first time a file opens, so the Agents workspace never downloads it (C3).
 *
 * What it does not run: an extension host, a language server, a file system provider. The editor
 * shows text the page read through Core (CORE-REQ-02); LC's store owns which editors are open.
 */
import "@codingame/monaco-vscode-cpp-default-extension";
import "@codingame/monaco-vscode-css-default-extension";
import "@codingame/monaco-vscode-diff-default-extension";
import "@codingame/monaco-vscode-docker-default-extension";
import "@codingame/monaco-vscode-go-default-extension";
import "@codingame/monaco-vscode-html-default-extension";
import "@codingame/monaco-vscode-ini-default-extension";
import "@codingame/monaco-vscode-java-default-extension";
import "@codingame/monaco-vscode-javascript-default-extension";
import "@codingame/monaco-vscode-json-default-extension";
import "@codingame/monaco-vscode-make-default-extension";
import "@codingame/monaco-vscode-markdown-basics-default-extension";
import "@codingame/monaco-vscode-python-default-extension";
import "@codingame/monaco-vscode-rust-default-extension";
import "@codingame/monaco-vscode-shellscript-default-extension";
import "@codingame/monaco-vscode-sql-default-extension";
import "@codingame/monaco-vscode-swift-default-extension";
import "@codingame/monaco-vscode-typescript-basics-default-extension";
import "@codingame/monaco-vscode-xml-default-extension";
import "@codingame/monaco-vscode-yaml-default-extension";

import * as monaco from "monaco-editor";
import { getService, IConfigurationService, initialize, IWorkbenchThemeService } from "@codingame/monaco-vscode-api";
import { Color } from "@codingame/monaco-vscode-api/vscode/vs/base/common/color";
import getExtensionServiceOverride from "@codingame/monaco-vscode-extensions-service-override";
import getLanguagesServiceOverride from "@codingame/monaco-vscode-languages-service-override";
import getTextmateServiceOverride, { ITextMateTokenizationService } from "@codingame/monaco-vscode-textmate-service-override";
import getThemeServiceOverride from "@codingame/monaco-vscode-theme-service-override";
import "@codingame/monaco-vscode-theme-defaults-default-extension";
import EditorWorker from "monaco-editor/esm/vs/editor/editor.worker.js?worker";
import TextMateWorker from "@codingame/monaco-vscode-textmate-service-override/worker?worker";

export type CodeEditor = monaco.editor.IStandaloneCodeEditor;
export type ViewState = monaco.editor.ICodeEditorViewState;

/*
 * VS Code's colours for the parts an editor shows, from LC's tokens, so the editor sits in the pane
 * like the rest of the IDE. Syntax colours stay VS Code's Default Dark / Light Modern: they are what a
 * VS Code user reads code in, and LC's own five syntax tokens cannot express a TextMate theme.
 */
const TOKEN_COLORS: Record<string, string> = {
  foreground: "--fg",
  focusBorder: "--focus-ring",
  "editor.background": "--surface-content-solid",
  "editor.foreground": "--fg",
  "editorGutter.background": "--surface-content-solid",
  "editorLineNumber.foreground": "--fg-4",
  "editorLineNumber.activeForeground": "--fg-2",
  "editorCursor.foreground": "--accent",
  "editor.selectionBackground": "--state-selected-strong",
  "editor.inactiveSelectionBackground": "--state-selected",
  "editor.lineHighlightBackground": "--state-hover",
  "editor.findMatchHighlightBackground": "--warn-soft",
  "editorIndentGuide.background1": "--line",
  "editorIndentGuide.activeBackground1": "--line-strong",
  "editorWhitespace.foreground": "--line-strong",
  "editorStickyScroll.background": "--surface-content-solid",
  "editorStickyScrollHover.background": "--state-hover",
  "editorWidget.background": "--surface-float-solid",
  "editorWidget.foreground": "--fg",
  "editorWidget.border": "--line-strong",
  "editorHoverWidget.background": "--surface-float-solid",
  "editorHoverWidget.border": "--line-strong",
  "input.background": "--surface-control",
  "input.foreground": "--fg",
  "input.border": "--line",
  "inputOption.activeBorder": "--accent",
  "inputOption.activeBackground": "--accent-soft",
  "scrollbarSlider.background": "--state-pressed",
  "scrollbarSlider.hoverBackground": "--state-selected",
  "scrollbarSlider.activeBackground": "--state-selected-strong",
  "scrollbar.shadow": "--line",
  "widget.shadow": "--line-strong",
  "editorError.foreground": "--bad",
  "editorWarning.foreground": "--warn",
};

const colorProbe = document.createElement("span");
colorProbe.hidden = true;

/** A token's computed colour as a VS Code Color (the theme service calls methods on it). */
function tokenColor(name: string): Color | null {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  if (!value || value.includes("gradient(")) return null;
  if (!colorProbe.isConnected) document.body.append(colorProbe);
  colorProbe.style.color = "";
  colorProbe.style.color = value;
  return Color.Format.CSS.parse(getComputedStyle(colorProbe).color) ?? null;
}

function colorsFromTokens(): Record<string, Color> {
  const colors: Record<string, Color> = {};
  for (const [id, token] of Object.entries(TOKEN_COLORS)) {
    const value = tokenColor(token);
    if (value) colors[id] = value;
  }
  return colors;
}

type ThemeService = {
  registerColorThemeOverlay(getColors: () => Record<string, Color>): { dispose(): void };
};
type ConfigurationService = {
  updateValue(key: string, value: unknown): Promise<void>;
};

let started: Promise<void> | null = null;

/** Starts VS Code's services once, then follows LC's theme. Every editor waits for it. */
export function startEngine(): Promise<void> {
  started ??= start();
  return started;
}

async function start(): Promise<void> {
  window.MonacoEnvironment = {
    getWorker(_moduleId: string, label: string) {
      if (label === "TextMateWorker") return new TextMateWorker();
      if (label === "editorWorkerService") return new EditorWorker();
      // No language worker and no extension host run here (DESIGN §2.2, C6).
      throw new Error(`the IDE editor has no worker for ${label}`);
    },
  };
  await initialize({
    // The bundled grammar and theme extensions are read by VS Code's extension service; without it
    // they never register (the default is a null service). It runs no extension host (C6).
    ...getExtensionServiceOverride({ enableWorkerExtensionHost: false }),
    ...getTextmateServiceOverride(),
    ...getThemeServiceOverride(),
    ...getLanguagesServiceOverride(),
  });
  // VS Code makes the TextMate service in a workbench contribution at the BlockRestore phase, which a
  // lone editor never reaches; made here, it registers every grammar before the first model exists.
  await getService(ITextMateTokenizationService);

  // VS Code applies the theme named by workbench.colorTheme once its extensions are registered and
  // again whenever its theme registry changes, so the theme is chosen through that setting (held in
  // memory, never persisted). The overlay is computed each time a theme applies, from LC's tokens of
  // that moment.
  const themes = (await getService(IWorkbenchThemeService)) as unknown as ThemeService;
  const configuration = (await getService(IConfigurationService)) as unknown as ConfigurationService;
  themes.registerColorThemeOverlay(colorsFromTokens);
  const follow = () => configuration.updateValue("workbench.colorTheme", document.documentElement.dataset.theme === "light" ? "Light Modern" : "Dark Modern");
  await follow();
  new MutationObserver(() => void follow()).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
}

export type EditorOptions = {
  ariaLabel: string;
  readOnlyMessage: string;
};

function monoFont(): string {
  return getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim() || "ui-monospace, Menlo, monospace";
}

/** One read-only editor in host; the caller gives it a model and disposes it. */
export function createEditor(host: HTMLElement, options: EditorOptions): CodeEditor {
  return monaco.editor.create(host, {
    model: null,
    readOnly: true,
    readOnlyMessage: { value: options.readOnlyMessage },
    ariaLabel: options.ariaLabel,
    automaticLayout: true,
    fontFamily: monoFont(),
    fontSize: 12.5,
    lineHeight: 20,
    // Breakpoints and the debugger's current line (module-4-debug DESIGN §3.9–§3.10). Always on, so the
    // code never shifts sideways when a debug session starts.
    glyphMargin: true,
    minimap: { enabled: false },
    stickyScroll: { enabled: true },
    scrollBeyondLastLine: false,
    renderLineHighlight: "line",
    // A file only being read shows no current line until the keyboard is in it.
    renderLineHighlightOnlyWhenFocus: true,
    overviewRulerBorder: false,
    padding: { top: 8, bottom: 8 },
    smoothScrolling: true,
    cursorSmoothCaretAnimation: "off",
    fixedOverflowWidgets: true,
    contextmenu: true,
    // WKWebView has no EditContext, so the app types through the hidden textarea (IME composition
    // included). Chromium would use EditContext; off, the visual tests exercise the app's own path.
    editContext: false,
    // ⌘L belongs to LC (ask the Agent, DESIGN §2.4 C4); the page's capture listener takes it first.
  });
}

/*
 * Models, one per checkout file, so a tab shown again keeps its text without a reread flash. A model
 * no editor shows is kept until MODEL_MAX newer ones were used; a shown one is never dropped.
 */
const MODEL_MAX = 12;
const models = new Map<string, { model: monaco.editor.ITextModel; revision: string; shown: number }>();

function modelUri(scope: string, path: string): monaco.Uri {
  // The path keeps its extension, which picks the language; the query keeps checkouts apart.
  return monaco.Uri.from({ scheme: "lcx-checkout", path: `/${path}`, query: scope });
}

/** An editor starts showing a checkout file: its model, made or brought up to this revision. */
export function acquireModel(scope: string, path: string, revision: string, content: string): monaco.editor.ITextModel {
  const key = `${scope}\n${path}`;
  const entry = models.get(key) ?? { model: monaco.editor.createModel(content, undefined, modelUri(scope, path)), revision, shown: 0 };
  if (entry.revision !== revision) {
    entry.model.setValue(content);
    entry.revision = revision;
  }
  models.delete(key);
  models.set(key, entry);
  entry.shown += 1;
  for (const [other, candidate] of models) {
    if (models.size <= MODEL_MAX) break;
    if (candidate.shown > 0) continue;
    candidate.model.dispose();
    models.delete(other);
  }
  return entry.model;
}

/** A shown file has a new revision on disk; false when the model already holds it. */
export function updateModel(scope: string, path: string, revision: string, content: string): boolean {
  const entry = models.get(`${scope}\n${path}`);
  if (!entry || entry.revision === revision) return false;
  entry.model.setValue(content);
  entry.revision = revision;
  return true;
}

/** An editor stopped showing this file. */
export function releaseModel(scope: string, path: string): void {
  const entry = models.get(`${scope}\n${path}`);
  if (entry && entry.shown > 0) entry.shown -= 1;
}

/** Shows a 1-based line in the middle of the editor with the cursor at its start. */
export function revealLine(editor: CodeEditor, line: number): void {
  const model = editor.getModel();
  if (!model) return;
  const target = Math.min(Math.max(1, line), model.getLineCount());
  editor.setSelection({ startLineNumber: target, startColumn: 1, endLineNumber: target, endColumn: 1 });
  editor.revealLineInCenter(target, monaco.editor.ScrollType.Immediate);
}

/** A saved breakpoint as the gutter shows it (module-4-debug DESIGN §3.9). */
export type BreakpointMark = {
  line: number;
  /** "set": no session to verify it; "verified" / "unverified": the adapter's answer; "disabled": off. */
  state: "set" | "verified" | "unverified" | "disabled";
  /** Plain text for the gutter's hover; "" for none. */
  hover: string;
};
/** A paused frame's line (DESIGN §3.10): the stopped thread's top frame, or another frame picked. */
export type FrameMark = { line: number; kind: "top" | "selected" };
export type DebugMarks = { breakpoints: readonly BreakpointMark[]; frames: readonly FrameMark[] };
export type DebugGutter = { set(marks: DebugMarks): void; dispose(): void };

const MARKDOWN_SPECIAL = /[\\`*_{}[\]()#+\-.!|<>~]/g;

/**
 * The debugger's marks in one editor's glyph margin, and its clicks: a left click on the margin asks
 * for a breakpoint on that line (added or removed by the caller); hovering a line without one shows a
 * faint dot, as VS Code does. One glyph per line carries both the breakpoint and the frame arrow, so
 * the two never stack as separate elements. The marks follow the model shown; setting a model clears
 * them (the collection is the editor's), so the caller sets them again after.
 */
export function debugGutter(editor: CodeEditor, onToggle: (line: number) => void): DebugGutter {
  const collection = editor.createDecorationsCollection();
  let marks: DebugMarks = { breakpoints: [], frames: [] };
  let hint = 0;

  const render = () => {
    const model = editor.getModel();
    if (!model) {
      collection.clear();
      return;
    }
    const last = model.getLineCount();
    const lines = new Map<number, { breakpoint?: BreakpointMark; frame?: FrameMark["kind"] }>();
    for (const breakpoint of marks.breakpoints) if (breakpoint.line <= last) lines.set(breakpoint.line, { breakpoint });
    for (const frame of marks.frames) {
      if (frame.line > last) continue;
      const entry = lines.get(frame.line) ?? {};
      if (entry.frame !== "top") entry.frame = frame.kind;
      lines.set(frame.line, entry);
    }
    const decorations: monaco.editor.IModelDeltaDecoration[] = [];
    for (const [line, { breakpoint, frame }] of lines) {
      const glyph = ["lc-glyph"];
      if (breakpoint) glyph.push("lc-bp", `is-${breakpoint.state}`);
      if (frame) glyph.push("lc-frame", `is-${frame}`);
      decorations.push({
        range: new monaco.Range(line, 1, line, 1),
        options: {
          glyphMarginClassName: glyph.join(" "),
          glyphMarginHoverMessage: breakpoint?.hover ? { value: breakpoint.hover.replace(MARKDOWN_SPECIAL, "\\$&") } : null,
          stickiness: monaco.editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges,
          ...(frame ? { isWholeLine: true, className: `lc-frame-line is-${frame}` } : {}),
        },
      });
    }
    if (hint && hint <= last && !lines.get(hint)?.breakpoint) {
      decorations.push({ range: new monaco.Range(hint, 1, hint, 1), options: { glyphMarginClassName: "lc-glyph lc-bp is-hint" } });
    }
    collection.set(decorations);
  };

  const inMargin = (event: monaco.editor.IEditorMouseEvent) =>
    event.target.type === monaco.editor.MouseTargetType.GUTTER_GLYPH_MARGIN ? event.target.position?.lineNumber ?? 0 : 0;
  const disposables = [
    editor.onMouseDown((event) => {
      const line = inMargin(event);
      // A Control-click is the Mac's secondary click: the context menu's, not a breakpoint's.
      if (!line || !event.event.leftButton || event.event.ctrlKey) return;
      event.event.preventDefault();
      hint = 0;
      onToggle(line);
    }),
    editor.onMouseMove((event) => {
      const line = inMargin(event);
      if (line === hint) return;
      hint = line;
      render();
    }),
    editor.onMouseLeave(() => {
      if (!hint) return;
      hint = 0;
      render();
    }),
    editor.onDidChangeModel(() => { hint = 0; }),
  ];

  return {
    set(next) {
      marks = next;
      render();
    },
    dispose() {
      disposables.forEach((disposable) => disposable.dispose());
      collection.clear();
    },
  };
}

/**
 * Scrolls a 1-based line into view only when it is outside it; the cursor stays where it is. The
 * scroll glides unless the system asks for reduced motion.
 */
export function revealIfHidden(editor: CodeEditor, line: number): void {
  const model = editor.getModel();
  if (!model) return;
  const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  editor.revealLineInCenterIfOutsideViewport(Math.min(Math.max(1, line), model.getLineCount()), still ? monaco.editor.ScrollType.Immediate : monaco.editor.ScrollType.Smooth);
}
