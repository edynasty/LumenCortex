// @screenshot zh-dark-1180
// AC-S-10, AC-V-01: at 1180 the sidebar stays docked; nothing overflows the window.
await probe.resize(1180, 820);
await probe.settle();
const overflow = document.documentElement.scrollWidth > document.documentElement.clientWidth;
return { inner: [innerWidth, innerHeight], sidebarDocked: probe.rect(".sidebar-slot")?.width > 0, overflow, pass: !overflow && innerWidth === 1180 };
