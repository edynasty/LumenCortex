// @screenshot narrow-560
// @timeout 20000
// At 560 px the navigation is icons only (an unsaved dot would ride an icon's corner), the search field
// still fits the header, and the page does not scroll sideways.
await probe.resize(560, 760);
await probe.settle();
const nav = probe.rect(".settings-page .settings-nav");
const field = probe.rect(".settings-page .settings-search");
const head = probe.rect(".settings-page .settings-head");
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
const fieldFits = Boolean(field && head && field.width >= 120 && field.x + field.width <= head.x + head.width);
return { nav, field, head, overflow, pass: !overflow && Boolean(nav && nav.width <= 64) && fieldFits };
