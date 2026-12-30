import { phaseFolder, type PhaseFolder } from "../../lib/session-phase";
import type { SessionRowView } from "./session-row-view";
import { matchesQuery, PHASE_FOLDERS, sortEntries, type SessionEntry, type SessionsSort } from "./sessions-model";

/** In All, a child is not a top-level session. Keep the path to a search hit, never an archived
 * ancestor or a detached child. Other folders use the exact row set of the list and board. */
export function allTopics(entries: readonly SessionEntry[], query: string, sort: SessionsSort, locale: string) {
  const children = new Map<string, SessionEntry[]>();
  const reachable: SessionEntry[] = [];
  for (const entry of entries) {
    if (entry.archived) continue;
    if (!entry.parentId) reachable.push(entry);
    else {
      const siblings = children.get(entry.parentId);
      if (siblings) siblings.push(entry);
      else children.set(entry.parentId, [entry]);
    }
  }
  // Parent before child, independent of the order in which Core's pages arrived. Cycles have no root.
  for (const entry of reachable) {
    const nested = children.get(entry.session.id);
    if (nested) reachable.push(...nested);
  }
  if (!query.trim()) return { entries: sortEntries(reachable, sort, locale), count: reachable.length };
  const included = new Set<string>();
  let count = 0;
  for (let i = reachable.length - 1; i >= 0; i--) {
    const entry = reachable[i];
    if (matchesQuery(entry, query)) {
      count++;
      included.add(entry.session.id);
    }
    if (included.has(entry.session.id) && entry.parentId) included.add(entry.parentId);
  }
  return { entries: sortEntries(reachable.filter((entry) => included.has(entry.session.id)), sort, locale), count };
}

export const TOPIC_PAGE = 6;
const GAP = 38;
const PITCH = 78;
const PAD = 20;
const ROOT_WIDTH = 138;

export type Topic = {
  key: string;
  folder: PhaseFolder;
  parent?: Topic;
  row?: SessionRowView;
  more?: number;
  count: number;
  side: 1 | -1;
  x: number;
  y: number;
  width: number;
  path: string;
};

/** Coordinates are unscaled CSS pixels. Measure each subtree in leaf slots, then place parents
 * halfway down their children. Iterative passes handle long chains without recursive rendering. */
export function layoutTopics(rows: readonly SessionRowView[], nest: boolean, limits: ReadonlyMap<string, number>, twoSides: boolean) {
  const children = new Map<string, SessionRowView[]>();
  for (const row of rows) {
    const parent = nest && row.session.parentSessionId;
    const key = parent ? `session:${parent}` : `phase:${phaseFolder(row.phase)}`;
    const siblings = children.get(key);
    if (siblings) siblings.push(row);
    else children.set(key, [row]);
  }
  type Branch = Topic & { slots: number; cursor: number; parent?: Branch };
  const nodes: Branch[] = [];
  let left = 0;
  let right = 0;
  for (const folder of PHASE_FOLDERS) {
    const key = `phase:${folder}`;
    const count = children.get(key)?.length ?? 0;
    if (!count) continue;
    const side = twoSides && right > left ? -1 : 1;
    if (side === 1) right += Math.min(count, TOPIC_PAGE);
    else left += Math.min(count, TOPIC_PAGE);
    nodes.push({ key, folder, count, side, x: 0, y: 0, width: 142, path: "", slots: 0, cursor: 0 });
  }
  for (const parent of nodes) {
    const items = children.get(parent.key);
    if (!items) continue;
    const limit = limits.get(parent.key) ?? TOPIC_PAGE;
    if (limit === 0) continue;
    const add = (key: string, row?: SessionRowView, more?: number) => {
      nodes.push({ key, parent, row, more, folder: parent.folder, side: parent.side,
        count: children.get(key)?.length ?? 0, width: more ? 126 : 214,
        x: 0, y: 0, path: "", slots: 0, cursor: 0 });
    };
    for (let i = 0; i < Math.min(limit, items.length); i++) add(`session:${items[i].id}`, items[i]);
    if (items.length > limit) add(`more:${parent.key}`, undefined, Math.min(TOPIC_PAGE, items.length - limit));
  }
  left = right = 0;
  for (let i = nodes.length - 1; i >= 0; i--) {
    const node = nodes[i];
    node.slots ||= 1;
    if (node.parent) node.parent.slots += node.slots;
    else if (node.side === 1) right += node.slots;
    else left += node.slots;
  }
  const total = Math.max(left, right);
  const height = total * PITCH + 2 * PAD;
  const cursors = { left: (total - left) / 2, right: (total - right) / 2 };
  let min = -ROOT_WIDTH / 2;
  let max = ROOT_WIDTH / 2;
  for (const node of nodes) {
    const { parent, side } = node;
    const half = side === 1 ? "right" : "left";
    node.cursor = parent ? parent.cursor : cursors[half];
    if (parent) parent.cursor += node.slots;
    else cursors[half] += node.slots;
    node.y = PAD + (node.cursor + node.slots / 2) * PITCH;
    node.x = (parent?.x ?? 0) + side * (((parent?.width ?? ROOT_WIDTH) + node.width) / 2 + GAP);
    min = Math.min(min, node.x - node.width / 2);
    max = Math.max(max, node.x + node.width / 2);
  }
  const root = { x: PAD - min, y: height / 2, width: ROOT_WIDTH };
  for (const node of nodes) {
    node.x += root.x;
    const start = node.parent ?? root;
    const x = start.x + node.side * start.width / 2;
    const end = node.x - node.side * node.width / 2;
    const mid = (x + end) / 2;
    node.path = `M${x} ${start.y} C${mid} ${start.y}, ${mid} ${node.y}, ${end} ${node.y}`;
  }
  return { root, nodes: nodes as Topic[], width: max - min + 2 * PAD, height };
}
