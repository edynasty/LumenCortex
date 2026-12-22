/*
 * What an IDE editor shows (store/types.ts ResourceRef: kind + key is the identity).
 *  - file: one workspace-relative path (forward slashes); the key is the path.
 *  - diff: one path's Git changes in the project checkout; the key is `${scope}:${path}`. A path's
 *    unstaged and staged changes are two editors, as in VS Code.
 *  - settings: the one Settings view (DESIGN_DECISIONS.md RC-KEEP-02); the key is "", the position's
 *    view is the pane. The same view is an Agents tab there; it shows in whichever workspace is in front.
 */
import type { Position, ResourceRef } from "../store/types";

/** Which side of a path's changes a diff editor shows (the same scopes as the review's DiffScope). */
export type DiffScope = "worktree" | "staged";

export const SETTINGS_REF: ResourceRef = { kind: "settings", key: "" };

export function fileRef(path: string): ResourceRef {
  return { kind: "file", key: path };
}

export function diffRef(path: string, scope: DiffScope): ResourceRef {
  return { kind: "diff", key: `${scope}:${path}` };
}

export function parseDiffKey(key: string): { scope: DiffScope; path: string } | null {
  const at = key.indexOf(":");
  const scope = key.slice(0, at);
  if (at < 1 || (scope !== "worktree" && scope !== "staged") || at === key.length - 1) return null;
  return { scope, path: key.slice(at + 1) };
}

/** A position that reveals a 1-based line; none for no line. */
export function linePosition(line?: number): Position | undefined {
  return line && line > 0 ? { anchor: `L${line}` } : undefined;
}

/** The 1-based line a position reveals, if it names one. */
export function positionLine(position: Position): number | undefined {
  const match = /^L(\d+)$/.exec(position.anchor ?? "");
  return match ? Number(match[1]) : undefined;
}

/** The path an editor is about, if it is about one. */
export function editorPath(ref: ResourceRef): string | null {
  if (ref.kind === "file") return ref.key || null;
  if (ref.kind === "diff") return parseDiffKey(ref.key)?.path ?? null;
  return null;
}

/** Whether the IDE can show this kind of editor; a saved editor of another kind is dropped on load. */
export function knownIdeRef(ref: ResourceRef): boolean {
  return ref.kind === "settings" ? ref.key === "" : editorPath(ref) !== null;
}

export function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, "");
  return trimmed.slice(trimmed.lastIndexOf("/") + 1);
}

/** The directories above a path, outermost first: "a/b/c.ts" → ["a", "a/b"]. */
export function ancestors(path: string): string[] {
  const parts = path.split("/").filter(Boolean);
  return parts.slice(0, -1).map((_, i) => parts.slice(0, i + 1).join("/"));
}
