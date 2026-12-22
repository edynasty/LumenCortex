// The tool row is chosen with a real mouse click through the window server, after one in the title
// row's drag zone (the probe window is not active, and a first click only activates it).
const toolRow = probe.qa(".timeline .tl-row").find((el) => el.querySelector(".tl-title")?.textContent === "read_file");
const box = toolRow.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
};
