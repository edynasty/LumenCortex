// Agents in front, nothing running; a real ⌃⌘2 goes back to the IDE.
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("agents"), { timeout: 5000, label: "Agents in front" });
await probe.settle();
return { native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }] };
