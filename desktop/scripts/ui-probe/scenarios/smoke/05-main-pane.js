// @screenshot new-thread
// The project is open: the main pane is visible, the New thread composer shows, and rendering works.
await probe.settle();
const pane = document.querySelector(".main-pane");
const opacity = pane ? getComputedStyle(pane).opacity : null;
const rendered = await probe.rendered();
return { opacity, rendered, composer: Boolean(document.querySelector("textarea")), pass: opacity === "1" && rendered.raf === true && rendered.visibility === "visible" };
