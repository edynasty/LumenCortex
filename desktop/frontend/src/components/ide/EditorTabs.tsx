/*
 * The IDE's editor tabs: one editor group's editors, in the row the Agents workspace gives its page bar
 * (36px, at the top of the content frame). VS Code's gestures: a click activates, a double-click keeps
 * a preview editor (its title is italic), a middle click closes. The keyboard matches the title-row
 * tabs: ←/→, Home and End move and activate, Delete closes, ⇧F10 opens the menu.
 */
import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { fileGlyph } from "../inspector/FilesPanel";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { copyText } from "../../lib/clipboard";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { Editor, EditorGroup } from "../../workbench/store/types";
import { baseName, editorPath, parseDiffKey } from "../../workbench/ide/resources";

export type EditorTitle = { title: string; detail: string; icon: IconName };

/** An editor's tab title, the dim detail after it, and its icon. */
export function editorTitle(editor: Editor, labels: AppCopy): EditorTitle {
  const { ref } = editor;
  if (ref.kind === "settings") return { title: labels.settings, detail: "", icon: "settings" };
  if (ref.kind === "diff") {
    const parsed = parseDiffKey(ref.key);
    const name = baseName(parsed?.path ?? ref.key);
    return {
      title: parsed?.scope === "staged" ? labels.ideDiffStaged(name) : labels.ideDiffWorktree(name),
      detail: dirOf(parsed?.path ?? ""),
      icon: "diff",
    };
  }
  const path = ref.key;
  return { title: baseName(path), detail: dirOf(path), icon: fileGlyph({ name: baseName(path), path, kind: "file" }) };
}

function dirOf(path: string): string {
  const at = path.lastIndexOf("/");
  return at === -1 ? "" : path.slice(0, at);
}

type Props = {
  group: EditorGroup;
  labels: AppCopy;
  /** Id of the element the tabs control (the content region). */
  panelId: string;
  /** Editors with unsaved edits (today Settings while it holds a draft): a dot in the close slot. */
  unsaved: ReadonlySet<string>;
  onActivate: (editorId: string) => void;
  onClose: (editorId: string) => void;
  onKeep: (editorId: string) => void;
  /** Reveals a path of the checkout the editors belong to in the Finder. */
  onReveal: (path: string) => Promise<void>;
  /** Shown at the row's right end, outside the scrolling tabs (the debug toolbar, DESIGN §3.11). */
  trailing?: ReactNode;
};

