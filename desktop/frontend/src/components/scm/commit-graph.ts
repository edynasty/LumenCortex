import type { GitHistory } from "../../types";

type Node = { lane: number; color: number };
type Edge = { child: number; parent: number; lane: number; color: number };

/** The log is topological, child first. Each live lane waits for one particular parent hash.
 * The first parent continues its child's line; extra parents fork, and shared parents join.
 * A parent outside the bounded window ends with a short tail instead of an invented connection.
 */
export function commitGraph(commits: GitHistory["commits"]) {
  const index = new Map(commits.map(({ hash }, row) => [hash, row]));
  const nodes: Node[] = [];
  const edges: Edge[] = [];
  const occupied = new Set<number>();
  let nextColor = 0;
  let lanes = 1;

  function allocate(inherit?: Node): Node {
    let lane = inherit?.lane ?? 0;
    while (occupied.has(lane)) lane++;
    occupied.add(lane);
    lanes = Math.max(lanes, lane + 1);
    return { lane, color: inherit?.color ?? nextColor++ % 6 };
  }

  commits.forEach(({ parents }, child) => {
    const node = nodes[child] ??= allocate();
    occupied.delete(node.lane);
    for (const [position, hash] of parents.entries()) {
      const parent = index.get(hash);
      if (parent === undefined || parent <= child) {
        edges.push({ child, parent: -1, ...node });
        continue;
      }
      const target = nodes[parent] ??= allocate(position === 0 ? node : undefined);
      edges.push({ child, parent, ...target });
    }
  });
  return { lanes, nodes, edges };
}
