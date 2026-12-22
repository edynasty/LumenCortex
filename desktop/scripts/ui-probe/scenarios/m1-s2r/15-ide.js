// The real ⌃⌘2 brought the IDE to the front. Then a real ⌘, opens Settings as an editor in the IDE's
// editor group.
const [key] = __NATIVE__;
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("ide"), { label: "IDE in front" });
return {
  key, checked: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode ?? null,
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: front("ide"),
};
