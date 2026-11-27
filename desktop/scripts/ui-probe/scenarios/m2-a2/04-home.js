// @screenshot home-1440
// The home page with sessions: the composer in the upper part of the page, "Needs you" listing exactly the
// sidebar's "Needs you" group (and the rail's count), the failure saying why; "Continue" listing the other
// top-level sessions, most recently active first, the running one with its indicator.
const section = (id) => probe.q(`#${id}`)?.closest(".home-section");
const titles = (id) => [...(section(id)?.querySelectorAll(".brief-row-title") ?? [])].map((el) => el.textContent);
await probe.wait(() => titles("home-continue").length === 3, { timeout: 5000, label: "three to continue" });
await probe.settle();
const needsYou = titles("home-needs-you");
const resume = titles("home-continue");
const sidebar = probe.qa(".thread-group.group-attention .thread-row-title").map((el) => el.textContent);
const railLabel = probe.q('.rail .rail-btn[data-page="threads"]').getAttribute("aria-label");
const railCount = Number(/\((\d+)\)$/.exec(railLabel)?.[1] ?? 0);
const count = Number(section("home-needs-you")?.querySelector(".home-section-count")?.textContent);
const bravo = section("home-needs-you")?.querySelector(".brief-row");
const delta = [...(section("home-continue")?.querySelectorAll(".brief-row") ?? [])].find((el) => el.title === "[slow] Delta long run");
const composer = probe.q(".new-thread .composer").getBoundingClientRect();
const page = probe.q(".new-thread").getBoundingClientRect();
const rowHeights = probe.qa(".home-rows .brief-row").map((el) => Math.round(el.getBoundingClientRect().height));
return {
  needsYou, resume, sidebar, railCount, count, rowHeights,
  bravoLabel: bravo?.getAttribute("aria-label"),
  deltaRunning: Boolean(delta?.querySelector(".brief-row-status.hint-running")),
  composerTop: Math.round(composer.top - page.top), pageHeight: Math.round(page.height),
  pass: needsYou.join() === "[fail] Bravo provider error" && sidebar.join() === needsYou.join() && railCount === 1 && count === 1
    && resume.join() === "[slow] Delta long run,Alpha turn ends,Charlie not started"
    && Boolean(delta?.querySelector(".brief-row-status.hint-running"))
    && (bravo?.getAttribute("aria-label") ?? "").split(" · ").length >= 3
    && composer.top - page.top < page.height / 2 && rowHeights.every((h) => h === 36),
};
