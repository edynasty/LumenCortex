// @screenshot home-empty-1440
// No sessions yet: no sections, and the composer block stays centred in the page as before A2-2.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tab"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
await probe.wait(() => probe.exists(".new-thread textarea"), { timeout: 10000, label: "home composer" });
await probe.settle();
const sessions = (await probe.api.GetState()).sessions.length;
const page = probe.q(".new-thread").getBoundingClientRect();
const block = probe.q(".new-thread-center").getBoundingClientRect();
const above = Math.round(block.top - page.top);
const below = Math.round(page.bottom - block.bottom);
return {
  sessions, above, below,
  sections: probe.qa(".home-section").length,
  hasSections: probe.q(".new-thread-center").classList.contains("has-sections"),
  pass: sessions === 0 && probe.qa(".home-section").length === 0 && !probe.q(".new-thread-center").classList.contains("has-sections")
    && Math.abs(above - below) <= 40,
};
