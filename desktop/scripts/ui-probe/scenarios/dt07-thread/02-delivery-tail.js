// @screenshot delivery-tail
// @timeout 60000
const api = probe.api;
const goal = "[code] DT-07 delivery tail";
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer" });
probe.type(".new-thread textarea", goal);
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
const session = await probe.wait(async () => (await api.GetState()).sessions.find((s) => s.goal === goal), { timeout: 10000, label: "session" });
await probe.wait(async () => (await api.GetSession(session.id)).status === "completed", { timeout: 30000, label: "run completed" });
await probe.wait(() => probe.exists(".delivery-tail"), { timeout: 15000, label: "delivery tail" });
await probe.settle();
const blocks = probe.qa(".thread-code-block");
const visible = (el) => el.getClientRects().length > 0 && !el.closest("[hidden], [inert], [aria-hidden='true']");
const copyLabels = [...new Set(blocks.map((b) => b.querySelector(".thread-code-copy")?.getAttribute("aria-label") ?? ""))];
const firstLines = blocks.map((b) => b.querySelector(".thread-code-line")?.dataset.line ?? "");
const result = {
  status: (await api.GetSession(session.id)).status,
  codeBlocks: blocks.filter(visible).length,
  resultBlocks: probe.qa(".result-block").filter(visible).length,
  deliveryTails: probe.qa(".delivery-tail:not(.is-inline)").filter(visible).length,
  tailText: probe.q(".delivery-tail")?.textContent?.trim().slice(0, 120) ?? "",
  copyLabels,
  firstLines: [...new Set(firstLines)],
};
// The fake model's "[code]" reply has five fenced blocks: printed once, not again in a final-answer card.
result.pass = result.status === "completed" && result.codeBlocks === 5 && result.resultBlocks === 0 && result.deliveryTails === 1
  && copyLabels.length === 1 && copyLabels[0] === "复制" && result.firstLines.length === 1 && result.firstLines[0] === "1";
if (!result.pass) throw new Error(`DT-07 thread check failed: ${JSON.stringify(result)}`);
return result;
