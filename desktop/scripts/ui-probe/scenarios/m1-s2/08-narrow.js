// @screenshot narrow-560
// @timeout 20000
// At 560 px the Settings nav collapses to icons and the page does not scroll sideways.
await probe.resize(560, 760);
await probe.settle();
const nav = probe.rect(".settings-page .settings-nav");
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
return { navWidth: nav ? nav.width : null, overflow, pass: !overflow && (nav ? nav.width <= 64 : false) };
