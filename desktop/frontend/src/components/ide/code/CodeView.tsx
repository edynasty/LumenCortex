/*
 * The read-only VS Code editor of one editor group (docs/desktop-2.0/module-3-ide/DESIGN.md §2.5). One
 * editor widget per group lives as long as the group shows file editors; switching tabs swaps its model
 * and view state, as VS Code does, so nothing is rebuilt and the pane never goes blank. The engine
 * loads the first time any file opens; until then, and while a file is read, skeleton lines cover the
 * pane. A new revision of the shown file replaces the text and keeps the cursor, scroll and selection.
 */
import { useEffect, useRef, useState } from "react";
import type { WorkspaceFile } from "../../../types";
import { Button } from "../../primitives/Button";
import { Icon } from "../../primitives/Icon";
// Type-only: erased at build time, so the engine stays out of the first-screen bundle (C3).
import type * as EngineModule from "./engine";
import type { CodeEditor, DebugGutter, DebugMarks, ViewState } from "./engine";
import { setEditorCursor } from "../../../workbench/ide/editor-cursor-store";
import "./code.css";

type Engine = typeof EngineModule;

let loading: Promise<Engine> | null = null;

/** The engine, started once. A failed load is forgotten so the next attempt tries again. */
export function loadEngine(): Promise<Engine> {
  loading ??= import("./engine")
    .then(async (engine) => {
      await engine.startEngine();
      return engine;
    })
    .catch((err: unknown) => {
      loading = null;
      throw err;
    });
  return loading;
}

/**
 * Per editor id: where it was (cursor, scroll, folds) and the last line it was asked to show, so a
 * tab shown again comes back as it was and an old search hit is not shown again. Bounded.
 */
const VIEW_MAX = 64;
const views = new Map<string, { state?: ViewState; line?: number }>();
function rememberView(key: string, entry: { state?: ViewState; line?: number }) {
  views.delete(key);
  views.set(key, entry);
  if (views.size > VIEW_MAX) views.delete(views.keys().next().value as string);
}

const editors = new WeakMap<HTMLElement, CodeEditor>();
/** Per editor widget: the file and revision its model holds, for a quote of its selection. */
const showing = new WeakMap<HTMLElement, { path: string; revision: string }>();

/** The code editor under root, when it shows a file. */
function codeIn(root: Element): CodeEditor | null {
  const host = root.querySelector<HTMLElement>(".code-view-host[data-ready]");
  const editor = host ? editors.get(host) : undefined;
  return editor?.getModel() ? editor : null;
}

/** Moves the keyboard into the code editor under root, if one is showing a file. */
export function focusCodeIn(root: Element): boolean {
  const editor = codeIn(root);
  if (!editor) return false;
  editor.focus();
  return true;
}

/** The cursor's 1-based line in the code editor under root (F9's line), or 0. */
export function cursorLineIn(root: Element): number {
  return codeIn(root)?.getPosition()?.lineNumber ?? 0;
}

/**
 * The selection in the code editor under root: its file, the revision the editor read, the 1-based
 * lines and the text; null when nothing is selected. A selection that ends at the start of a line
 * does not take that line, as in VS Code.
 */
export function selectionIn(root: Element): { path: string; revision: string; startLine: number; endLine: number; text: string } | null {
  const host = root.querySelector<HTMLElement>(".code-view-host[data-ready]");
  const editor = host ? editors.get(host) : undefined;
  const model = editor?.getModel();
  const file = host ? showing.get(host) : undefined;
  const selection = editor?.getSelection();
  if (!model || !file || !selection || selection.isEmpty()) return null;
  const endLine = selection.endColumn === 1 && selection.endLineNumber > selection.startLineNumber
    ? selection.endLineNumber - 1
    : selection.endLineNumber;
  const text = model.getValueInRange({
    startLineNumber: selection.startLineNumber,
    startColumn: selection.startColumn,
    endLineNumber: endLine,
    endColumn: endLine === selection.endLineNumber ? selection.endColumn : model.getLineMaxColumn(endLine),
  });
  return { path: file.path, revision: file.revision, startLine: selection.startLineNumber, endLine, text };
}

/** What the debugger shows in this file (module-4-debug DESIGN §3.9–§3.10) and the gutter's click. */
export type CodeDebug = {
  marks: DebugMarks;
  onToggle: (line: number) => void;
  /** A paused line to bring into view, once per key (a new stop or another frame picked). */
  reveal?: { key: string; line: number };
};

const NO_MARKS: DebugMarks = { breakpoints: [], frames: [] };

type Props = {
  /** Which checkout the file is in (project and checkout identity): models never cross checkouts. */
  scope: string;
  /** null while the file is read: skeleton lines cover the editor. */
  file: WorkspaceFile | null;
  /** A line to show, from a search result; shown once per editor and line. */
  line?: number;
  /** The editor's id: where it was is remembered under it. */
  viewKey: string;
  labels: { ariaLabel: string; readOnlyMessage: string; loading: string; failed: string; retry: string };
  debug?: CodeDebug;
};

type Shown = { id: string; scope: string; path: string; viewKey: string };
type Mounted = { engine: Engine; editor: CodeEditor; gutter: DebugGutter; shown: Shown | null };

