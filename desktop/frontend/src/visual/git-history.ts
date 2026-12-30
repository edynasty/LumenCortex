import type { GitCommitDetail, GitHistory } from "../types";

// A diamond with a nested merge. The project and demo worktree heads match fixture-data.
const rows: [string, number[], string, string, string, string[]][] = [
  ["98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b", [1], "Split provider settings controller", "Alex Chen", "Separate model selection from credential setup.", ["M frontend/src/components/provider/ProviderSettingsPanel.tsx"]],
  ["71c0e3d2a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4", [2], "Add scope merge tests", "Alex Chen", "Cover project and user preferences.", ["A internal/backend/provider_config_test.go"]],
  ["0f6c33a", [3, 4], "Merge workspace navigation", "Mina Park", "Keep the selected thread visible when the sidebar is collapsed.", ["M frontend/src/components/sidebar/Sidebar.tsx", "A frontend/src/components/sidebar/ProjectTree.tsx", "M frontend/src/styles/tokens.css", "D frontend/src/components/sidebar/FolderList.tsx"]],
  ["257cb19", [8], "Document the project layout", "Leo Lin", "Clarify workspace ownership.", ["M docs/architecture.md"]],
  ["768e9a2", [5, 6], "Merge keyboard navigation", "Alex Chen", "Focus the active row after the drawer closes.", ["M frontend/src/workbench/commands/keymap.ts"]],
  ["57bb178", [7], "Align project tree actions", "Mina Park", "", ["M frontend/src/components/sidebar/sidebar.css"]],
  ["ab93b81", [7], "Support Home and End in the tree", "Jo Taylor", "", ["A frontend/src/workbench/commands/keymap.ts"]],
  ["d17893a", [8], "Remember the selected thread", "Alex Chen", "", ["M frontend/src/components/sidebar/Sidebar.tsx"]],
  ["cb51780", [9], "Use consistent focus rings", "Mina Park", "", ["M frontend/src/styles/base.css"]],
  ["19dfcbe", [10, 11], "Merge terminal search", "Leo Lin", "", ["M frontend/src/components/terminal/TerminalView.tsx"]],
  ["f89b7ef", [12], "Refresh the command list", "Jo Taylor", "", ["M docs/commands.md"]],
  ["97d1014", [12], "Find matching lines in the terminal", "Alex Chen", "", ["A frontend/src/components/terminal/TerminalTools.tsx"]],
  ["61723aa", [13], "Persist panel height", "Mina Park", "", ["M frontend/src/App.tsx"]],
  ["3127baf", [14], "Restore workspace layout", "Jo Taylor", "", ["M frontend/src/styles/base.css"]],
  ["73bf51a", [], "Create desktop shell", "Alex Chen", "", ["A frontend/src/App.tsx", "A frontend/src/styles/base.css"]],
];
const hashes = rows.map(([prefix]) => prefix.padEnd(40, "0"));
const heads: [string, number, boolean][] = [
  ["main", 2, false], ["lumencortex/demo", 0, false], ["feature/navigation", 4, false], ["fix/focus", 6, false],
  ["origin/main", 2, true], ["origin/feature/navigation", 4, true], ["origin/terminal", 11, true],
];

export async function gitHistory(sessionId: string, ref: string, limit: number): Promise<GitHistory> {
  const current = sessionId ? "lumencortex/demo" : "main";
  const branches = heads.map(([name, row, remote]) => ({ name, hash: hashes[row], remote, current: name === current }));
  const chosen = heads.find(([name, , remote]) => ref ? `refs/${remote ? "remotes" : "heads"}/${name}` === ref : name === current);
  if (!chosen) throw new Error("Unknown branch");
  const reachable = new Set([chosen[1]]);
  const commits: GitHistory["commits"] = [];
  for (const [row, [, parents, subject, author]] of rows.entries()) {
    if (!reachable.has(row)) continue;
    if (commits.length >= limit) return { branches, commits, truncated: true };
    for (const parent of parents) reachable.add(parent);
    commits.push({ hash: hashes[row], parents: parents.map((index) => hashes[index]), subject, author, timestamp: Date.UTC(2026, 8, 22, 10, 15) - row * 4_800_000 });
  }
  return { branches, commits, truncated: false };
}

export async function gitCommitDetail(_sessionId: string, hash: string): Promise<GitCommitDetail> {
  const row = rows[hashes.indexOf(hash)];
  if (!row) throw new Error("Unknown commit");
  return { hash, body: row[4], files: row[5].map((file) => ({ status: file[0], path: file.slice(2) })), truncated: false };
}
