// Leaving with the mouse: real clicks through the window server (one in the title row's drag zone first,
// because the probe window is not active and a first click only activates it), into the cell, then on the
// page bar's 对话 segment. Clicking the segment takes the focus out of the cell, which saves it.
const cell = probe.q(".notebook-view .nb-cell textarea").getBoundingClientRect();
const segment = probe.q('.page-bar [role="radio"][aria-label="对话"]').getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(cell.left + 40), y: Math.round(cell.top + 12) },
    { action: "click", x: Math.round(segment.left + segment.width / 2), y: Math.round(segment.top + segment.height / 2) },
  ],
};
