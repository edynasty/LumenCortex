/*
 * What the visual harness's threads changed: a dozen files with every kind of change the view knows. The
 * patches are made from the files' text, so line numbers, folded lines and the file read agree.
 */
import type { FileRead, GitDiff, GitFileStatus } from "../types";

type Edit = { at: number; drop?: number; add?: string[] };
type Fixture = { status: GitFileStatus; patch: string; text?: string; binary?: boolean };

const CONTEXT = 3;

/** Applies edits (1-based lines of the old text, in order) and writes the patch Git would. */
function edited(path: string, old: string[], edits: Edit[], header: string[] = [`--- a/${path}`, `+++ b/${path}`]): { patch: string; text: string } {
  const text: string[] = [];
  const hunks: string[] = [];
  let next = 0;
  for (let first = 0; first < edits.length;) {
    let last = first;
    while (edits[last + 1] && edits[last + 1].at - (edits[last].at + (edits[last].drop ?? 0)) <= CONTEXT * 2) last++;
    const start = Math.max(0, edits[first].at - 1 - CONTEXT);
    const end = Math.min(old.length, edits[last].at - 1 + (edits[last].drop ?? 0) + CONTEXT);
    text.push(...old.slice(next, start));
    const newStart = text.length;
    const rows: string[] = [];
    let at = start;
    for (const { at: line, drop = 0, add = [] } of edits.slice(first, last + 1)) {
      const kept = old.slice(at, line - 1);
      rows.push(...kept.map((row) => ` ${row}`), ...old.slice(line - 1, line - 1 + drop).map((row) => `-${row}`), ...add.map((row) => `+${row}`));
      text.push(...kept, ...add);
      at = line - 1 + drop;
    }
    rows.push(...old.slice(at, end).map((row) => ` ${row}`));
    text.push(...old.slice(at, end));
    const section = old.slice(0, start).findLast((row) => /^(export |func |class |\.)/.test(row)) ?? "";
    hunks.push(`@@ -${start + 1},${end - start} +${newStart + 1},${text.length - newStart} @@ ${section}`.trimEnd(), ...rows);
    next = end;
    first = last + 1;
  }
  text.push(...old.slice(next));
  return { patch: [`diff --git a/${path} b/${path}`, "index 201af11..312bc44 100644", ...header, ...hunks, ""].join("\n"), text: `${text.join("\n")}\n` };
}

const modified = (path: string, old: string[], edits: Edit[], worktree = "M"): Fixture => ({ status: { path, index: " ", worktree }, ...edited(path, old, edits) });

const panel = [
  "import { useMemo } from \"react\";",
  "import type { ModelOption } from \"../../types\";",
  "import { providerCopy } from \"./provider-copy\";",
  "import { useProviderSettingsController } from \"./useProviderSettingsController\";",
  "",
  "type Props = {",
  "  locale: \"zh-CN\" | \"en\";",
  "  workspace: string;",
  "  selectedModelRef?: string;",
  "  onSelectedModelRef: (ref: string) => void;",
  "};",
  "",
  "/**",
  " * The providers a project can use, and the models each one offers.",
  " * Keys are never read back: Core only says whether one is stored.",
  " */",
  "export function ProviderSettingsPanel({ locale, workspace, selectedModelRef, onSelectedModelRef }: Props) {",
  "  const t = providerCopy[locale];",
  "  const controller = useProviderSettingsController(options);",
  "  const models = useMemo(() => controller.models.filter((model) => model.enabled), [controller.models]);",
  "",
  "  return (",
  "    <div className=\"provider-settings\">",
  "      <ProviderHeader title={t.title} count={models.length} />",
  "      {controller.error && <p role=\"alert\">{controller.error}</p>}",
  ...Array.from({ length: 34 }, (_, i) => `      <ProviderField key="field-${i + 1}" label={t.fields[${i}]} value={controller.values[${i}]} />`),
  "      <footer>",
  "        <button type=\"button\" onClick={controller.reset}>{t.reset}</button>",
  "        <button type=\"submit\" disabled={controller.saving}>{t.save}</button>",
  "      </footer>",
  "    </div>",
  "  );",
  "}",
];