export function CodeView({ scope, file, line, viewKey, labels, debug }: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const mounted = useRef<Mounted | null>(null);
  const [ready, setReady] = useState(false);
  const [failure, setFailure] = useState("");
  const [attempt, setAttempt] = useState(0);
  const copy = useRef(labels);
  copy.current = labels;
  const toggle = useRef(debug?.onToggle);
  toggle.current = debug?.onToggle;
  const revealed = useRef("");

  // The widget, for as long as this group shows file editors.
  useEffect(() => {
    let disposed = false;
    setFailure("");
    loadEngine().then(
      (engine) => {
        const host = hostRef.current;
        if (disposed || !host) return;
        const editor = engine.createEditor(host, { ariaLabel: copy.current.ariaLabel, readOnlyMessage: copy.current.readOnlyMessage });
        const gutter = engine.debugGutter(editor, (at) => toggle.current?.(at));
        editors.set(host, editor);
        mounted.current = { engine, editor, gutter, shown: null };
        setReady(true);
      },
      (err: unknown) => {
        if (!disposed) setFailure(err instanceof Error ? err.message : String(err));
      },
    );
    return () => {
      disposed = true;
      const current = mounted.current;
      mounted.current = null;
      if (!current) return;
      leave(current);
      current.gutter.dispose();
      current.editor.dispose();
    };
  }, [attempt]);

  // What the widget shows: another editor's file, a new revision, or nothing while a file is read.
  const shownId = file ? `${scope}\n${file.path}\n${viewKey}` : "";
  useEffect(() => {
    const current = mounted.current;
    if (!ready || !current) return;
    const { engine, editor } = current;
    const host = hostRef.current;
    if (host) {
      if (file) showing.set(host, { path: file.path, revision: file.revision });
      else showing.delete(host);
    }
    if (current.shown?.id !== shownId) {
      leave(current);
      if (!file) {
        editor.setModel(null);
        return;
      }
      current.shown = { id: shownId, scope, path: file.path, viewKey };
      editor.setModel(engine.acquireModel(scope, file.path, file.revision, file.content));
      editor.updateOptions({ ariaLabel: copy.current.ariaLabel });
      const saved = views.get(viewKey)?.state;
      if (saved) editor.restoreViewState(saved);
    } else if (file) {
      const state = editor.saveViewState();
      if (engine.updateModel(scope, file.path, file.revision, file.content) && state) editor.restoreViewState(state);
    }
    if (file && line && views.get(viewKey)?.line !== line) {
      engine.revealLine(editor, line);
      rememberView(viewKey, { ...views.get(viewKey), line });
    }
  }, [ready, scope, file, viewKey, line, shownId]);

  // The cursor, for the IDE status bar (DT-01e): written per group while this widget shows a file, at
  // most once a frame, and taken back when it shows none. After the model, so the restored position is
  // the first one written.
  useEffect(() => {
    const current = mounted.current;
    const groupId = hostRef.current?.closest<HTMLElement>("[data-ide-group]")?.dataset.ideGroup;
    if (!ready || !current || !shownId || !groupId) return;
    const { editor } = current;
    const write = () => {
      const position = editor.getPosition();
      setEditorCursor(groupId, position ? { line: position.lineNumber, column: position.column } : null);
    };
    let frame = 0;
    const moved = editor.onDidChangeCursorPosition(() => {
      if (!frame) frame = requestAnimationFrame(() => { frame = 0; write(); });
    });
    write();
    return () => {
      moved.dispose();
      cancelAnimationFrame(frame);
      setEditorCursor(groupId, null);
    };
  }, [ready, shownId]);

  // The debugger's marks, after the model: setting one clears the editor's decorations.
  const marks = debug?.marks ?? NO_MARKS;
  useEffect(() => {
    const current = mounted.current;
    if (!ready || !current) return;
    current.gutter.set(file ? marks : NO_MARKS);
  }, [ready, file, marks]);

  // A paused line comes into view once per stop or frame picked, without moving the cursor.
  const reveal = debug?.reveal;
  useEffect(() => {
    const current = mounted.current;
    if (!ready || !current || !file || !reveal || revealed.current === reveal.key) return;
    revealed.current = reveal.key;
    current.engine.revealIfHidden(current.editor, reveal.line);
  }, [ready, file, reveal]);

  const covered = !ready || !file;
  return (
    <div className="code-view">
      <div ref={hostRef} className="code-view-host" data-ready={ready ? "true" : undefined} aria-hidden={covered || undefined} />
      {failure ? (
        <div className="ide-blocked code-view-cover" role="alert">
          <Icon name="failed" size={20} className="ide-blocked-glyph" />
          <h3>{labels.failed}</h3>
          <p>{failure}</p>
          <div className="ide-blocked-actions">
            <Button size="sm" onClick={() => setAttempt((n) => n + 1)}>{labels.retry}</Button>
          </div>
        </div>
      ) : covered ? (
        <CodeSkeleton label={labels.loading} />
      ) : null}
    </div>
  );
}

/** The widget stops showing its file: where it was is remembered, the model is let go. */
function leave(current: Mounted) {
  const { shown, editor, engine } = current;
  if (!shown) return;
  const state = editor.saveViewState() ?? undefined;
  rememberView(shown.viewKey, { ...views.get(shown.viewKey), state });
  engine.releaseModel(shown.scope, shown.path);
  current.shown = null;
}

const SKELETON_WIDTHS = [38, 62, 0, 74, 55, 81, 46, 0, 68, 33, 59];

/** Grey lines where code will be, so the pane is never blank while the editor or a file loads. */
export function CodeSkeleton({ label }: { label: string }) {
  return (
    <div className="code-skeleton code-view-cover" role="status" aria-label={label}>
      {SKELETON_WIDTHS.map((width, i) => (
        width ? <span key={i} className="code-skeleton-line" style={{ width: `${width}%` }} /> : <span key={i} className="code-skeleton-gap" />
      ))}
    </div>
  );
}
