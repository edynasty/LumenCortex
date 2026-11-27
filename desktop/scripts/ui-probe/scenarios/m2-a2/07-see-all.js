// @screenshot home-see-all
// Back on the home tab, "Needs you"'s "All" opens All Sessions on the "Needs you" folder: the same one row.
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists("#home-needs-you"), { timeout: 5000, label: "home again" });
probe.click(probe.q("#home-needs-you").closest(".home-section").querySelector(".home-section-all"));
await probe.wait(() => probe.exists(".sessions-page .sessions-row"), { timeout: 5000, label: "All Sessions" });
await probe.settle();
const folder = probe.q('.sessions-folder[aria-current="page"]')?.dataset.folder;
const rows = probe.qa(".sessions-row .sessions-title").map((el) => el.textContent);
return { folder, rows, pass: folder === "attention" && rows.join() === "[fail] Bravo provider error" };