const store = [
  "package store",
  "",
  "import (",
  "\t\"context\"",
  "\t\"database/sql\"",
  "\t\"fmt\"",
  ")",
  "",
  "// Session is one row of the sessions table.",
  "type Session struct {",
  "\tID     string",
  "\tTitle  string",
  "\tStatus string",
  "}",
  "",
  "func (s *Store) Session(ctx context.Context, id string) (Session, error) {",
  "\tvar out Session",
  "\trow := s.db.QueryRowContext(ctx, `SELECT id, title, status FROM sessions WHERE id = ?`, id)",
  "\tif err := row.Scan(&out.ID, &out.Title, &out.Status); err != nil {",
  "\t\treturn Session{}, fmt.Errorf(\"read session: %w\", err)",
  "\t}",
  "\treturn out, nil",
  "}",
];

const guide = [
  "# 发布检查清单",
  "",
  "每次发布前逐项确认，任何一项没有通过都不要继续。",
  "",
  "1. 主干上的测试全部通过。",
  "2. 更新日志写清楚了用户能看到的变化。",
  "3. 数据库迁移可以重复执行。",
  "",
  "## 回滚",
  "",
  "保留上一个版本的安装包，出现问题时先回滚，再排查原因。",
];

const css = Array.from({ length: 46 }, (_, i) => [`.provider-row-${i + 1} {`, "  display: flex;", "  align-items: center;", `  gap: ${4 + (i % 4) * 2}px;`, "}", ""]).flat();

const legacy = [
  "export function readLegacyProvider(raw: string) {",
  "  const [name, url, key] = raw.split(\"|\");",
  "  return { name, url, key };",
  "}",
];

const test = [
  "import { render, screen } from \"@testing-library/react\";",
  "import { expect, it } from \"vitest\";",
  "import { ProviderSettingsPanel } from \"./ProviderSettingsPanel\";",
  "",
  "it(\"keeps the draft when another provider is opened\", async () => {",
  "  render(<ProviderSettingsPanel locale=\"en\" workspace=\"/repo\" onSelectedModelRef={() => undefined} />);",
  "  expect(await screen.findByRole(\"textbox\", { name: \"Base URL\" })).toHaveValue(\"\");",
  "});",
];

const release = [
  "# 0.9.0",
  "",
  "- Provider 设置支持为每个项目单独选择模型",
  "- 改动面板可以在行上写评论，再一起发给 Agent",
  "- Fixed: a stored key was asked for again after an upgrade",
];

const parser = [
  "export function parseModelRef(ref: string) {",
  "  const slash = ref.indexOf(\"/\");",
  "  return { provider: ref.slice(0, slash), model: ref.slice(slash + 1) };",
  "}",
];

function wholeFile(path: string, rows: string[], kind: "new" | "deleted"): string {
  const isNew = kind === "new";
  return [
    `diff --git a/${path} b/${path}`, `${kind} file mode 100644`, "index 0000000..7c1b2de", `--- ${isNew ? "/dev/null" : `a/${path}`}`, `+++ ${isNew ? `b/${path}` : "/dev/null"}`,
    `@@ -${isNew ? "0,0" : `1,${rows.length}`} +${isNew ? `1,${rows.length}` : "0,0"} @@`, ...rows.map((row) => `${isNew ? "+" : "-"}${row}`), "",
  ].join("\n");
}

const provider = "frontend/src/components/provider";
const renamed = edited(`${provider}/model-ref.ts`, parser, [{ at: 2, drop: 1, add: ["  const slash = ref.lastIndexOf(\"/\");"] }], [
  "similarity index 88%", "rename from frontend/src/lib/parse model.ts", `rename to ${provider}/model-ref.ts`, "--- a/frontend/src/lib/parse model.ts\t", `+++ b/${provider}/model-ref.ts`,
]);

