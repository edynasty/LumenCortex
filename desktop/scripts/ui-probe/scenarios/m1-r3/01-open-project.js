// @reload
// Title row R3 (docs/desktop-2.0/DESIGN_DECISIONS.md RC-CHG-01/02, CARBON-F01) in the packaged app, with
// real input through the window server. Both fixture projects are recent; the app opens the first.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__, __PROJECT2__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };
