/*
 * The IDE workspace's editor groups (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-04): VS Code's model.
 * Each group has its own editors, active editor and most-recently-used order; one preview editor at
 * most per group; an emptied group closes unless it is the last one. Closed editors are remembered,
 * most recent last, so ⇧⌘T can bring them back.
 */
import { CHAT_MAX, CLOSED_MAX, sameRef, samePosition, type ChatState, type ClosedEditor, type Editor, type EditorGroup, type IdeAction, type IdeState, type IdeView, type Position, type ResourceRef } from "./types";

export const IDE_VIEWS: readonly IdeView[] = ["explorer", "search", "scm", "debug"];

/** No conversation tabs, a new conversation in front, the panel open (docs/desktop-2.0/module-3-ide/DESIGN.md §3.1). */
export function initialChat(): ChatState {
  return { sessions: [], active: "", open: true };
}

export function initialIde(): IdeState {
  return { view: "explorer", groups: [{ id: "g1", editors: [], activeEditorId: null, mru: [] }], activeGroupId: "g1", nextId: 2, closed: [], chat: initialChat() };
}

export function checkIdeInvariants(ide: IdeState): string[] {
  const errors: string[] = [];
  if (!IDE_VIEWS.includes(ide.view)) errors.push(`IDE-1: unknown view ${String(ide.view)}`);
  if (ide.groups.length === 0) errors.push("IDE-2: no editor group");
  const groupIds = ide.groups.map((group) => group.id);
  if (new Set(groupIds).size !== groupIds.length) errors.push("IDE-2: duplicate group id");
  if (!groupIds.includes(ide.activeGroupId)) errors.push("IDE-2: activeGroupId is not a group");
  if (ide.groups.length > 1 && ide.groups.some((group) => group.editors.length === 0)) errors.push("IDE-2: an empty group beside others");

  const editorIds = ide.groups.flatMap((group) => group.editors.map((editor) => editor.id));
  if (new Set(editorIds).size !== editorIds.length) errors.push("IDE-3: duplicate editor id");
  for (const group of ide.groups) {
    const ids = group.editors.map((editor) => editor.id);
    group.editors.forEach((editor, i) => {
      if (group.editors.slice(i + 1).some((other) => sameRef(other.ref, editor.ref))) {
        errors.push(`IDE-3: group ${group.id} shows ${editor.ref.kind}:${editor.ref.key} twice`);
      }
    });
    if (group.editors.filter((editor) => editor.preview).length > 1) errors.push(`IDE-4: group ${group.id} has two preview editors`);
    if (group.editors.length === 0 ? group.activeEditorId !== null : !ids.includes(group.activeEditorId ?? "")) {
      errors.push(`IDE-5: group ${group.id} active editor ${String(group.activeEditorId)}`);
    }
    const mru = new Set(group.mru);
    if (group.mru.length !== ids.length || mru.size !== ids.length || ids.some((id) => !mru.has(id))) {
      errors.push(`IDE-5: group ${group.id} mru is not a permutation of its editors`);
    }
  }
  for (const id of [...groupIds, ...editorIds]) {
    const match = /^[ge](\d+)$/.exec(id);
    if (!match) errors.push(`IDE-6: malformed id ${id}`);
    else if (Number(match[1]) >= ide.nextId) errors.push(`IDE-6: nextId ${ide.nextId} not above ${id}`);
  }
  if (ide.closed.length > CLOSED_MAX) errors.push(`IDE-7: closed has ${ide.closed.length} entries`);
  const { sessions, active } = ide.chat;
  if (sessions.length > CHAT_MAX) errors.push(`IDE-8: chat has ${sessions.length} conversations`);
  if (sessions.some((id) => id === "") || new Set(sessions).size !== sessions.length) errors.push("IDE-8: chat sessions are not distinct ids");
  if (active !== "" && !sessions.includes(active)) errors.push(`IDE-8: chat active ${active} is not open`);
  return errors;
}

export function activeGroup(ide: IdeState): EditorGroup {
  return ide.groups.find((group) => group.id === ide.activeGroupId) ?? ide.groups[0];
}

export function activeEditor(ide: IdeState): Editor | undefined {
  const group = activeGroup(ide);
  return group.editors.find((editor) => editor.id === group.activeEditorId);
}

