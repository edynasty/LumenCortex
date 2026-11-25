// ⌥⌘B closed the panel and the editors took its width. Then ⌥⌘B again.
await probe.wait(() => !probe.exists(".inspector-slot .agent-panel"), { timeout: 5000, label: "panel closed" });
await probe.wait(() => probe.rect(".main-pane").width > window.__m3.main.width + 200, { timeout: 5000, label: "editors widened" });
await probe.settle();
const main = probe.rect(".main-pane");
return {
  main, before: window.__m3.main,
  native: [{ action: "key", key: "b", modifiers: ["alt", "cmd"] }],
};