export function EditorTabs({ group, labels, panelId, unsaved, onActivate, onClose, onKeep, onReveal, trailing }: Props) {
  const listRef = useRef<HTMLDivElement>(null);
  const [menu, setMenu] = useState<{ id: string; at: { x: number; y: number } } | null>(null);
  const focusActive = useRef(false);
  const { editors, activeEditorId } = group;

  // The active tab is always in view; after a keyboard move it also takes focus.
  useEffect(() => {
    const active = listRef.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
    active?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    if (focusActive.current) {
      focusActive.current = false;
      active?.focus();
    }
  }, [activeEditorId, editors.length]);

  const moveTo = (editor: Editor | undefined) => {
    if (!editor) return;
    focusActive.current = true;
    onActivate(editor.id);
  };

  const closeOthers = (keep: string) => editors.forEach((editor) => editor.id !== keep && onClose(editor.id));

  const menuItems = (editor: Editor): ContextMenuItem[] => {
    const path = editorPath(editor.ref);
    const items: ContextMenuItem[] = [
      { id: "close", label: labels.close, icon: "close", run: () => onClose(editor.id) },
      { id: "close-others", label: labels.ideCloseOthers, disabled: editors.length < 2, run: () => closeOthers(editor.id) },
      { id: "close-all", label: labels.ideCloseAll, run: () => editors.forEach((item) => onClose(item.id)) },
    ];
    if (editor.preview) items.push({ kind: "separator" }, { id: "keep", label: labels.ideKeepOpen, icon: "pin", run: () => onKeep(editor.id) });
    if (path) {
      items.push(
        { kind: "separator" },
        { id: "copy", label: labels.filesCopyPath, icon: "copy", run: () => void copyText(path) },
        { id: "reveal", label: labels.filesReveal, icon: "reveal", run: () => void onReveal(path).catch(() => undefined) },
      );
    }
    return items;
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>, index: number, editor: Editor) => {
    if ((event.shiftKey && event.key === "F10") || event.key === "ContextMenu") {
      event.preventDefault();
      const rect = event.currentTarget.getBoundingClientRect();
      setMenu({ id: editor.id, at: { x: rect.left, y: rect.bottom } });
      return;
    }
    switch (event.key) {
      case "ArrowLeft":
      case "ArrowRight":
        event.preventDefault();
        moveTo(editors[index + (event.key === "ArrowRight" ? 1 : -1)]);
        break;
      case "Home":
        event.preventDefault();
        moveTo(editors[0]);
        break;
      case "End":
        event.preventDefault();
        moveTo(editors[editors.length - 1]);
        break;
      case "Delete":
        event.preventDefault();
        focusActive.current = true;
        onClose(editor.id);
        break;
    }
  };

  const menuEditor = editors.find((editor) => editor.id === menu?.id);
  if (editors.length === 0) return null;
  return (
    <div className="ide-tabs">
      <div
        ref={listRef}
        className="ide-tabs-list"
        role="tablist"
        aria-label={labels.ideEditorTabs}
        aria-orientation="horizontal"
        onWheel={(event) => {
          // A vertical wheel scrolls the row sideways, as in VS Code.
          const list = listRef.current;
          if (list && Math.abs(event.deltaY) > Math.abs(event.deltaX)) list.scrollLeft += event.deltaY;
        }}
      >
        {editors.map((editor, index) => {
          const active = editor.id === activeEditorId;
          const { title, detail, icon } = editorTitle(editor, labels);
          const path = editorPath(editor.ref);
          const dirty = unsaved.has(editor.id);
          const tooltip = path ?? title;
          return (
            <div
              key={editor.id}
              id={`ide-tab-${editor.id}`}
              role="tab"
              aria-selected={active}
              aria-controls={panelId}
              aria-label={[title, detail, dirty ? labels.draftUnsaved : "", editor.preview ? labels.idePreviewShort : ""].filter(Boolean).join(", ")}
              tabIndex={active ? 0 : -1}
              // Hover turns the unsaved dot into the close glyph, so the tooltip still says it.
              title={[dirty ? `${tooltip} · ${labels.draftUnsaved}` : tooltip, editor.preview ? labels.idePreview : ""].filter(Boolean).join("\n")}
              className={`ide-tab${active ? " is-active" : ""}${editor.preview ? " is-preview" : ""}`}
              onClick={() => onActivate(editor.id)}
              onDoubleClick={() => onKeep(editor.id)}
              onMouseDown={(event) => {
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1) return;
                event.preventDefault();
                onClose(editor.id);
              }}
              onContextMenu={(event) => {
                event.preventDefault();
                setMenu({ id: editor.id, at: { x: event.clientX, y: event.clientY } });
              }}
              onKeyDown={(event) => onKeyDown(event, index, editor)}
            >
              <Icon name={icon} size={14} className="ide-tab-icon" />
              <span className="ide-tab-title">{title}</span>
              <span
                className={`ide-tab-close${dirty ? " is-unsaved" : ""}`}
                aria-hidden="true"
                onClick={(event) => {
                  event.stopPropagation();
                  onClose(editor.id);
                }}
              >
                {dirty && <span className="draft-mark" />}
                <Icon name="close" size={12} />
              </span>
            </div>
          );
        })}
      </div>
      {trailing}
      <ContextMenu
        open={menuEditor !== undefined}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={menuEditor ? editorTitle(menuEditor, labels).title : ""}
        items={menuEditor ? menuItems(menuEditor) : []}
        onClose={() => setMenu(null)}
      />
    </div>
  );
}
