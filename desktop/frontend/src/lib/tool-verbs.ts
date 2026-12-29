/*
 * What a tool call does, in one word and one glyph, for a person following a run: the thread's work log,
 * the sidebar's running rows and the island say it the same way. Core's tool names are matched first; a
 * tool this build does not know (an MCP server's, say) is read by the words in its name.
 */
import type { IconName } from "../components/primitives/icons";
import type { Locale } from "./i18n/app-copy";

export type ToolKind =
  | "read" | "list" | "search" | "edit" | "create" | "remove" | "run" | "test" | "delegate" | "wait"
  | "message" | "plan" | "recall" | "note" | "browse" | "debug" | "evaluate" | "skill" | "schedule" | "stop" | "call";

const EXACT: Record<string, ToolKind> = {
  read_file: "read", read_thread: "read", read_knowledge: "read", notebook_read: "read", job_output: "read", eval_artifact: "read", eval_inspect: "read",
  list_dir: "list", notebook_list: "list", list_subagents: "list", job_list: "list", eval_runtimes: "list", eval_sessions: "list",
  search_text: "search", find_files: "search", lsp_references: "search", lsp_definition: "search", lsp_workspace_symbols: "search",
  lsp_document_symbols: "search", lsp_hover: "search", web_search: "search",
  write_file: "create",
  replace_in_file: "edit", edit_lines: "edit", edit_go: "edit", edit_file: "edit", apply_patch: "edit", lsp_rename: "edit", notebook_update: "edit",
  shell: "run", bash: "run",
  lsp_diagnostics: "test", verify: "test", run_checks: "test",
  spawn_subagent: "delegate", resume_subagent: "delegate", start_task: "delegate",
  wait_subagent: "wait", job_wait: "wait", job_status: "wait", task_inspect: "wait", job_extend: "wait",
  worker_send_message: "message", worker_inbox: "message",
  recall: "recall", recall_experiences: "recall", adopt_experience: "recall", apply_experience: "recall",
  propose_experience: "note", assess_cognition: "note",
  read_skill: "skill",
  eval: "evaluate", eval_create: "evaluate", eval_control: "evaluate",
  wakeup_schedule: "schedule", wakeup_cancel: "schedule",
  job_cancel: "stop",
};

/** The tools named above, for a surface that needs the words before a call is made. */
export const knownTools: readonly string[] = Object.keys(EXACT);

/** Words in the name of a tool Core does not name, the most telling first. */
const WORDS: [RegExp, ToolKind][] = [
  [/(^|_)(debug|breakpoint|dap)(_|$)/, "debug"],
  [/(^|_)(plan|todo|todos|workflow)(_|$)/, "plan"],
  [/(^|_)(search|grep|glob|find|query|lookup)(_|$)/, "search"],
  [/(^|_)(delete|remove|rm|unlink)(_|$)/, "remove"],
  [/(^|_)(edit|patch|replace|update|rename|modify|apply|insert)(_|$)/, "edit"],
  [/(^|_)(write|create|new|add)(_|$)/, "create"],
  [/(^|_)(test|check|lint|build|verify|diagnostics)(_|$)/, "test"],
  [/(^|_)(shell|bash|exec|execute|run|command|terminal)(_|$)/, "run"],
  [/(^|_)(subagent|agent|delegate|spawn)(_|$)/, "delegate"],
  [/(^|_)(browser|navigate|click|screenshot|fetch|http|url|web)(_|$)/, "browse"],
  [/(^|_)(task|tasks)(_|$)/, "plan"],
  [/(^|_)(remember|note|memory)(_|$)/, "note"],
  [/(^|_)(list|ls|tree)(_|$)/, "list"],
  [/(^|_)(read|view|cat|get|open|show|inspect)(_|$)/, "read"],
];

export function toolKind(tool: string): ToolKind {
  if (Object.hasOwn(EXACT, tool)) return EXACT[tool];
  // "mcp__github__createIssue", "Read file", "fs.readFile" all read as lower-case words.
  const words = tool.replace(/([a-z\d])([A-Z])/g, "$1_$2").replace(/[^A-Za-z\d]+/g, "_").toLowerCase();
  if (Object.hasOwn(EXACT, words)) return EXACT[words];
  return WORDS.find(([pattern]) => pattern.test(words))?.[1] ?? "call";
}

const VERBS: Record<ToolKind, Record<Locale, string>> = {
  read: { "zh-CN": "读取", en: "Read" },
  list: { "zh-CN": "列出", en: "List" },
  search: { "zh-CN": "搜索", en: "Search" },
  edit: { "zh-CN": "编辑", en: "Edit" },
  create: { "zh-CN": "写入", en: "Write" },
  remove: { "zh-CN": "删除", en: "Delete" },
  run: { "zh-CN": "运行", en: "Run" },
  test: { "zh-CN": "检查", en: "Check" },
  delegate: { "zh-CN": "委派", en: "Delegate" },
  wait: { "zh-CN": "等待", en: "Wait for" },
  message: { "zh-CN": "传话", en: "Message" },
  plan: { "zh-CN": "规划", en: "Plan" },
  recall: { "zh-CN": "回忆", en: "Recall" },
  note: { "zh-CN": "记录", en: "Note" },
  browse: { "zh-CN": "浏览", en: "Browse" },
  debug: { "zh-CN": "调试", en: "Debug" },
  evaluate: { "zh-CN": "执行", en: "Evaluate" },
  skill: { "zh-CN": "查阅", en: "Consult" },
  schedule: { "zh-CN": "定时", en: "Schedule" },
  stop: { "zh-CN": "停止", en: "Stop" },
  call: { "zh-CN": "调用", en: "Call" },
};

const ICONS: Record<ToolKind, IconName> = {
  read: "read", list: "folder", search: "search", edit: "edit", create: "create", remove: "remove", run: "shell", test: "checkRun",
  delegate: "subagent", wait: "history", message: "discussion", plan: "plan", recall: "note", note: "note", browse: "global",
  debug: "breakpoint", evaluate: "notebook", skill: "skill", schedule: "timeline", stop: "stop", call: "tool",
};

export function toolVerb(tool: string, locale: Locale): string {
  return VERBS[toolKind(tool)][locale];
}

export function toolIcon(tool: string): IconName {
  return ICONS[toolKind(tool)];
}
