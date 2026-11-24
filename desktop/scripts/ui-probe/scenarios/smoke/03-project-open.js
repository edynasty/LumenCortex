// @screenshot project-open
// @timeout 30000
await probe.wait(() => document.querySelector('[role="tablist"]'), { label: "tab strip" });
await probe.settle();
const state = await probe.api.GetState();
return {
  tabs: probe.tabs(),
  workspace: state.workspace,
  pass: state.workspace === __PROJECT__,
};