export function reduceIde(ide: IdeState, action: IdeAction): IdeState {
  switch (action.type) {
    case "ideView":
      return IDE_VIEWS.includes(action.view) && action.view !== ide.view ? { ...ide, view: action.view } : ide;
    case "ideOpen":
      return open(ide, action.ref, action.preview === true, action.position, action.groupId);
    case "ideActivate":
      return activate(ide, action.editorId, action.commit !== false);
    case "ideKeep":
      return keep(ide, action.editorId);
    case "ideClose":
      return removeEditors(ide, (editor) => editor.id === action.editorId, true);
    case "ideReopen":
      return reopen(ide);
    case "ideDrop": {
      const next = removeEditors(ide, (editor) => action.match(editor.ref), false);
      const closed = next.closed.filter((entry) => !action.match(entry.ref));
      return closed.length === next.closed.length ? next : { ...next, closed };
    }
    case "chatOpen":
      return withChat(ide, chatOpen(ide.chat, action.sessionId));
    case "chatClose":
      return withChat(ide, chatRemove(ide.chat, (id) => id === action.sessionId));
    case "chatDrop":
      return withChat(ide, chatRemove(ide.chat, action.match));
    case "chatPanel":
      return withChat(ide, ide.chat.open === action.open ? ide.chat : { ...ide.chat, open: action.open });
  }
}

function withChat(ide: IdeState, chat: ChatState): IdeState {
  return chat === ide.chat ? ide : { ...ide, chat };
}

function chatOpen(chat: ChatState, sessionId: string): ChatState {
  if (sessionId === "" || chat.sessions.includes(sessionId)) {
    return chat.active === sessionId && chat.open ? chat : { ...chat, active: sessionId, open: true };
  }
  return { sessions: [...chat.sessions, sessionId].slice(-CHAT_MAX), active: sessionId, open: true };
}

/** The active conversation, when removed, hands over to its right neighbour, else its left, else a new conversation. */
function chatRemove(chat: ChatState, remove: (sessionId: string) => boolean): ChatState {
  const sessions = chat.sessions.filter((id) => !remove(id));
  if (sessions.length === chat.sessions.length) return chat;
  if (chat.active === "" || sessions.includes(chat.active)) return { ...chat, sessions };
  const at = chat.sessions.indexOf(chat.active);
  const right = chat.sessions.slice(at + 1).find((id) => sessions.includes(id));
  const left = chat.sessions.slice(0, at).reverse().find((id) => sessions.includes(id));
  return { ...chat, sessions, active: right ?? left ?? "" };
}

function groupOf(ide: IdeState, editorId: string): EditorGroup | undefined {
  return ide.groups.find((group) => group.editors.some((editor) => editor.id === editorId));
}

function replaceGroup(ide: IdeState, next: EditorGroup): IdeState {
  return { ...ide, groups: ide.groups.map((group) => (group.id === next.id ? next : group)) };
}

function focus(group: EditorGroup, editorId: string): EditorGroup {
  return { ...group, activeEditorId: editorId, mru: [editorId, ...group.mru.filter((id) => id !== editorId)] };
}

function open(ide: IdeState, ref: ResourceRef, preview: boolean, position: Position | undefined, groupId: string | undefined): IdeState {
  const group = groupId === undefined ? activeGroup(ide) : ide.groups.find((candidate) => candidate.id === groupId);
  if (!group) return ide;
  const existing = group.editors.find((editor) => sameRef(editor.ref, ref));
  if (existing) {
    // A permanent open makes a preview editor permanent; a new position is revealed.
    const stillPreview = existing.preview && preview;
    const reveal = position && !samePosition(position, existing.position) ? { ...position } : existing.position;
    const editors = stillPreview === existing.preview && reveal === existing.position
      ? group.editors
      : group.editors.map((editor) => (editor.id === existing.id ? { ...existing, preview: stillPreview, position: reveal } : editor));
    const focused = group.activeEditorId === existing.id && group.mru[0] === existing.id;
    if (editors === group.editors && focused && ide.activeGroupId === group.id) return ide;
    return { ...replaceGroup(ide, focus({ ...group, editors }, existing.id)), activeGroupId: group.id };
  }

  const editor: Editor = { id: `e${ide.nextId}`, ref: { ...ref }, preview, position: { ...(position ?? {}) } };
  const previewAt = preview ? group.editors.findIndex((candidate) => candidate.preview) : -1;
  let editors: Editor[];
  let mru = group.mru;
  if (previewAt !== -1) {
    // The new preview takes the old one's place.
    const replaced = group.editors[previewAt].id;
    editors = group.editors.map((candidate, i) => (i === previewAt ? editor : candidate));
    mru = mru.filter((id) => id !== replaced);
  } else {
    // New editors open to the right of the active one.
    const at = group.editors.findIndex((candidate) => candidate.id === group.activeEditorId) + 1;
    editors = [...group.editors.slice(0, at), editor, ...group.editors.slice(at)];
  }
  const next = focus({ ...group, editors, mru }, editor.id);
  return { ...replaceGroup(ide, next), activeGroupId: group.id, nextId: ide.nextId + 1 };
}

