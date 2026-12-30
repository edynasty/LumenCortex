import { copy, type AppCopy } from "../../lib/i18n/app-copy";

const zh = {
  minimize: "收起面板，保留运行中的终端",
  switch: "切换终端",
  actions: "终端操作",
  tools: "终端输出工具",
  top: "滚动到顶部",
  bottom: "滚动到底部",
  clear: "清除终端回滚记录",
  focus: "聚焦终端",
  select: "全选终端输出",
  restart: "重启终端",
  restartHint: "结束当前进程，在 {checkout} 中重新启动",
  empty: "没有打开的终端。点击上方的加号启动终端。",
};

const en: typeof zh = {
  minimize: "Minimize panel and keep terminals running",
  switch: "Switch terminal",
  actions: "Terminal actions",
  tools: "Terminal output tools",
  top: "Scroll to top",
  bottom: "Scroll to bottom",
  clear: "Clear terminal scrollback",
  focus: "Focus terminal",
  select: "Select all terminal output",
  restart: "Restart terminal",
  restartHint: "End the current process and start in {checkout}",
  empty: "No open terminals. Use the plus button above to start one.",
};

export function terminalCopy(labels: AppCopy) {
  return labels === copy.en ? en : zh;
}
