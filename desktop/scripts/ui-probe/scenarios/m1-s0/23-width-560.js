// @screenshot zh-dark-560
await probe.resize(560, 760);
await probe.settle();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
const strip = probe.rect(".tabstrip");
const toolbar = probe.rect(".lc-window > .toolbar");
const active = probe.q('.tabstrip [role="tab"][aria-selected="true"]').getBoundingClientRect();
const list = probe.q(".tabstrip-list").getBoundingClientRect();
return {
  inner: [innerWidth, innerHeight], strip, toolbar, railInWindow: probe.exists(".window-body > .rail"), overflow,
  activeInside: active.left >= list.left - 1 && active.right <= list.right + 1,
  pass: !overflow && innerWidth === 560 && toolbar.height <= 60 && probe.q(".lc-window > .toolbar .tabstrip") !== null && active.left >= list.left - 1 && active.right <= list.right + 1,
};