/** `commit: false` shows the editor without reordering the group's MRU (a Control+Tab cycle in progress). */
function activate(ide: IdeState, editorId: string, commit: boolean): IdeState {
  const group = groupOf(ide, editorId);
  if (!group) return ide;
  if (!commit) {
    if (group.activeEditorId === editorId && ide.activeGroupId === group.id) return ide;
    return { ...replaceGroup(ide, { ...group, activeEditorId: editorId }), activeGroupId: group.id };
  }
  if (group.activeEditorId === editorId && group.mru[0] === editorId && ide.activeGroupId === group.id) return ide;
  return { ...replaceGroup(ide, focus(group, editorId)), activeGroupId: group.id };
}

function keep(ide: IdeState, editorId: string): IdeState {
  const group = groupOf(ide, editorId);
  const editor = group?.editors.find((candidate) => candidate.id === editorId);
  if (!group || !editor?.preview) return ide;
  return replaceGroup(ide, { ...group, editors: group.editors.map((candidate) => (candidate.id === editorId ? { ...candidate, preview: false } : candidate)) });
}

/**
 * The one place editors leave. A group's active editor falls back to its most recently used survivor.
 * `record` remembers the removed editors for ideReopen.
 */
function removeEditors(ide: IdeState, remove: (editor: Editor) => boolean, record: boolean): IdeState {
  const removed: ClosedEditor[] = [];
  let changed = false;
  const groups: EditorGroup[] = [];
  for (const group of ide.groups) {
    const editors = group.editors.filter((editor) => {
      if (!remove(editor)) return true;
      removed.push({ ref: { ...editor.ref }, position: { ...editor.position } });
      return false;
    });
    if (editors.length === group.editors.length) {
      groups.push(group);
      continue;
    }
    changed = true;
    const kept = new Set(editors.map((editor) => editor.id));
    const mru = group.mru.filter((id) => kept.has(id));
    groups.push({ ...group, editors, mru, activeEditorId: group.activeEditorId && kept.has(group.activeEditorId) ? group.activeEditorId : mru[0] ?? null });
  }
  if (!changed) return ide;
  // An emptied group closes unless it is the only one; the active group then moves to its neighbour.
  const survivors = groups.length > 1 ? groups.filter((group) => group.editors.length > 0) : groups;
  const kept = survivors.length > 0 ? survivors : [{ ...groups[0], editors: [], activeEditorId: null, mru: [] }];
  let activeGroupId = ide.activeGroupId;
  if (!kept.some((group) => group.id === activeGroupId)) {
    const index = ide.groups.findIndex((group) => group.id === activeGroupId);
    const before = ide.groups.slice(0, index).reverse().find((group) => kept.some((survivor) => survivor.id === group.id));
    activeGroupId = before?.id ?? kept[0].id;
  }
  const closed = record ? [...ide.closed, ...removed].slice(-CLOSED_MAX) : ide.closed;
  return { ...ide, groups: kept, activeGroupId, closed };
}

/** Pops closed editors until one is not open anywhere, and opens that one; open duplicates are discarded. */
function reopen(ide: IdeState): IdeState {
  const closed = [...ide.closed];
  for (let entry = closed.pop(); entry !== undefined; entry = closed.pop()) {
    const { ref } = entry;
    if (ide.groups.some((group) => group.editors.some((editor) => sameRef(editor.ref, ref)))) continue;
    return open({ ...ide, closed }, ref, false, entry.position, undefined);
  }
  return ide.closed.length === 0 ? ide : { ...ide, closed };
}
