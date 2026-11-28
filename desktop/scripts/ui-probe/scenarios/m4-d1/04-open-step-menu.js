// The split button's "单步到" half is pressed with a real mouse click through the window server, after
// one in the title row's drag zone (the probe window is not active, and a first click only activates it).
const chevron = probe.q('.timeline [role="group"][aria-label="Agent 停住的位置"] button[aria-label="单步到"]');
const box = chevron.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
};
