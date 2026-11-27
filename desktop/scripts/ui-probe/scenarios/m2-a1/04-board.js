// @screenshot sessions-board-1440
// The board: Needs you · Running · Ready · Ended, each card in its phase's column, the slow run still
// under Running. From here every Core read of the session list is counted: the page must follow the run
// that ends next from the live state the app already keeps, not by polling ListSessions.
const layout = probe.qa('.sessions-page .page-bar-actions [role="radio"]');
probe.click(layout[1]);
await probe.wait(() => probe.qa(".sessions-card").length === 4, { timeout: 5000, label: "four cards" });
await probe.settle();
const column = (folder) => probe.qa(`.sessions-col.is-${folder} .sessions-card-title`).map((el) => el.textContent);
const columns = {
  attention: column("attention"), running: column("running"), created: column("created"), completed: column("completed"),
};
const order = probe.qa(".sessions-col").map((el) => [...el.classList].find((c) => c.startsWith("is-")));
const widths = probe.qa(".sessions-col").map((el) => Math.round(el.getBoundingClientRect().width));

window.__m2.listReads = 0;
const app = window.go.main.App;
const list = app.ListSessions;
app.ListSessions = (...args) => { window.__m2.listReads += 1; return list(...args); };
return {
  columns, order, widths,
  checked: layout[1].getAttribute("aria-checked"),
  pass: order.join() === "is-attention,is-running,is-created,is-completed"
    && columns.attention.join() === "[fail] Bravo provider error" && columns.running.join() === "[slow] Delta long run"
    && columns.created.join() === "Charlie not started" && columns.completed.join() === "Alpha turn ends",
};
