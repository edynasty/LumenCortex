// @timeout 30000
// The real F6 took the focus out of All Tabs, and the list went with it (DESIGN §8.3, S4-IR-O03): the list
// hangs from the body, outside every region, so F6 goes to the main pane. The slow run is let finish so
// the app quits without a running thread.
const [f6] = __NATIVE__;
await probe.wait(() => !probe.exists(".all-tabs"), { timeout: 3000, label: "All Tabs closed by F6" });
await probe.settle();
const region = document.activeElement?.closest("[data-region]")?.getAttribute("data-region") ?? null;
await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: "slow run finished" });
return {
  f6: f6.ok, region, focus: document.activeElement?.className || document.activeElement?.tagName,
  pass: region === "main",
};
