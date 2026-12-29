/* What each of Core's own tools does, for the permission list. MCP tools bring their own description. */
import type { Locale } from "../../lib/i18n/app-copy";

const zh = {
  search_text: "搜索仓库文本",
  find_files: "查找仓库文件",
  git_status: "读取 Git 状态",
  git_diff: "读取 Git 差异",
  read_file: "读取工作区文件",
  list_dir: "列出目录内容",
  write_file: "新建或覆盖文件",
  replace_in_file: "替换文件中的文本",
  apply_patch: "应用文件补丁",
  // The command tool's model-visible name since ADR-0019; Core stores a policy naming "shell" as "bash".
  bash: "运行 Shell 命令",
  lsp_hover: "悬停与类型信息",
  lsp_definition: "查找定义",
  lsp_references: "查找引用",
  lsp_document_symbols: "文档符号",
  lsp_workspace_symbols: "工作区符号",
  lsp_diagnostics: "语言诊断",
  lsp_rename: "预览符号重命名",
  spawn_subagent: "启动只读子 Agent",
  list_subagents: "列出子 Agent",
  wait_subagent: "等待子 Agent 的结果",
};

export type CoreTool = keyof typeof zh;

const en: Record<CoreTool, string> = {
  search_text: "Search repository text",
  find_files: "Find repository files",
  git_status: "Read Git status",
  git_diff: "Read Git diff",
  read_file: "Read workspace files",
  list_dir: "List workspace directories",
  write_file: "Create or replace files",
  replace_in_file: "Replace exact text in files",
  apply_patch: "Apply atomic file patches",
  bash: "Run shell commands",
  lsp_hover: "Hover and type information",
  lsp_definition: "Find definitions",
  lsp_references: "Find references",
  lsp_document_symbols: "Document symbols",
  lsp_workspace_symbols: "Workspace symbols",
  lsp_diagnostics: "Language diagnostics",
  lsp_rename: "Preview symbol rename edits",
  spawn_subagent: "Spawn a bounded read-only child agent",
  list_subagents: "List child agents",
  wait_subagent: "Wait for a child agent result",
};

export const toolCopy: Record<Locale, Record<CoreTool, string>> = { "zh-CN": zh, en };
