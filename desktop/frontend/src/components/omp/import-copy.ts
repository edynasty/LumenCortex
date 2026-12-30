export const importCopy = {
  "zh-CN": {
    destination: "导入到",
    allSources: "全部来源",
    found: "找到会话",
    noMatches: "没有匹配的会话",
    unavailable: "读取失败",
    otherProjects: "其他项目",
    searchOther: "查看所有项目",
    scan: (done: number, total: number) => `正在查找会话 · ${done}/${total}`,
    summary: (count: number, sources: number) => `${sources} 个来源 · ${count} 个会话`,
  },
  en: {
    destination: "Import into",
    allSources: "All sources",
    found: "Sessions found",
    noMatches: "No matching sessions",
    unavailable: "Could not read",
    otherProjects: "Other projects",
    searchOther: "Show all projects",
    scan: (done: number, total: number) => `Finding sessions · ${done}/${total}`,
    summary: (count: number, sources: number) => `${sources} source${sources === 1 ? "" : "s"} · ${count} session${count === 1 ? "" : "s"}`,
  },
};
