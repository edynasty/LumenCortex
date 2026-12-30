export const sessionViewCopy = {
  "zh-CN": {
    map: "思维导图",
    zoomIn: "放大",
    zoomOut: "缩小",
    actualSize: "恢复到 100%",
    fit: "适应窗口",
    hint: "拖动画布平移，方向键移动，回车打开会话",
    children: (title: string, count: number) => `${title} 的子会话（${count}）`,
  },
  en: {
    map: "Mind map",
    zoomIn: "Zoom in",
    zoomOut: "Zoom out",
    actualSize: "Reset to 100%",
    fit: "Fit to window",
    hint: "Drag to pan, use the arrow keys to move and Enter to open a session",
    children: (title: string, count: number) => `Child sessions of ${title} (${count})`,
  },
};
