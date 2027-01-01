/*
 * The conversation's own words: how long something took, what a run of tool calls did, what the run does
 * now. Shared labels stay in lib/i18n/app-copy.ts.
 */
import { createContext } from "react";
import { copy, type AppCopy, type Locale } from "../../lib/i18n/app-copy";
import type { ToolKind } from "../../lib/tool-verbs";

export type ThreadCopy = {
  locale: Locale;
  thinking: string;
  thoughtFor: (time: string) => string;
  /** Milliseconds as a reader says them. */
  time: (ms: number) => string;
  /** What `count` calls of one kind did. */
  did: (kind: ToolKind, count: number) => string;
  /** Between the parts of a summary. */
  comma: string;
  failed: (count: number) => string;
  more: (count: number) => string;
  tokens: (count: string) => string;
  /** The model is writing the call's arguments. */
  writingCall: (size: string) => string;
  /** The run does nothing it could name. */
  working: string;
  files: (count: number) => string;
  callFailed: string;
  callBackground: string;
  callNoResult: string;
  callArguments: string;
  exitCode: (code: number) => string;
  /** The live copy reached its bound. */
  truncated: string;
  jumpToLatest: string;
  newText: string;
  ignoredSettings: (count: number) => string;
  configNotes: (count: number) => string;
  details: string;
};

const zh: ThreadCopy = {
  locale: "zh-CN",
  thinking: "思考中…",
  thoughtFor: (time) => `思考了 ${time}`,
  time: (ms) => {
    const seconds = Math.max(1, Math.round(ms / 1000));
    if (seconds < 60) return `${seconds} 秒`;
    const minutes = Math.floor(seconds / 60);
    if (minutes < 60) return seconds % 60 ? `${minutes} 分 ${seconds % 60} 秒` : `${minutes} 分钟`;
    return minutes % 60 ? `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分` : `${Math.floor(minutes / 60)} 小时`;
  },
  did: (kind, count) => {
    switch (kind) {
      case "read": return `读取 ${count} 个文件`;
      case "list": return `列出 ${count} 个目录`;
      case "search": return `搜索 ${count} 次`;
      case "edit": return `编辑 ${count} 个文件`;
      case "create": return `写入 ${count} 个文件`;
      case "remove": return `删除 ${count} 个文件`;
      case "run": return `运行 ${count} 条命令`;
      case "test": return `检查 ${count} 次`;
      case "delegate": return `委派 ${count} 个任务`;
      case "browse": return `浏览 ${count} 个页面`;
      default: return `其他操作 ${count} 次`;
    }
  },
  comma: "，",
  failed: (count) => `${count} 次失败`,
  more: (count) => `等 ${count + 1} 处`,
  tokens: (count) => `本轮累计 ${count} tokens`,
  writingCall: (size) => `正在写入 ${size}`,
  working: "处理中",
  files: (count) => `${count} 个文件`,
  callFailed: "失败",
  callBackground: "在后台运行",
  callNoResult: "没有结果",
  callArguments: "参数",
  exitCode: (code) => `退出码 ${code}`,
  truncated: "内容较长，写完后显示全文",
  jumpToLatest: "跳到最新",
  newText: "有新内容",
  ignoredSettings: (count) => `项目尚未受信任，有 ${count} 项配置未生效`,
  configNotes: (count) => `${count} 条配置提示`,
  details: "详情",
};

const counted = (count: number, one: string, many = `${one}s`) => `${count} ${count === 1 ? one : many}`;

const en: ThreadCopy = {
  locale: "en",
  thinking: "Thinking…",
  thoughtFor: (time) => `Thought for ${time}`,
  time: (ms) => {
    const seconds = Math.max(1, Math.round(ms / 1000));
    if (seconds < 60) return `${seconds}s`;
    const minutes = Math.floor(seconds / 60);
    if (minutes < 60) return seconds % 60 ? `${minutes}m ${seconds % 60}s` : `${minutes}m`;
    return minutes % 60 ? `${Math.floor(minutes / 60)}h ${minutes % 60}m` : `${Math.floor(minutes / 60)}h`;
  },
  did: (kind, count) => {
    switch (kind) {
      case "read": return `read ${counted(count, "file")}`;
      case "list": return `listed ${counted(count, "folder")}`;
      case "search": return count === 1 ? "searched once" : `searched ${count} times`;
      case "edit": return `edited ${counted(count, "file")}`;
      case "create": return `wrote ${counted(count, "file")}`;
      case "remove": return `deleted ${counted(count, "file")}`;
      case "run": return `ran ${counted(count, "command")}`;
      case "test": return `ran ${counted(count, "check")}`;
      case "delegate": return `delegated ${counted(count, "task")}`;
      case "browse": return `browsed ${counted(count, "page")}`;
      default: return counted(count, "other action");
    }
  },
  comma: ", ",
  failed: (count) => `${count} failed`,
  more: (count) => `+${count}`,
  tokens: (count) => `${count} tokens this run`,
  writingCall: (size) => `writing ${size}`,
  working: "Working",
  files: (count) => counted(count, "file"),
  callFailed: "Failed",
  callBackground: "Running in the background",
  callNoResult: "No result",
  callArguments: "Arguments",
  exitCode: (code) => `exit ${code}`,
  truncated: "This answer is long. All of it appears once it is finished.",
  jumpToLatest: "Jump to latest",
  newText: "New text",
  ignoredSettings: (count) => `Project not trusted: ${counted(count, "project setting")} ignored`,
  configNotes: (count) => counted(count, "configuration note"),
  details: "Details",
};

/** The words for the language `labels` is in; ConversationView holds the app copy itself, not a part of it. */
export function threadCopy(labels: AppCopy): ThreadCopy {
  return labels === copy["zh-CN"] ? zh : en;
}

export const ThreadCopyContext = createContext<ThreadCopy>(en);