const fixtures: Fixture[] = [
  modified(`${provider}/ProviderSettingsPanel.tsx`, panel, [
    {
      at: 19, drop: 2, add: [
        "  const controller = useProviderSettingsController({",
        "    locale,",
        "    workspace,",
        "    selectedModelRef,",
        "    onSelectedModelRef,",
        "  });",
        `  const longLine = "${"0123456789".repeat(30)}";`,
        "  const models = useMemo(() => controller.models.filter((model) => model.enabled && !model.hidden), [controller.models]);",
      ],
    },
    { at: 25, drop: 1, add: ["      {controller.error && <p role=\"alert\" className=\"provider-error\">{controller.error}</p>}"] },
    { at: 62, drop: 1, add: ["        <button type=\"submit\" disabled={controller.saving || !controller.dirty}>{t.save}</button>"] },
  ]),
  modified(`${provider}/provider-settings.css`, css, Array.from({ length: 23 }, (_, i) => ({ at: 4 + i * 12, drop: 1, add: [`  gap: var(--sp-${1 + (i % 3)});`, ...(i % 5 === 0 ? ["  min-width: 0;"] : [])] }))),
  { status: { path: `${provider}/ProviderSettingsPanel.test.tsx`, index: "A", worktree: " " }, patch: wholeFile(`${provider}/ProviderSettingsPanel.test.tsx`, test, "new"), text: `${test.join("\n")}\n` },
  { status: { path: `${provider}/model-ref.ts`, index: " ", worktree: "R" }, ...renamed },
  { status: { path: "frontend/src/lib/legacy-provider.ts", index: " ", worktree: "D" }, patch: wholeFile("frontend/src/lib/legacy-provider.ts", legacy, "deleted") },
  { status: { path: "frontend/public/provider-icons.png", index: " ", worktree: "M" }, patch: "", binary: true, text: "" },
  modified("internal/store/session.go", store, [
    { at: 13, add: ["\tModel  string"] },
    { at: 18, drop: 2, add: ["\trow := s.db.QueryRowContext(ctx, `SELECT id, title, status, model FROM sessions WHERE id = ?`, id)", "\tif err := row.Scan(&out.ID, &out.Title, &out.Status, &out.Model); err != nil {"] },
  ]),
  modified("docs/发布检查清单.md", guide, [
    { at: 6, drop: 1, add: ["2. 更新日志写清楚了用户能看到的变化，并附上截图。"] },
    { at: 11, drop: 1, add: ["保留最近两个版本的安装包，出现问题时先回滚，再排查原因。"] },
  ]),
  { status: { path: "docs/releases/0.9.0.md", index: "?", worktree: "?" }, patch: "", text: release.join("\n") },
  { status: { path: "scripts/release.sh", index: " ", worktree: "M" }, patch: "diff --git a/scripts/release.sh b/scripts/release.sh\nold mode 100644\nnew mode 100755\n", text: "#!/bin/sh\n" },
  modified("Makefile", ["build:", "        go build ./...", "", "test:", "\tgo test ./..."], [{ at: 2, drop: 1, add: ["\tgo build ./..."] }]),
  modified("go.mod", ["module github.com/demo/lumencortex", "", "go 1.24"], [{ at: 3, drop: 1, add: ["go 1.25"] }]),
];

export const threadGitStatus = (): GitFileStatus[] => fixtures.map(({ status }) => ({ ...status }));

/** Core's answer: one file's patch, or with no path the whole scope's; it puts no binary file into text. */
export function threadGitDiff(path: string, staged: boolean): GitDiff {
  const asked = fixtures.filter(({ status }) => (path ? status.path === path : (staged ? !" ?".includes(status.index) : !" ?".includes(status.worktree))));
  if (asked.some((file) => file.binary)) throw new Error("PERMISSION_DENIED: diff holds a file without a text form");
  const content = asked.map((file) => file.patch).join("");
  return { path, content, bytes: content.length, truncated: false, staged };
}

export function threadFile(path: string): FileRead | undefined {
  const file = fixtures.find(({ status }) => status.path === path);
  if (file?.text === undefined) return undefined;
  return { file: { path, content: file.text, revision: `fixture-${path.length}`, size: file.text.length, binary: file.binary ?? false, bom: false, eol: "lf" } };
}
