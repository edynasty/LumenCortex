// @screenshot sessions-archived-1440
// The real click on Archive went through Core's UpdateSessionUI: the session leaves All for the Archived
// folder at once (Core moved its updated_at, so it joins the live window), and Core lists it archived.
// Back at 1440 the folder sidebar is docked again, with its counts. Then the focus goes to Alpha's row
// and a real ⇧F10 (with fn, as a keyboard's function key carries it) is sent.
const [activate, click] = __NATIVE__;
const { created } = window.__m2.ids;
await probe.wait(() => !probe.qa(".sessions-row").some((el) => el.getAttribute("title") === "Charlie not started"), { timeout: 5000, label: "Charlie left All" });
await probe.resize(1440, 900);
const count = (folder) => Number(probe.q(`.sessions-folder[data-folder="${folder}"] .list-row-meta`)?.textContent);
await probe.wait(() => count("archived") === 1, { timeout: 5000, label: "one archived" });
await probe.settle();
const listed = probe.qa(".sessions-row").map((el) => el.getAttribute("title"));
const stored = (await probe.api.ListSessions(500, 0)).find((s) => s.id === created);
const metadata = typeof stored?.metadata === "string" ? JSON.parse(stored.metadata) : stored?.metadata;
probe.qa(".sessions-row").find((el) => el.getAttribute("title") === "Alpha turn ends").focus();
return {
  activate, click, listed,
  counts: { all: count("all"), created: count("created"), archived: count("archived") },
  coreArchived: metadata?.ui?.archived === true,
  menuClosed: !probe.exists('[role="menu"]'),
  native: [{ action: "key", key: "f10", modifiers: ["shift", "fn"] }],
  pass: metadata?.ui?.archived === true && !listed.includes("Charlie not started") && count("all") === 3 && count("created") === 0 &&
    !probe.exists('[role="menu"]'),
};
