// @screenshot home-zh-dark-1440
// AC-T-01 (start state), AC-V-01: the project opens on the permanent first tab, in Chinese.
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 15000, label: "tab strip" });
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "new-thread composer" });
await probe.settle();
const tabs = probe.tabs();
const state = await probe.api.GetState();
const opacity = getComputedStyle(probe.q(".main-pane")).opacity;
return {
  tabs, lang: probe.lang(), theme: probe.theme(), workspace: state.workspace, paneOpacity: opacity,
  railButton: probe.rect(".rail-btn"),
  pass: tabs.length === 1 && tabs[0].selected && probe.lang() === "zh-CN" && opacity === "1"
    && probe.rect(".rail-btn").width === 40 && probe.rect(".rail-btn").height === 40,
};
