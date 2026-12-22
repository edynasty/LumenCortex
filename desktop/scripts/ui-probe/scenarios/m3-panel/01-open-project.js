// @reload
// Module 3 (docs/desktop-2.0/module-3-ide/DESIGN.md §3) in the packaged app over the real Core: the IDE's
// Agent panel. A task sent from the panel streams while the window goes to Agents and back; a round trip
// after it reads nothing from Core for the conversation; the terminal opens under the editors only
// (DESIGN_DECISIONS.md LC-D14); ⌘L, ⌥⌘B and the narrow window's drawer are driven with real keys; the
// panel's tabs come back after a restart.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };
