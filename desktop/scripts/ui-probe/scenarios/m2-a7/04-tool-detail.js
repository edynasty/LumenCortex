// @screenshot timeline-detail
// @timeout 20000
// After the real click the tool row is selected and the detail column describes the pair
// ("tool.start → tool.end") with the arguments and result Core keeps for it: what GetRuntimeEventDetails
// answers for that event, README.md and its first line.
const [activate, click] = __NATIVE__;
const { tool } = JSON.parse(localStorage.getItem("lcx-probe-m2a7"));
const selected = () => probe.q('.timeline .tl-row[aria-selected="true"]');
await probe.wait(() => selected()?.querySelector(".tl-title")?.textContent === "read_file", { timeout: 5000, label: "tool row selected" });
const detail = () => probe.q('.timeline section.tl-detail[aria-label="详情"]');
await probe.wait(() => detail()?.querySelector('section[aria-label="结果"]'), { timeout: 8000, label: "result from Core" });
await probe.settle();

const facts = Object.fromEntries([...detail().querySelectorAll(".tl-facts > div")].map((el) => [el.querySelector("dt").textContent, el.querySelector("dd").textContent]));
const shownArgs = detail().querySelector('section[aria-label="参数"] pre')?.textContent ?? "";
const shownResult = detail().querySelector('section[aria-label="结果"] pre')?.textContent ?? "";
const history = await probe.api.ResumeRuntimeEvents({ sessionId: tool, after: 0, limit: 200 });
const end = history.events.find((event) => event.type === "tool.end");
const core = await probe.api.GetRuntimeEventDetails(tool, end.id);
const listFocused = document.activeElement?.classList.contains("tl-list") ?? false;
return {
  activate, click, facts, contentStatus: core.contentStatus,
  shownArgs: shownArgs.slice(0, 120), shownResult: shownResult.slice(0, 160), listFocused,
  pass: facts["类型"] === "tool.start → tool.end" && facts["工具调用"] === end.correlationId
    && core.contentStatus === "bounded_transcript"
    && shownArgs.includes("README.md") && shownResult.includes("Fixture project")
    && JSON.stringify(core.arguments).includes("README.md") && JSON.stringify(core.result).includes("Fixture project")
    && listFocused,
};
